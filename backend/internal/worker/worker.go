package worker

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/k6runner"
	"github.com/kkxrthik/perfor_sas/backend/internal/metrics"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

// JobExecutor runs a prepared k6 ExecutionSpec and returns captured output and status.
type JobExecutor interface {
	Run(ctx context.Context, spec k6runner.ExecutionSpec) k6runner.RunResult
}

// JobReconciler reconciles active external jobs (such as Kubernetes Jobs) after a worker restart or crash.
type JobReconciler interface {
	ReconcileJob(ctx context.Context, job models.TestJob, spec k6runner.ExecutionSpec) (done bool, res k6runner.RunResult)
}

type DistributedJobExecutor interface {
	RunDistributed(context.Context, k6runner.ExecutionSpec, []models.DistributedWorkerJob) k6runner.RunResult
}
type DistributedJobReconciler interface {
	ReconcileDistributedJob(context.Context, models.TestJob, []models.DistributedWorkerJob, k6runner.ExecutionSpec) (bool, k6runner.RunResult)
}
type DistributedJobCanceller interface {
	CancelDistributedWorkers(context.Context, models.TestJob, []models.DistributedWorkerJob)
}

// TargetURLValidator re-validates a stored endpoint URL immediately before execution.
type TargetURLValidator interface {
	RevalidateForExecution(ctx context.Context, targetURL string) ([]netip.Addr, error)
}

// Worker claims QUEUED jobs from PostgreSQL, generates and executes k6 scripts,
// tracks active cancellations, and persists execution outputs and status updates.
type Worker struct {
	jobRepo           repository.TestJobRepository
	resultRepo        repository.TestResultRepository
	k8sStore          repository.K8sMetadataStore
	reconciler        JobReconciler
	configSvc         *service.TestConfigService
	urlValidator      TargetURLValidator
	executor          JobExecutor
	limits            config.TestLimitsConfig
	pollInterval      time.Duration
	reconcileInterval time.Duration
	executionMode     string
	metrics           *metrics.Collector
	logger            *log.Logger

	notifyCh chan struct{}

	mu               sync.Mutex
	activeCancels    map[string]context.CancelFunc
	wg               sync.WaitGroup
	distributedStore repository.DistributedWorkerStore
}

// SetResultRepository attaches persistence for parsed k6 performance metrics.
func (w *Worker) SetResultRepository(repo repository.TestResultRepository) {
	w.resultRepo = repo
}

// SetReconcileInterval sets how often orphaned external (Kubernetes) jobs are reconciled with PostgreSQL.
func (w *Worker) SetReconcileInterval(d time.Duration) {
	w.reconcileInterval = d
}

// SetMetricsCollector attaches Prometheus infrastructure metrics recording for worker lifecycle events.
func (w *Worker) SetMetricsCollector(collector *metrics.Collector, executionMode string) {
	w.metrics = collector
	w.executionMode = executionMode
}

// NewWorker constructs a background test execution Worker.
func NewWorker(
	jobRepo repository.TestJobRepository,
	configSvc *service.TestConfigService,
	urlValidator TargetURLValidator,
	executor JobExecutor,
	limits config.TestLimitsConfig,
	pollInterval time.Duration,
	logger *log.Logger,
) *Worker {
	if urlValidator == nil {
		urlValidator = security.NewURLValidator()
	}
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	if logger == nil {
		logger = log.Default()
	}
	w := &Worker{
		jobRepo:       jobRepo,
		configSvc:     configSvc,
		urlValidator:  urlValidator,
		executor:      executor,
		limits:        limits,
		pollInterval:  pollInterval,
		logger:        logger,
		notifyCh:      make(chan struct{}, 1),
		activeCancels: make(map[string]context.CancelFunc),
	}
	if store, ok := jobRepo.(repository.K8sMetadataStore); ok {
		w.k8sStore = store
	}
	if rec, ok := executor.(JobReconciler); ok {
		w.reconciler = rec
	}
	if store, ok := jobRepo.(repository.DistributedWorkerStore); ok {
		w.distributedStore = store
	}
	return w
}

