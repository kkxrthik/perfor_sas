package metrics

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// JobQueueCountReader reads live queued and active job counts from PostgreSQL without storing time-series data in SQL.
type JobQueueCountReader interface {
	CountQueueAndActive(ctx context.Context) (queued int, active int, err error)
}

type workerResourceSample struct {
	cpuPercent  float64
	memoryBytes uint64
}

// Collector holds Prometheus metrics for PerTaaS platform infrastructure.
// It intentionally excludes target application performance metrics (stored in PostgreSQL test_results).
type Collector struct {
	registry *prometheus.Registry
	handler  http.Handler

	requestsTotal    *prometheus.CounterVec
	requestDuration  *prometheus.HistogramVec
	errorsTotal      *prometheus.CounterVec
	inFlightRequests prometheus.Gauge

	runningWorkers        *prometheus.GaugeVec
	workerFailures        *prometheus.CounterVec
	jobsFinished          *prometheus.CounterVec
	jobDuration           *prometheus.HistogramVec
	workerCPUUsagePercent *prometheus.GaugeVec
	workerMemoryBytes     *prometheus.GaugeVec
	workerCPUSecondsTotal *prometheus.CounterVec
	workerPeakMemoryBytes *prometheus.HistogramVec
	scheduleRuns          *prometheus.CounterVec
	distributedActive     prometheus.Gauge
	distributedPods       prometheus.Gauge
	distributedStartup    prometheus.Histogram
	distributedExecution  prometheus.Histogram
	distributedFailures   prometheus.Counter
	distributedFinished   *prometheus.CounterVec

	queueReaderMu sync.RWMutex
	queueReader   JobQueueCountReader
	inMemQueued   atomic.Int64
	inMemActive   atomic.Int64

	workerResMu     sync.Mutex
	activeWorkerRes map[string]map[string]workerResourceSample
}

// NewCollector creates an isolated Prometheus registry containing Go/process collectors and PerTaaS platform metrics.
func NewCollector(queueReader JobQueueCountReader) *Collector {
	reg := prometheus.NewRegistry()

	c := &Collector{
		registry: reg,
		requestsTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "pertaas",
				Subsystem: "backend",
				Name:      "requests_total",
				Help:      "Total number of HTTP requests handled by the PerTaaS backend API.",
			},
			[]string{"method", "route", "status"},
		),
		requestDuration: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "pertaas",
				Subsystem: "backend",
				Name:      "request_duration_seconds",
				Help:      "Latency distribution of HTTP requests handled by the PerTaaS backend API.",
				Buckets:   []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
			},
			[]string{"method", "route", "status"},
		),
		errorsTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "pertaas",
				Subsystem: "backend",
				Name:      "errors_total",
				Help:      "Total number of HTTP error responses (4xx and 5xx) returned by the PerTaaS backend API.",
			},
			[]string{"method", "route", "status", "error_class"},
		),
		inFlightRequests: prometheus.NewGauge(
			prometheus.GaugeOpts{
				Namespace: "pertaas",
				Subsystem: "backend",
				Name:      "in_flight_requests",
				Help:      "Current number of in-flight HTTP requests being served by the backend.",
			},
		),
		runningWorkers: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "pertaas",
				Name:      "running_workers",
				Help:      "Current number of running k6 worker executions on this backend.",
			},
			[]string{"execution_mode"},
		),
		workerFailures: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "pertaas",
				Name:      "worker_failures_total",
				Help:      "Total number of worker execution failures, timeouts, and setup errors (excludes target HTTP threshold failures).",
			},
			[]string{"execution_mode", "reason"},
		),
		jobsFinished: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "pertaas",
				Name:      "test_jobs_finished_total",
				Help:      "Total number of test jobs reaching a terminal status, labeled by execution mode and terminal status.",
			},
			[]string{"execution_mode", "status"},
		),
		jobDuration: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "pertaas",
				Name:      "job_execution_duration_seconds",
				Help:      "End-to-end execution duration of test jobs inside the PerTaaS worker pipeline.",
				Buckets:   []float64{0.5, 1, 2, 5, 10, 15, 30, 60, 120, 300, 600},
			},
			[]string{"execution_mode", "status"},
		),
		workerCPUUsagePercent: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "pertaas",
				Name:      "worker_cpu_usage_percent",
				Help:      "Current aggregate CPU usage percentage across active k6 workers by execution mode.",
			},
			[]string{"execution_mode"},
		),
		workerMemoryBytes: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Namespace: "pertaas",
				Name:      "worker_memory_usage_bytes",
				Help:      "Current aggregate memory usage in bytes across active k6 workers by execution mode.",
			},
			[]string{"execution_mode"},
		),
		workerCPUSecondsTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: "pertaas",
				Name:      "worker_cpu_seconds_total",
				Help:      "Cumulative CPU time in seconds consumed by k6 workers by execution mode.",
			},
			[]string{"execution_mode"},
		),
		workerPeakMemoryBytes: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Namespace: "pertaas",
				Name:      "worker_peak_memory_bytes",
				Help:      "Peak memory usage in bytes observed for completed worker executions.",
				Buckets:   prometheus.ExponentialBuckets(8*1024*1024, 2, 10),
			},
			[]string{"execution_mode"},
		),
		scheduleRuns:         prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "pertaas", Name: "scheduled_test_attempts_total", Help: "Scheduled test attempts submitted to the existing job queue, by result."}, []string{"result"}),
		distributedActive:    prometheus.NewGauge(prometheus.GaugeOpts{Namespace: "pertaas", Name: "distributed_active_tests", Help: "Current number of active distributed parent tests."}),
		distributedPods:      prometheus.NewGauge(prometheus.GaugeOpts{Namespace: "pertaas", Name: "distributed_worker_pods", Help: "Current ready worker pods in distributed tests on this backend."}),
		distributedStartup:   prometheus.NewHistogram(prometheus.HistogramOpts{Namespace: "pertaas", Name: "distributed_worker_startup_seconds", Help: "Worker creation to readiness duration.", Buckets: prometheus.DefBuckets}),
		distributedExecution: prometheus.NewHistogram(prometheus.HistogramOpts{Namespace: "pertaas", Name: "distributed_worker_execution_seconds", Help: "Individual distributed k6 worker execution duration.", Buckets: prometheus.DefBuckets}),
		distributedFailures:  prometheus.NewCounter(prometheus.CounterOpts{Namespace: "pertaas", Name: "distributed_worker_failures_total", Help: "Distributed k6 workers that failed, timed out, or were cancelled."}),
		distributedFinished:  prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "pertaas", Name: "distributed_tests_completed_total", Help: "Distributed parent tests completed by terminal status."}, []string{"status"}),
		queueReader:          queueReader,
		activeWorkerRes:      make(map[string]map[string]workerResourceSample),
	}

	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		c.requestsTotal,
		c.requestDuration,
		c.errorsTotal,
		c.inFlightRequests,
		c.runningWorkers,
		c.workerFailures,
		c.jobsFinished,
		c.jobDuration,
		c.workerCPUUsagePercent,
		c.workerMemoryBytes,
		c.workerCPUSecondsTotal,
		c.workerPeakMemoryBytes,
		c.scheduleRuns,
		c.distributedActive,
		c.distributedPods,
		c.distributedStartup,
		c.distributedExecution,
		c.distributedFailures,
		c.distributedFinished,
		&queueStatsCollector{parent: c},
	)

	// Pre-initialize known execution mode label combinations so Grafana renders zero baselines cleanly.
	for _, mode := range []string{"docker", "kubernetes", "local"} {
		c.runningWorkers.WithLabelValues(mode).Set(0)
		c.workerCPUUsagePercent.WithLabelValues(mode).Set(0)
		c.workerMemoryBytes.WithLabelValues(mode).Set(0)
		c.workerCPUSecondsTotal.WithLabelValues(mode).Add(0)
		_, _ = c.workerPeakMemoryBytes.GetMetricWithLabelValues(mode)
		for _, reason := range []string{"execution_error", "timeout", "validation_error", "decrypt_error", "reconcile_error"} {
			c.workerFailures.WithLabelValues(mode, reason).Add(0)
		}
		for _, status := range []string{"COMPLETED", "FAILED", "CANCELLED", "TIMED_OUT"} {
			c.jobsFinished.WithLabelValues(mode, status).Add(0)
			_, _ = c.jobDuration.GetMetricWithLabelValues(mode, status)
		}
	}

	c.handler = promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		EnableOpenMetrics: true,
	})
	return c
}