// NotifyQueued wakes the worker loop immediately when a new job is enqueued.
func (w *Worker) NotifyQueued() {
	select {
	case w.notifyCh <- struct{}{}:
	default:
	}
}

// CancelRunningJob cancels an in-flight k6 execution for jobID, if running on this worker.
func (w *Worker) CancelRunningJob(jobID string) {
	w.mu.Lock()
	cancel, ok := w.activeCancels[jobID]
	w.mu.Unlock()
	if ok && cancel != nil {
		cancel()
		return
	}
	if w.distributedStore != nil {
		if parent, err := w.jobRepo.GetByID(context.Background(), jobID); err == nil && parent.Configuration.Distributed != nil {
			if children, e := w.distributedStore.ListDistributedWorkers(context.Background(), jobID); e == nil {
				if c, ok := w.executor.(DistributedJobCanceller); ok {
					c.CancelDistributedWorkers(context.Background(), parent, children)
				}
			}
		}
	}
}

// Start runs the worker dispatch loop until ctx is cancelled and waits for active jobs to drain.
func (w *Worker) Start(ctx context.Context) {
	if w.jobRepo == nil || w.executor == nil {
		return
	}

	maxWorkers := w.limits.MaxConcurrentJobsGlobal
	if maxWorkers < 1 {
		maxWorkers = 1
	}
	sem := make(chan struct{}, maxWorkers)

	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	var reconcileCh <-chan time.Time
	if w.reconciler != nil && w.k8sStore != nil && w.reconcileInterval > 0 {
		if err := w.ReconcileOnce(ctx); err != nil && ctx.Err() == nil {
			w.logger.Printf("initial kubernetes reconciliation error: %v", err)
		}
		reconcileTicker := time.NewTicker(w.reconcileInterval)
		defer reconcileTicker.Stop()
		reconcileCh = reconcileTicker.C
	}

	w.logger.Printf("test execution worker started (poll_interval=%s max_concurrent=%d)", w.pollInterval, maxWorkers)

	for {
		w.dispatchAvailable(ctx, sem)

		select {
		case <-ctx.Done():
			w.logger.Printf("test execution worker stopping, waiting for active jobs")
			w.wg.Wait()
			w.logger.Printf("test execution worker stopped")
			return
		case <-w.notifyCh:
		case <-ticker.C:
		case <-reconcileCh:
			if err := w.ReconcileOnce(ctx); err != nil && ctx.Err() == nil {
				w.logger.Printf("kubernetes reconciliation error: %v", err)
			}
		}
	}
}

// ReconcileOnce inspects PostgreSQL RUNNING Kubernetes jobs not currently tracked in-memory
// by this worker (for example after a backend crash/restart) and syncs terminal state + cleanup.
func (w *Worker) ReconcileOnce(ctx context.Context) error {
	if w.reconciler == nil || w.k8sStore == nil {
		return nil
	}
	jobs, err := w.k8sStore.ListActiveK8sJobs(ctx)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if w.isLocallyActive(job.ID) {
			continue
		}
		var secrets service.ProtectedSecrets
		if job.EncryptedSecrets != "" && w.configSvc != nil {
			secrets, _ = w.configSvc.DecryptRawSecrets(job.EncryptedSecrets)
		}
		spec := buildExecutionSpec(job, secrets)
		done, res := w.reconciler.ReconcileJob(ctx, job, spec)
		if !done {
			continue
		}
		w.saveJobOutcome(context.Background(), job.ID, res, false, 0)
	}
	if w.distributedStore != nil {
		parents, e := w.distributedStore.ListActiveDistributedParents(ctx)
		if e != nil {
			return e
		}
		if reconciler, ok := w.executor.(DistributedJobReconciler); ok {
			for _, parent := range parents {
				if w.isLocallyActive(parent.ID) {
					continue
				}
				children, listErr := w.distributedStore.ListDistributedWorkers(ctx, parent.ID)
				if listErr != nil {
					continue
				}
				var secrets service.ProtectedSecrets
				if parent.EncryptedSecrets != "" && w.configSvc != nil {
					secrets, _ = w.configSvc.DecryptRawSecrets(parent.EncryptedSecrets)
				}
				spec := buildExecutionSpec(parent, secrets)
				done, res := reconciler.ReconcileDistributedJob(ctx, parent, children, spec)
				if done {
					w.saveJobOutcome(context.Background(), parent.ID, res, false, 0)
				}
			}
		}
	}
	return nil
}