// RecordDistributedWorkerReady records worker startup and current pod count without identifiers.
func (c *Collector) RecordDistributedWorkerReady(startup time.Duration) {
	c.distributedPods.Inc()
	c.distributedStartup.Observe(startup.Seconds())
}

func (c *Collector) RecordDistributedWorkerFinished(wasReady bool, execution time.Duration, failed bool) {
	if wasReady {
		c.distributedPods.Dec()
	}
	if execution >= 0 {
		c.distributedExecution.Observe(execution.Seconds())
	}
	if failed {
		c.distributedFailures.Inc()
	}
}

func (c *Collector) RecordDistributedTestStarted() { c.distributedActive.Inc() }

func (c *Collector) RecordDistributedTestFinished(status string) {
	c.distributedActive.Dec()
	switch status {
	case "COMPLETED", "FAILED", "CANCELLED", "TIMED_OUT":
	default:
		status = "FAILED"
	}
	c.distributedFinished.WithLabelValues(status).Inc()
}

// RecordScheduledTestAttempt records safe, low-cardinality scheduler outcomes.
func (c *Collector) RecordScheduledTestAttempt(result string) {
	if result != "queued" && result != "failed" {
		result = "failed"
	}
	c.scheduleRuns.WithLabelValues(result).Inc()
}

// SetQueueReader sets or replaces the PostgreSQL queue counter used on scrapes.
func (c *Collector) SetQueueReader(reader JobQueueCountReader) {
	c.queueReaderMu.Lock()
	c.queueReader = reader
	c.queueReaderMu.Unlock()
}

// Handler returns the HTTP handler serving Prometheus metrics in exposition format.
func (c *Collector) Handler() http.Handler {
	return c.handler
}

// Registry exposes the underlying *prometheus.Registry for testing and custom integrations.
func (c *Collector) Registry() *prometheus.Registry {
	return c.registry
}

// IncInFlightRequests increments in-flight HTTP request gauge.
func (c *Collector) IncInFlightRequests() {
	c.inFlightRequests.Inc()
}

// DecInFlightRequests decrements in-flight HTTP request gauge.
func (c *Collector) DecInFlightRequests() {
	c.inFlightRequests.Dec()
}

// ObserveHTTPRequest records backend request count, latency, and error counters when status >= 400.
func (c *Collector) ObserveHTTPRequest(method, route, status string, statusCode int, duration time.Duration) {
	method = normalizeMethod(method)
	route = normalizeRoute(route)

	c.requestsTotal.WithLabelValues(method, route, status).Inc()
	c.requestDuration.WithLabelValues(method, route, status).Observe(duration.Seconds())

	if statusCode >= 400 {
		errorClass := "4xx"
		if statusCode >= 500 {
			errorClass = "5xx"
		}
		c.errorsTotal.WithLabelValues(method, route, status, errorClass).Inc()
	}
}

// SetQueuedAndActiveCounts updates in-memory fallback counts when no DB queue reader is configured.
func (c *Collector) SetQueuedAndActiveCounts(queued, active int) {
	if queued < 0 {
		queued = 0
	}
	if active < 0 {
		active = 0
	}
	c.inMemQueued.Store(int64(queued))
	c.inMemActive.Store(int64(active))
}