func (w *Worker) isLocallyActive(jobID string) bool {
	w.mu.Lock()
	_, ok := w.activeCancels[jobID]
	w.mu.Unlock()
	return ok
}

func (w *Worker) dispatchAvailable(ctx context.Context, sem chan struct{}) {
	for {
		if ctx.Err() != nil {
			return
		}

		select {
		case sem <- struct{}{}:
		default:
			return
		}

		job, err := w.jobRepo.ClaimNextJob(ctx, w.limits.MaxConcurrentJobsGlobal, w.limits.MaxConcurrentJobsPerUser)
		if err != nil {
			<-sem
			if !errors.Is(err, repository.ErrNoQueuedJobs) && ctx.Err() == nil {
				w.logger.Printf("worker failed to claim queued job: %v", err)
			}
			return
		}

		w.wg.Add(1)
		go func(claimed models.TestJob) {
			defer w.wg.Done()
			defer func() { <-sem }()
			w.executeClaimedJob(ctx, claimed)
		}(job)
	}
}

// ProcessNext synchronously claims and executes at most one QUEUED job.
func (w *Worker) ProcessNext(ctx context.Context) (bool, error) {
	if w.jobRepo == nil || w.executor == nil {
		return false, service.ErrServiceUnavailable
	}

	job, err := w.jobRepo.ClaimNextJob(ctx, w.limits.MaxConcurrentJobsGlobal, w.limits.MaxConcurrentJobsPerUser)
	if err != nil {
		if errors.Is(err, repository.ErrNoQueuedJobs) {
			return false, nil
		}
		return false, err
	}

	w.executeClaimedJob(ctx, job)
	return true, nil
}

func (w *Worker) executeClaimedJob(parentCtx context.Context, job models.TestJob) {
	jobCtx, cancel := context.WithCancel(parentCtx)
	w.registerCancel(job.ID, cancel)
	defer func() {
		cancel()
		w.unregisterCancel(job.ID)
	}()

	execStart := time.Now()
	if w.metrics != nil {
		w.metrics.RecordJobClaimed()
		w.metrics.RecordWorkerStarted(w.executionMode)
	}

	w.logger.Printf("executing job id=%s method=%s vus=%d duration=%ds", job.ID, job.Configuration.Method, job.Configuration.VirtualUsers, job.Configuration.DurationSeconds)

	saveCtx := context.Background()

	var secrets service.ProtectedSecrets
	if job.EncryptedSecrets != "" {
		if w.configSvc == nil {
			w.failJob(saveCtx, job.ID, nil, "", "", "secret decryption service unavailable", "decrypt_error", time.Since(execStart))
			return
		}
		var err error
		secrets, err = w.configSvc.DecryptRawSecrets(job.EncryptedSecrets)
		if err != nil {
			w.failJob(saveCtx, job.ID, nil, "", "", "failed to decrypt job authentication configuration", "decrypt_error", time.Since(execStart))
			return
		}
	}

	validatedIPs, err := w.urlValidator.RevalidateForExecution(jobCtx, job.Configuration.URL)
	if err != nil {
		w.failJob(saveCtx, job.ID, nil, "", "", fmt.Sprintf("target URL validation failed prior to execution: %v", err), "validation_error", time.Since(execStart))
		return
	}

	spec := buildExecutionSpec(job, secrets)
	for _, ip := range validatedIPs {
		spec.ResolvedIPs = append(spec.ResolvedIPs, ip.String())
	}
	var res k6runner.RunResult
	if job.Configuration.Distributed != nil {
		if w.distributedStore == nil {
			res = k6runner.RunResult{ExitCode: -1, StartedAt: time.Now().UTC(), EndedAt: time.Now().UTC(), Err: errors.New("distributed worker persistence unavailable")}
		} else if executor, ok := w.executor.(DistributedJobExecutor); !ok {
			res = k6runner.RunResult{ExitCode: -1, StartedAt: time.Now().UTC(), EndedAt: time.Now().UTC(), Err: errors.New("executor does not support distributed jobs")}
		} else if children, listErr := w.distributedStore.ListDistributedWorkers(jobCtx, job.ID); listErr != nil {
			res = k6runner.RunResult{ExitCode: -1, StartedAt: time.Now().UTC(), EndedAt: time.Now().UTC(), Err: fmt.Errorf("load distributed workers: %w", listErr)}
		} else {
			res = executor.RunDistributed(jobCtx, spec, children)
		}
	} else {
		res = w.executor.Run(jobCtx, spec)
	}
	w.saveJobOutcome(saveCtx, job.ID, res, true, time.Since(execStart))
}

func (w *Worker) saveJobOutcome(saveCtx context.Context, jobID string, res k6runner.RunResult, isLocalExecution bool, elapsed time.Duration) {
	exitCode := res.ExitCode

	var targetStatus models.JobStatus
	var errMsg string
	var failureReason string
	switch {
	case res.Cancelled:
		targetStatus = models.JobStatusCancelled
		errMsg = "test execution cancelled"
	case res.TimedOut:
		targetStatus = models.JobStatusTimedOut
		errMsg = "test execution timed out"
		failureReason = "timeout"
	case res.Err != nil:
		targetStatus = models.JobStatusFailed
		errMsg = res.Err.Error()
		failureReason = "execution_error"
		if !isLocalExecution {
			failureReason = "reconcile_error"
		}
	default:
		targetStatus = models.JobStatusCompleted
	}

	if w.metrics != nil {
		dur := elapsed
		if dur <= 0 && !res.StartedAt.IsZero() && !res.EndedAt.IsZero() {
			dur = res.EndedAt.Sub(res.StartedAt)
		}
		if isLocalExecution {
			w.metrics.RecordWorkerFinished(w.executionMode, string(targetStatus), failureReason, dur)
		} else if failureReason != "" {
			w.metrics.RecordWorkerFailure(w.executionMode, failureReason)
		}
	}

	updated, err := w.jobRepo.SaveExecutionResult(saveCtx, jobID, targetStatus, res.Stdout, res.Stderr, &exitCode, errMsg)
	if err != nil {
		w.logger.Printf("failed to save execution result for job id=%s: %v", jobID, err)
		return
	}

	w.persistParsedMetrics(saveCtx, updated, res)
	w.logger.Printf("finished job id=%s status=%s exit_code=%d", updated.ID, updated.Status, exitCode)
}