// RecordJobEnqueued updates in-memory queued count fallback on enqueue.
func (c *Collector) RecordJobEnqueued() {
	c.inMemQueued.Add(1)
}

// RecordJobClaimed updates in-memory queued/active counts when a job transitions QUEUED -> RUNNING.
func (c *Collector) RecordJobClaimed() {
	for {
		cur := c.inMemQueued.Load()
		if cur <= 0 || c.inMemQueued.CompareAndSwap(cur, cur-1) {
			break
		}
	}
	c.inMemActive.Add(1)
}

// RecordJobDequeuedCancelled updates in-memory queued count if a queued job is cancelled before execution.
func (c *Collector) RecordJobDequeuedCancelled() {
	for {
		cur := c.inMemQueued.Load()
		if cur <= 0 || c.inMemQueued.CompareAndSwap(cur, cur-1) {
			break
		}
	}
}

// RecordWorkerStarted marks a worker execution slot as running for mode.
func (c *Collector) RecordWorkerStarted(mode string) {
	mode = normalizeExecutionMode(mode)
	c.runningWorkers.WithLabelValues(mode).Inc()
}

// RecordWorkerFinished decrements running workers, decrements active fallback gauge, records completion status & duration,
// and records worker failure counters when failureReason is non-empty.
func (c *Collector) RecordWorkerFinished(mode, terminalStatus, failureReason string, duration time.Duration) {
	mode = normalizeExecutionMode(mode)
	c.runningWorkers.WithLabelValues(mode).Dec()

	for {
		cur := c.inMemActive.Load()
		if cur <= 0 || c.inMemActive.CompareAndSwap(cur, cur-1) {
			break
		}
	}

	if terminalStatus != "" {
		c.jobsFinished.WithLabelValues(mode, terminalStatus).Inc()
		if duration >= 0 {
			c.jobDuration.WithLabelValues(mode, terminalStatus).Observe(duration.Seconds())
		}
	}
	if failureReason != "" {
		c.workerFailures.WithLabelValues(mode, failureReason).Inc()
	}
}

// RecordWorkerFailure increments the worker failure counter directly (e.g. reconciliation failures).
func (c *Collector) RecordWorkerFailure(mode, reason string) {
	mode = normalizeExecutionMode(mode)
	if reason == "" {
		reason = "execution_error"
	}
	c.workerFailures.WithLabelValues(mode, reason).Inc()
}

// UpdateWorkerResources records live CPU percentage and memory bytes for an active worker job without adding high-cardinality labels.
func (c *Collector) UpdateWorkerResources(mode, jobID string, cpuPercent float64, memoryBytes uint64) {
	mode = normalizeExecutionMode(mode)
	if jobID == "" {
		jobID = "_default"
	}
	if cpuPercent < 0 {
		cpuPercent = 0
	}

	c.workerResMu.Lock()
	byJob, ok := c.activeWorkerRes[mode]
	if !ok {
		byJob = make(map[string]workerResourceSample)
		c.activeWorkerRes[mode] = byJob
	}
	byJob[jobID] = workerResourceSample{
		cpuPercent:  cpuPercent,
		memoryBytes: memoryBytes,
	}
	totalCPU, totalMem := sumWorkerSamples(byJob)
	c.workerResMu.Unlock()

	c.workerCPUUsagePercent.WithLabelValues(mode).Set(totalCPU)
	c.workerMemoryBytes.WithLabelValues(mode).Set(float64(totalMem))
}

// ClearWorkerResources removes a finished worker job's live sample and updates mode totals.
func (c *Collector) ClearWorkerResources(mode, jobID string) {
	mode = normalizeExecutionMode(mode)
	if jobID == "" {
		jobID = "_default"
	}

	c.workerResMu.Lock()
	byJob, ok := c.activeWorkerRes[mode]
	if ok {
		delete(byJob, jobID)
	}
	totalCPU, totalMem := sumWorkerSamples(byJob)
	c.workerResMu.Unlock()

	c.workerCPUUsagePercent.WithLabelValues(mode).Set(totalCPU)
	c.workerMemoryBytes.WithLabelValues(mode).Set(float64(totalMem))
}

// ObserveWorkerResourceUsage records cumulative CPU seconds and peak memory bytes from a worker run.
func (c *Collector) ObserveWorkerResourceUsage(mode string, cpuSeconds float64, peakMemoryBytes uint64) {
	mode = normalizeExecutionMode(mode)
	if cpuSeconds > 0 {
		c.workerCPUSecondsTotal.WithLabelValues(mode).Add(cpuSeconds)
	}
	if peakMemoryBytes > 0 {
		c.workerPeakMemoryBytes.WithLabelValues(mode).Observe(float64(peakMemoryBytes))
	}
}

func sumWorkerSamples(byJob map[string]workerResourceSample) (float64, uint64) {
	var totalCPU float64
	var totalMem uint64
	for _, s := range byJob {
		totalCPU += s.cpuPercent
		totalMem += s.memoryBytes
	}
	return totalCPU, totalMem
}

func normalizeMethod(method string) string {
	switch strings.ToUpper(strings.TrimSpace(method)) {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodHead:
		return strings.ToUpper(strings.TrimSpace(method))
	default:
		return "OTHER"
	}
}

func normalizeRoute(route string) string {
	trimmed := strings.TrimSpace(route)
	if trimmed == "" {
		return "unmatched"
	}
	return trimmed
}

func normalizeExecutionMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "docker", "kubernetes", "local":
		return strings.ToLower(strings.TrimSpace(mode))
	case "k8s":
		return "kubernetes"
	default:
		return "unknown"
	}
}

type queueStatsCollector struct {
	parent     *Collector
	activeDesc *prometheus.Desc
	queuedDesc *prometheus.Desc
	dbUpDesc   *prometheus.Desc
}

func (q *queueStatsCollector) ensureDescs() {
	if q.activeDesc == nil {
		q.activeDesc = prometheus.NewDesc(
			"pertaas_active_test_jobs",
			"Current number of active (RUNNING) test jobs.",
			nil, nil,
		)
	}
	if q.queuedDesc == nil {
		q.queuedDesc = prometheus.NewDesc(
			"pertaas_queued_test_jobs",
			"Current number of queued (QUEUED) test jobs awaiting worker pickup.",
			nil, nil,
		)
	}
	if q.dbUpDesc == nil {
		q.dbUpDesc = prometheus.NewDesc(
			"pertaas_db_up",
			"Whether PostgreSQL queue count queries succeed on Prometheus scrape (1=up, 0=down).",
			nil, nil,
		)
	}
}

func (q *queueStatsCollector) Describe(ch chan<- *prometheus.Desc) {
	q.ensureDescs()
	ch <- q.activeDesc
	ch <- q.queuedDesc
	ch <- q.dbUpDesc
}

func (q *queueStatsCollector) Collect(ch chan<- prometheus.Metric) {
	q.ensureDescs()

	q.parent.queueReaderMu.RLock()
	reader := q.parent.queueReader
	q.parent.queueReaderMu.RUnlock()

	queued := float64(q.parent.inMemQueued.Load())
	active := float64(q.parent.inMemActive.Load())
	dbUp := 0.0

	if reader != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		dbQueued, dbActive, err := reader.CountQueueAndActive(ctx)
		cancel()
		if err == nil {
			queued = float64(dbQueued)
			active = float64(dbActive)
			dbUp = 1.0
		}
	} else {
		// Without DB reader configured (e.g. isolated tests), still emit valid gauge values.
		dbUp = 0.0
	}

	ch <- prometheus.MustNewConstMetric(q.activeDesc, prometheus.GaugeValue, active)
	ch <- prometheus.MustNewConstMetric(q.queuedDesc, prometheus.GaugeValue, queued)
	ch <- prometheus.MustNewConstMetric(q.dbUpDesc, prometheus.GaugeValue, dbUp)
}