func (w *Worker) persistParsedMetrics(ctx context.Context, job models.TestJob, res k6runner.RunResult) {
	if w.resultRepo == nil || job.Status == models.JobStatusCancelled {
		return
	}

	var parsed k6runner.ParsedMetrics
	if res.AggregatedMetrics != nil {
		parsed = *res.AggregatedMetrics
	} else {
		var err error
		parsed, err = k6runner.ParseMetrics(res.SummaryJSON, res.Stdout, res.ExitCode)
		if err != nil {
			w.logger.Printf("skipping metrics persistence for job id=%s: %v", job.ID, err)
			return
		}
	}

	if res.ThresholdsFailed {
		parsed.ThresholdsPassed = false
	}

	actualVUs := parsed.ActualVirtualUsers
	if actualVUs <= 0 {
		actualVUs = job.Configuration.VirtualUsers
	}

	startedAt := res.StartedAt
	if startedAt.IsZero() {
		if job.StartedAt != nil {
			startedAt = job.StartedAt.UTC()
		} else {
			startedAt = job.CreatedAt.UTC()
		}
	}
	endedAt := res.EndedAt
	if endedAt.IsZero() {
		if job.CompletedAt != nil {
			endedAt = job.CompletedAt.UTC()
		} else {
			endedAt = time.Now().UTC()
		}
	}

	result := models.TestResult{
		ID:                 uuid.NewString(),
		JobID:              job.ID,
		TotalRequests:      parsed.TotalRequests,
		SuccessfulRequests: parsed.SuccessfulRequests,
		FailedRequests:     parsed.FailedRequests,
		AverageLatency:     parsed.AverageLatency,
		MinLatency:         parsed.MinLatency,
		MaxLatency:         parsed.MaxLatency,
		MedianLatency:      parsed.MedianLatency,
		P90Latency:         parsed.P90Latency,
		P95Latency:         parsed.P95Latency,
		P99Latency:         parsed.P99Latency,
		RequestsPerSecond:  parsed.RequestsPerSecond,
		ErrorRate:          parsed.ErrorRate,
		TotalIterations:    parsed.TotalIterations,
		ActualVirtualUsers: actualVUs,
		ThresholdsPassed:   parsed.ThresholdsPassed,
		TestStartedAt:      startedAt,
		TestEndedAt:        endedAt,
	}

	eval := service.EvaluateThresholds(job.Configuration.Thresholds, result, result.ThresholdsPassed)
	result.ThresholdsPassed = eval.Passed
	result.ThresholdEvaluation = &eval

	if _, inserted, err := w.resultRepo.CreateIfAbsent(ctx, result); err != nil {
		w.logger.Printf("failed to persist parsed metrics for job id=%s: %v", job.ID, err)
	} else if !inserted {
		w.logger.Printf("metrics already recorded for job id=%s; skipping duplicate insert", job.ID)
	}
}

func (w *Worker) failJob(ctx context.Context, jobID string, exitCode *int, stdout, stderr, reason, failureReason string, elapsed time.Duration) {
	if w.metrics != nil {
		w.metrics.RecordWorkerFinished(w.executionMode, string(models.JobStatusFailed), failureReason, elapsed)
	}
	if _, err := w.jobRepo.SaveExecutionResult(ctx, jobID, models.JobStatusFailed, stdout, stderr, exitCode, reason); err != nil {
		w.logger.Printf("failed to record failure for job id=%s: %v", jobID, err)
	}
}

func (w *Worker) registerCancel(jobID string, cancel context.CancelFunc) {
	w.mu.Lock()
	w.activeCancels[jobID] = cancel
	w.mu.Unlock()
}

func (w *Worker) unregisterCancel(jobID string) {
	w.mu.Lock()
	delete(w.activeCancels, jobID)
	w.mu.Unlock()
}

func buildExecutionSpec(job models.TestJob, secrets service.ProtectedSecrets) k6runner.ExecutionSpec {
	headers := make(map[string]string, len(job.Configuration.Headers)+len(secrets.SensitiveHeaders)+1)
	for k, v := range job.Configuration.Headers {
		headers[k] = v
	}
	for k, v := range secrets.SensitiveHeaders {
		headers[k] = v
	}

	switch secrets.Auth.Type {
	case "bearer":
		if secrets.Auth.Token != "" {
			headers["Authorization"] = "Bearer " + secrets.Auth.Token
		}
	case "api_key":
		if secrets.Auth.HeaderName != "" && secrets.Auth.APIKey != "" {
			headers[secrets.Auth.HeaderName] = secrets.Auth.APIKey
		}
	case "basic":
		if secrets.Auth.Username != "" {
			encoded := base64.StdEncoding.EncodeToString([]byte(secrets.Auth.Username + ":" + secrets.Auth.Password))
			headers["Authorization"] = "Basic " + encoded
		}
	}

	spec := k6runner.ExecutionSpec{
		JobID:           job.ID,
		URL:             job.Configuration.URL,
		Method:          job.Configuration.Method,
		VirtualUsers:    job.Configuration.VirtualUsers,
		DurationSeconds: job.Configuration.DurationSeconds,
		TimeoutSeconds:  job.Configuration.TimeoutSeconds,
		Headers:         headers,
		Body:            job.Configuration.Body,
	}
	if job.Configuration.Distributed != nil && job.Configuration.Distributed.StartAt != nil {
		spec.StartAt = *job.Configuration.Distributed.StartAt
	}
	return spec
}
