package k6runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

const (
	k8sPartOfLabel     = "app.kubernetes.io/part-of"
	k8sComponentLabel  = "app.kubernetes.io/component"
	k8sManagedByLabel  = "app.kubernetes.io/managed-by"
	k8sJobIDLabel      = "pertaas.io/job-id"
	k8sWorkerContainer = "k6-worker"
)

// K8sRunner executes performance tests as isolated ephemeral Kubernetes Jobs inside a dedicated namespace.
type K8sRunner struct {
	cfg                config.K8sConfig
	k6Cfg              config.K6Config
	client             kubernetes.Interface
	tracker            repository.K8sMetadataStore
	distributedStore   repository.DistributedWorkerStore
	distributedMetrics interface {
		RecordDistributedTestStarted()
		RecordDistributedTestFinished(string)
		RecordDistributedWorkerReady(time.Duration)
		RecordDistributedWorkerFinished(bool, time.Duration, bool)
	}
}

func (r *K8sRunner) SetDistributedMetrics(metrics interface {
	RecordDistributedTestStarted()
	RecordDistributedTestFinished(string)
	RecordDistributedWorkerReady(time.Duration)
	RecordDistributedWorkerFinished(bool, time.Duration, bool)
}) {
	r.distributedMetrics = metrics
}

// NewK8sClientset builds a Kubernetes clientset from in-cluster config or kubeconfig env settings.
func NewK8sClientset(cfg config.K8sConfig) (kubernetes.Interface, error) {
	restCfg, err := LoadK8sRESTConfig(cfg)
	if err != nil {
		return nil, err
	}
	if cfg.APITimeout > 0 {
		restCfg.Timeout = cfg.APITimeout
	}
	client, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, fmt.Errorf("create kubernetes clientset: %w", err)
	}
	return client, nil
}

// LoadK8sRESTConfig resolves *rest.Config according to K8S_IN_CLUSTER, K8S_KUBECONFIG, and K8S_CONTEXT.
func LoadK8sRESTConfig(cfg config.K8sConfig) (*rest.Config, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.InCluster))
	if mode == "" {
		mode = "auto"
	}

	if mode == "true" || mode == "auto" {
		inClusterCfg, err := rest.InClusterConfig()
		if err == nil {
			return inClusterCfg, nil
		}
		if mode == "true" {
			return nil, fmt.Errorf("load in-cluster kubernetes config: %w", err)
		}
		if !errors.Is(err, rest.ErrNotInCluster) {
			return nil, fmt.Errorf("load in-cluster kubernetes config: %w", err)
		}
	}

	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if cfg.KubeconfigPath != "" {
		loadingRules.ExplicitPath = cfg.KubeconfigPath
	} else if envPath := strings.TrimSpace(os.Getenv("KUBECONFIG")); envPath == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			defaultPath := filepath.Join(home, ".kube", "config")
			if _, statErr := os.Stat(defaultPath); statErr == nil {
				loadingRules.ExplicitPath = defaultPath
			}
		}
	}

	overrides := &clientcmd.ConfigOverrides{}
	if cfg.Context != "" {
		overrides.CurrentContext = cfg.Context
	}
	clientCfg := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides)
	restCfg, err := clientCfg.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("load kubeconfig: %w", err)
	}
	return restCfg, nil
}

// NewK8sRunner constructs a Kubernetes Job runner with defaults applied.
func NewK8sRunner(k8sCfg config.K8sConfig, k6Cfg config.K6Config, client kubernetes.Interface, tracker repository.K8sMetadataStore) *K8sRunner {
	if k8sCfg.Namespace == "" {
		k8sCfg.Namespace = "pertaas-workers"
	}
	if k8sCfg.WorkerImage == "" {
		if k6Cfg.WorkerImage != "" {
			k8sCfg.WorkerImage = k6Cfg.WorkerImage
		} else {
			k8sCfg.WorkerImage = "pertaas-k6-worker:local"
		}
	}
	if k8sCfg.ImagePullPolicy == "" {
		k8sCfg.ImagePullPolicy = "IfNotPresent"
	}
	if k8sCfg.ServiceAccountName == "" {
		k8sCfg.ServiceAccountName = "pertaas-k6-worker"
	}
	if k8sCfg.CPURequest == "" {
		k8sCfg.CPURequest = "250m"
	}
	if k8sCfg.CPULimit == "" {
		k8sCfg.CPULimit = "1000m"
	}
	if k8sCfg.MemoryRequest == "" {
		k8sCfg.MemoryRequest = "128Mi"
	}
	if k8sCfg.MemoryLimit == "" {
		k8sCfg.MemoryLimit = "512Mi"
	}
	if k8sCfg.JobTTLSeconds == 0 {
		k8sCfg.JobTTLSeconds = 300
	}
	if k8sCfg.PollInterval <= 0 {
		k8sCfg.PollInterval = 500 * time.Millisecond
	}
	if k8sCfg.APITimeout <= 0 {
		k8sCfg.APITimeout = 10 * time.Second
	}
	if k6Cfg.ExecutionGracePeriod <= 0 {
		k6Cfg.ExecutionGracePeriod = 15 * time.Second
	}
	distributedStore, _ := tracker.(repository.DistributedWorkerStore)
	return &K8sRunner{
		cfg:              k8sCfg,
		k6Cfg:            k6Cfg,
		client:           client,
		tracker:          tracker,
		distributedStore: distributedStore,
	}
}

// SetDistributedWorkerStore attaches durable child state for distributed Kubernetes runs.
func (r *K8sRunner) SetDistributedWorkerStore(store repository.DistributedWorkerStore) {
	r.distributedStore = store
}

// EnsureNamespace verifies or creates the dedicated worker namespace with restricted Pod Security labels.
// If the backend Role lacks cluster-level namespace permissions (Forbidden), it assumes an administrator pre-created it.
func (r *K8sRunner) EnsureNamespace(ctx context.Context) error {
	if r.client == nil {
		return errors.New("kubernetes client is not initialized")
	}
	apiCtx, cancel := context.WithTimeout(ctx, r.cfg.APITimeout)
	defer cancel()

	_, err := r.client.CoreV1().Namespaces().Get(apiCtx, r.cfg.Namespace, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if apierrors.IsForbidden(err) {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("check worker namespace %q: %w", r.cfg.Namespace, err)
	}

	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: r.cfg.Namespace,
			Labels: map[string]string{
				k8sPartOfLabel:                       "pertaas",
				k8sComponentLabel:                    "worker-namespace",
				"pod-security.kubernetes.io/enforce": "restricted",
				"pod-security.kubernetes.io/audit":   "restricted",
				"pod-security.kubernetes.io/warn":    "restricted",
			},
		},
	}
	_, createErr := r.client.CoreV1().Namespaces().Create(apiCtx, ns, metav1.CreateOptions{})
	if createErr != nil && !apierrors.IsAlreadyExists(createErr) && !apierrors.IsForbidden(createErr) {
		return fmt.Errorf("create worker namespace %q: %w", r.cfg.Namespace, createErr)
	}
	return nil
}

// Run creates an isolated Kubernetes Secret + Job for the validated test, tracks Job/Pod names,
// monitors execution to terminal status, collects redacted logs/metrics, and cleans up resources.
func (r *K8sRunner) Run(ctx context.Context, spec ExecutionSpec) RunResult {
	started := time.Now().UTC()
	if r.client == nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: errors.New("kubernetes client is not initialized")}
	}

	script, err := GenerateScript(spec)
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("generate k6 script: %w", err)}
	}

	if nsErr := r.EnsureNamespace(ctx); nsErr != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: nsErr}
	}

	ns := r.cfg.Namespace
	jobName, secretName, jobLabel := k8sResourceNames(spec.JobID)

	secretObj, jobObj, err := r.buildManifests(ns, jobName, secretName, jobLabel, script, spec)
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("build kubernetes job spec: %w", err)}
	}

	// Ensure created Secret, Job, and Pods are always cleaned up, even on failure/cancellation/timeout.
	defer r.cleanupResources(ns, jobName, secretName)

	createCtx, createCancel := context.WithTimeout(ctx, r.cfg.APITimeout)
	_, err = r.client.CoreV1().Secrets(ns).Create(createCtx, secretObj, metav1.CreateOptions{})
	createCancel()
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("duplicate kubernetes worker secret %q already exists", secretName)}
		}
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("create worker secret: %w", err)}
	}

	createJobCtx, createJobCancel := context.WithTimeout(ctx, r.cfg.APITimeout)
	createdJob, err := r.client.BatchV1().Jobs(ns).Create(createJobCtx, jobObj, metav1.CreateOptions{})
	createJobCancel()
	if err != nil {
		if apierrors.IsAlreadyExists(err) {
			return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("kubernetes job %q already exists (preventing duplicate execution)", jobName)}
		}
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("create kubernetes job: %w", err)}
	}

	r.attachSecretOwnerRef(ns, secretName, createdJob)
	r.recordExecutionMetadata(spec, ns, jobName, "")

	startDelay := time.Until(spec.StartAt)
	if spec.StartAt.IsZero() || startDelay < 0 {
		startDelay = 0
	}
	totalDeadline := time.Duration(spec.DurationSeconds+spec.TimeoutSeconds)*time.Second + startDelay + r.k6Cfg.ExecutionGracePeriod + 30*time.Second
	runCtx, cancelRun := context.WithTimeout(ctx, totalDeadline)
	defer cancelRun()

	return r.waitAndCollect(runCtx, ctx, ns, jobName, spec, started)
}

// RunDistributed launches independent Kubernetes Jobs with a shared future start instant.
// Every worker must report a Ready pod before that instant; one failed worker cancels its siblings.
func (r *K8sRunner) RunDistributed(ctx context.Context, parent ExecutionSpec, workers []models.DistributedWorkerJob) (result RunResult) {
	started := time.Now().UTC()
	if r.distributedMetrics != nil {
		r.distributedMetrics.RecordDistributedTestStarted()
	}
	defer func() {
		if r.distributedMetrics != nil {
			status := "COMPLETED"
			if result.Cancelled {
				status = "CANCELLED"
			} else if result.TimedOut {
				status = "TIMED_OUT"
			} else if result.Err != nil || result.ThresholdsFailed {
				status = "FAILED"
			}
			r.distributedMetrics.RecordDistributedTestFinished(status)
		}
	}()
	if r.client == nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: errors.New("kubernetes client is not initialized")}
	}
	if r.distributedStore == nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: errors.New("distributed worker persistence is unavailable")}
	}
	if len(workers) < 2 || len(workers) > models.MaxDistributedWorkers {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: errors.New("invalid distributed worker count")}
	}
	total := 0
	for _, w := range workers {
		if w.VirtualUsers < 1 {
			return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: errors.New("invalid worker virtual-user allocation")}
		}
		total += w.VirtualUsers
	}
	if total != parent.VirtualUsers {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: errors.New("distributed allocations do not equal requested virtual users")}
	}
	startAt := time.Now().UTC().Add(45 * time.Second)
	if !parent.StartAt.IsZero() {
		startAt = parent.StartAt.UTC()
	} else if err := r.distributedStore.SetDistributedStartAt(ctx, parent.JobID, startAt); err != nil {
		return RunResult{ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: fmt.Errorf("persist coordinated worker start: %w", err)}
	}
	groupCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan workerRunResult, len(workers))
	readyAt := make(map[string]time.Time, len(workers))
	for _, child := range workers {
		child := child
		go func() {
			spec := parent
			spec.JobID = child.ID
			spec.DistributedWorkerID = child.ID
			spec.VirtualUsers = child.VirtualUsers
			spec.StartAt = startAt
			_ = r.distributedStore.UpdateDistributedWorkerK8sMetadata(context.Background(), child.ID, "", "", "")
			res := r.Run(groupCtx, spec)
			results <- workerRunResult{worker: child, result: res}
		}()
	}
	remaining := len(workers)
	completed := map[string]workerRunResult{}
	failed := false
	timedOut := false
	process := func(item workerRunResult) {
		completed[item.worker.ID] = item
		worker := item.worker
		worker.Stdout = item.result.Stdout
		worker.Stderr = item.result.Stderr
		code := item.result.ExitCode
		worker.ExitCode = &code
		worker.StartedAt = &item.result.StartedAt
		worker.CompletedAt = &item.result.EndedAt
		switch {
		case item.result.Cancelled:
			worker.Status = models.JobStatusCancelled
		case item.result.TimedOut:
			worker.Status = models.JobStatusTimedOut
			timedOut = true
		case item.result.Err != nil:
			worker.Status = models.JobStatusFailed
		default:
			worker.Status = models.JobStatusCompleted
		}
		if parsed, e := ParseMetrics(item.result.SummaryJSON, item.result.Stdout, item.result.ExitCode); e == nil {
			worker.Metrics = &models.DistributedWorkerMetrics{TotalRequests: parsed.TotalRequests, SuccessfulRequests: parsed.SuccessfulRequests, FailedRequests: parsed.FailedRequests, AverageLatency: parsed.AverageLatency, MinLatency: parsed.MinLatency, MaxLatency: parsed.MaxLatency, MedianLatency: parsed.MedianLatency, P90Latency: parsed.P90Latency, P95Latency: parsed.P95Latency, P99Latency: parsed.P99Latency, RequestsPerSecond: parsed.RequestsPerSecond, ErrorRate: parsed.ErrorRate, TotalIterations: parsed.TotalIterations, ActualVirtualUsers: parsed.ActualVirtualUsers}
		}
		_ = r.distributedStore.SaveDistributedWorkerResult(context.Background(), worker)
		if worker.Status != models.JobStatusCompleted {
			failed = true
			cancel()
		}
		if r.distributedMetrics != nil {
			execution := time.Duration(-1)
			if !item.result.StartedAt.IsZero() && !item.result.EndedAt.IsZero() {
				execution = item.result.EndedAt.Sub(item.result.StartedAt)
			}
			_, wasReady := readyAt[item.worker.ID]
			r.distributedMetrics.RecordDistributedWorkerFinished(wasReady, execution, worker.Status != models.JobStatusCompleted)
		}
	}
	readinessTicker := time.NewTicker(200 * time.Millisecond)
	defer readinessTicker.Stop()
	ready := make([]bool, len(workers))
	readyCount := 0
	for readyCount < len(workers) && time.Now().Before(startAt) {
		for i, child := range workers {
			if ready[i] {
				continue
			}
			jobName, _, _ := k8sResourceNames(child.ID)
			pods, e := r.listJobPods(groupCtx, r.cfg.Namespace, jobName)
			if e == nil {
				for _, pod := range pods {
					for _, condition := range pod.Status.Conditions {
						if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
							ready[i] = true
							readyCount++
							if child.StartedAt == nil {
								now := time.Now().UTC()
								child.StartedAt = &now
								readyAt[child.ID] = now
								if r.distributedMetrics != nil {
									r.distributedMetrics.RecordDistributedWorkerReady(now.Sub(started))
								}
								_ = r.distributedStore.UpdateDistributedWorkerK8sMetadata(ctx, child.ID, r.cfg.Namespace, jobName, pod.Name)
							}
							break
						}
					}
					if ready[i] {
						break
					}
				}
			}
		}
		select {
		case item := <-results:
			remaining--
			process(item)
			if failed {
				for remaining > 0 {
					process(<-results)
					remaining--
				}
				return RunResult{Stdout: "Distributed worker startup failed; remaining workers were cancelled.", ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: errors.New("a distributed worker failed before coordinated start")}
			}
		case <-ctx.Done():
			cancel()
			for remaining > 0 {
				process(<-results)
				remaining--
			}
			return RunResult{ExitCode: -1, Cancelled: true, StartedAt: started, EndedAt: time.Now().UTC(), Err: context.Canceled}
		case <-readinessTicker.C:
		}
	}
	if readyCount < len(workers) {
		cancel()
		for remaining > 0 {
			process(<-results)
			remaining--
		}
		return RunResult{Stdout: "Not all distributed workers became ready before the shared start time.", ExitCode: -1, StartedAt: started, EndedAt: time.Now().UTC(), Err: errors.New("distributed worker readiness timeout")}
	}
	for remaining > 0 {
		select {
		case item := <-results:
			remaining--
			process(item)
		case <-ctx.Done():
			cancel()
			for remaining > 0 {
				process(<-results)
				remaining--
			}
			return RunResult{ExitCode: -1, Cancelled: true, StartedAt: startAt, EndedAt: time.Now().UTC(), Err: context.Canceled}
		}
	}
	if failed {
		return RunResult{Stdout: "At least one distributed worker failed; all sibling workers were cancelled.", ExitCode: -1, TimedOut: timedOut, StartedAt: startAt, EndedAt: time.Now().UTC(), Err: errors.New("distributed test failed because a worker did not complete")}
	}
	parsed := make([]ParsedMetrics, 0, len(workers))
	for _, child := range workers {
		res := completed[child.ID].result
		m, e := ParseMetrics(res.SummaryJSON, res.Stdout, res.ExitCode)
		if e != nil {
			return RunResult{ExitCode: -1, StartedAt: startAt, EndedAt: time.Now().UTC(), Err: fmt.Errorf("aggregate worker metrics: %w", e)}
		}
		if m.ActualVirtualUsers <= 0 {
			m.ActualVirtualUsers = child.VirtualUsers
		}
		parsed = append(parsed, m)
	}
	aggregated, err := AggregateMetrics(parsed, time.Duration(parent.DurationSeconds)*time.Second)
	if err != nil {
		return RunResult{ExitCode: -1, StartedAt: startAt, EndedAt: time.Now().UTC(), Err: err}
	}
	thresholdsFailed := false
	for _, item := range completed {
		if item.result.ThresholdsFailed {
			thresholdsFailed = true
		}
	}
	aggregated.ThresholdsPassed = !thresholdsFailed
	return RunResult{Stdout: fmt.Sprintf("Distributed test completed: %d workers, %d VUs, %d requests; latency percentiles merged from 10ms histogram buckets.\n", len(workers), aggregated.ActualVirtualUsers, aggregated.TotalRequests), ExitCode: 0, ThresholdsFailed: thresholdsFailed, StartedAt: startAt, EndedAt: time.Now().UTC(), AggregatedMetrics: &aggregated}
}

type workerRunResult struct {
	worker models.DistributedWorkerJob
	result RunResult
}

func (r *K8sRunner) ReconcileDistributedJob(ctx context.Context, parent models.TestJob, children []models.DistributedWorkerJob, parentSpec ExecutionSpec) (bool, RunResult) {
	if len(children) == 0 {
		return true, RunResult{ExitCode: -1, Err: errors.New("distributed parent has no worker records")}
	}
	failed := false
	timedOut := false
	pending := false
	parsed := []ParsedMetrics{}
	start := parentSpec.StartAt
	if start.IsZero() && parent.StartedAt != nil {
		start = parent.StartedAt.UTC()
	}
	end := time.Now().UTC()
	for childIndex := range children {
		child := children[childIndex]
		if !child.Status.IsTerminal() {
			name, _, _ := k8sResourceNames(child.ID)
			job := models.TestJob{ID: child.ID, K8sNamespace: child.Namespace, K8sJobName: child.K8sJobName}
			if job.K8sJobName == "" {
				job.K8sJobName = name
			}
			spec := parentSpec
			spec.JobID = child.ID
			spec.DistributedWorkerID = child.ID
			spec.VirtualUsers = child.VirtualUsers
			done, res := r.ReconcileJob(ctx, job, spec)
			if !done {
				pending = true
				continue
			}
			child.Stdout = res.Stdout
			child.Stderr = res.Stderr
			code := res.ExitCode
			child.ExitCode = &code
			child.CompletedAt = &res.EndedAt
			if res.Cancelled {
				child.Status = models.JobStatusCancelled
			} else if res.TimedOut {
				child.Status = models.JobStatusTimedOut
				timedOut = true
			} else if res.Err != nil {
				child.Status = models.JobStatusFailed
			} else {
				child.Status = models.JobStatusCompleted
			}
			if metrics, e := ParseMetrics(res.SummaryJSON, res.Stdout, res.ExitCode); e == nil {
				child.Metrics = &models.DistributedWorkerMetrics{TotalRequests: metrics.TotalRequests, SuccessfulRequests: metrics.SuccessfulRequests, FailedRequests: metrics.FailedRequests, AverageLatency: metrics.AverageLatency, MinLatency: metrics.MinLatency, MaxLatency: metrics.MaxLatency, MedianLatency: metrics.MedianLatency, P90Latency: metrics.P90Latency, P95Latency: metrics.P95Latency, P99Latency: metrics.P99Latency, RequestsPerSecond: metrics.RequestsPerSecond, ErrorRate: metrics.ErrorRate, TotalIterations: metrics.TotalIterations, ActualVirtualUsers: metrics.ActualVirtualUsers}
			}
			if r.distributedStore != nil {
				_ = r.distributedStore.SaveDistributedWorkerResult(ctx, child)
			}
			if child.Status != models.JobStatusCompleted {
				failed = true
			}
			children[childIndex] = child
		} else if child.Status != models.JobStatusCompleted {
			failed = true
			timedOut = timedOut || child.Status == models.JobStatusTimedOut
		}
	}
	if pending && !failed {
		return false, RunResult{}
	}
	if failed {
		r.CancelDistributedWorkers(ctx, parent, children)
		return true, RunResult{Stdout: "Distributed test recovery found a failed worker; remaining workers were cancelled.", ExitCode: -1, TimedOut: timedOut, StartedAt: start, EndedAt: end, Err: errors.New("distributed test failed because a worker did not complete")}
	}
	for _, child := range children {
		m, e := ParseMetrics(nil, child.Stdout, valueOrZero(child.ExitCode))
		if e != nil {
			return true, RunResult{ExitCode: -1, StartedAt: start, EndedAt: end, Err: fmt.Errorf("recover distributed worker metrics: %w", e)}
		}
		if m.ActualVirtualUsers <= 0 {
			m.ActualVirtualUsers = child.VirtualUsers
		}
		parsed = append(parsed, m)
	}
	metrics, e := AggregateMetrics(parsed, time.Duration(parent.Configuration.DurationSeconds)*time.Second)
	if e != nil {
		return true, RunResult{ExitCode: -1, StartedAt: start, EndedAt: end, Err: e}
	}
	return true, RunResult{Stdout: fmt.Sprintf("Recovered distributed test: %d workers, %d VUs, %d requests.\n", len(children), metrics.ActualVirtualUsers, metrics.TotalRequests), ExitCode: 0, StartedAt: start, EndedAt: end, AggregatedMetrics: &metrics}
}

func valueOrZero(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func (r *K8sRunner) CancelDistributedWorkers(ctx context.Context, parent models.TestJob, workers []models.DistributedWorkerJob) {
	for _, child := range workers {
		jobName, secretName, _ := k8sResourceNames(child.ID)
		ns := child.Namespace
		if ns == "" {
			ns = r.cfg.Namespace
		}
		if child.K8sJobName != "" {
			jobName = child.K8sJobName
		}
		r.cleanupResources(ns, jobName, secretName)
		if !child.Status.IsTerminal() {
			child.Status = models.JobStatusCancelled
			child.CompletedAt = timePtr(time.Now().UTC())
			child.Stderr = "cancelled because the parent distributed test stopped"
			if r.distributedStore != nil {
				_ = r.distributedStore.SaveDistributedWorkerResult(ctx, child)
			}
		}
	}
}

func timePtr(value time.Time) *time.Time { return &value }

// ReconcileJob inspects an active RUNNING test job that already has a k8s_job_name persisted
// and brings PostgreSQL state in sync with Kubernetes (e.g. after a backend crash/restart).
func (r *K8sRunner) ReconcileJob(ctx context.Context, job models.TestJob, spec ExecutionSpec) (done bool, res RunResult) {
	if r.client == nil || job.K8sJobName == "" {
		return false, RunResult{}
	}
	ns := job.K8sNamespace
	if ns == "" {
		ns = r.cfg.Namespace
	}
	_, secretName, _ := k8sResourceNames(job.ID)

	apiCtx, cancel := context.WithTimeout(ctx, r.cfg.APITimeout)
	k8sJob, err := r.client.BatchV1().Jobs(ns).Get(apiCtx, job.K8sJobName, metav1.GetOptions{})
	cancel()
	if err != nil {
		if apierrors.IsNotFound(err) {
			r.cleanupResources(ns, job.K8sJobName, secretName)
			return true, RunResult{
				ExitCode:  -1,
				StartedAt: jobStartFallback(job),
				EndedAt:   time.Now().UTC(),
				Err:       fmt.Errorf("kubernetes worker job %q no longer exists", job.K8sJobName),
			}
		}
		return false, RunResult{}
	}

	pods, _ := r.listJobPods(ctx, ns, job.K8sJobName)
	pod := selectLatestPod(pods)
	if pod != nil && pod.Name != "" && pod.Name != job.K8sPodName {
		r.recordExecutionMetadata(spec, ns, job.K8sJobName, pod.Name)
	}

	finished, outcome := r.evaluateState(ctx, ns, k8sJob, pod, spec, jobStartFallback(job))
	if !finished {
		return false, RunResult{}
	}
	r.cleanupResources(ns, job.K8sJobName, secretName)
	return true, outcome
}

func (r *K8sRunner) waitAndCollect(runCtx, parentCtx context.Context, ns, jobName string, spec ExecutionSpec, started time.Time) RunResult {
	ticker := time.NewTicker(r.cfg.PollInterval)
	defer ticker.Stop()

	var trackedPod string
	consecutiveAPIErrors := 0
	const maxConsecutiveAPIErrors = 5

	for {
		finished, result, apiErr := r.pollOnce(runCtx, ns, jobName, &trackedPod, spec, started)
		if apiErr != nil {
			if errors.Is(parentCtx.Err(), context.Canceled) {
				return RunResult{ExitCode: -1, Cancelled: true, StartedAt: started, EndedAt: time.Now().UTC(), Err: context.Canceled}
			}
			if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
				return RunResult{ExitCode: -1, TimedOut: true, StartedAt: started, EndedAt: time.Now().UTC(), Err: context.DeadlineExceeded}
			}
			consecutiveAPIErrors++
			if consecutiveAPIErrors >= maxConsecutiveAPIErrors {
				return RunResult{
					ExitCode:  -1,
					StartedAt: started,
					EndedAt:   time.Now().UTC(),
					Err:       fmt.Errorf("kubernetes API unavailable while monitoring job %q: %w", jobName, apiErr),
				}
			}
		} else {
			consecutiveAPIErrors = 0
			if finished {
				return result
			}
		}

		select {
		case <-parentCtx.Done():
			return RunResult{ExitCode: -1, Cancelled: true, StartedAt: started, EndedAt: time.Now().UTC(), Err: context.Canceled}
		case <-runCtx.Done():
			return RunResult{ExitCode: -1, TimedOut: true, StartedAt: started, EndedAt: time.Now().UTC(), Err: context.DeadlineExceeded}
		case <-ticker.C:
		}
	}
}

func (r *K8sRunner) pollOnce(
	ctx context.Context,
	ns, jobName string,
	trackedPod *string,
	spec ExecutionSpec,
	started time.Time,
) (bool, RunResult, error) {
	apiCtx, cancel := context.WithTimeout(ctx, r.cfg.APITimeout)
	k8sJob, err := r.client.BatchV1().Jobs(ns).Get(apiCtx, jobName, metav1.GetOptions{})
	cancel()
	if err != nil {
		if apierrors.IsNotFound(err) {
			return true, RunResult{
				ExitCode:  -1,
				StartedAt: started,
				EndedAt:   time.Now().UTC(),
				Err:       fmt.Errorf("kubernetes job %q disappeared unexpectedly", jobName),
			}, nil
		}
		return false, RunResult{}, err
	}

	pods, podErr := r.listJobPods(ctx, ns, jobName)
	if podErr != nil {
		return false, RunResult{}, podErr
	}
	pod := selectLatestPod(pods)
	if pod != nil && pod.Name != "" && pod.Name != *trackedPod {
		*trackedPod = pod.Name
		r.recordExecutionMetadata(spec, ns, jobName, pod.Name)
	}

	finished, outcome := r.evaluateState(ctx, ns, k8sJob, pod, spec, started)
	return finished, outcome, nil
}

func (r *K8sRunner) evaluateState(
	ctx context.Context,
	ns string,
	k8sJob *batchv1.Job,
	pod *corev1.Pod,
	spec ExecutionSpec,
	started time.Time,
) (bool, RunResult) {
	if isJobDeadlineExceeded(k8sJob, pod) {
		logs := r.fetchPodLogs(ns, pod, spec)
		return true, RunResult{
			Stdout:    logs,
			ExitCode:  -1,
			TimedOut:  true,
			StartedAt: started,
			EndedAt:   time.Now().UTC(),
			Err:       context.DeadlineExceeded,
		}
	}

	if pod != nil {
		if failReason := fatalPodWaitingReason(pod); failReason != "" {
			logs := r.fetchPodLogs(ns, pod, spec)
			return true, RunResult{
				Stdout:    logs,
				Stderr:    redactOutput(failReason, spec),
				ExitCode:  -1,
				StartedAt: started,
				EndedAt:   time.Now().UTC(),
				Err:       fmt.Errorf("kubernetes worker pod failed to start: %s", redactOutput(failReason, spec)),
			}
		}

		if term := workerTerminatedState(pod); term != nil {
			logs := r.fetchPodLogs(ns, pod, spec)
			ended := time.Now().UTC()
			code := int(term.ExitCode)
			if code == 0 {
				return true, RunResult{
					Stdout:    logs,
					ExitCode:  0,
					StartedAt: started,
					EndedAt:   ended,
				}
			}
			if code == k6ExitThresholdsFailed {
				return true, RunResult{
					Stdout:           logs,
					ExitCode:         code,
					ThresholdsFailed: true,
					StartedAt:        started,
					EndedAt:          ended,
				}
			}
			diag := strings.TrimSpace(term.Reason + " " + term.Message)
			if diag == "" {
				diag = fmt.Sprintf("container exited with code %d", code)
			}
			return true, RunResult{
				Stdout:    logs,
				Stderr:    redactOutput(diag, spec),
				ExitCode:  code,
				StartedAt: started,
				EndedAt:   ended,
				Err:       fmt.Errorf("kubernetes k6 worker failed: %s", redactOutput(diag, spec)),
			}
		}
	}

	for _, cond := range k8sJob.Status.Conditions {
		if cond.Status != corev1.ConditionTrue {
			continue
		}
		switch cond.Type {
		case batchv1.JobComplete:
			logs := r.fetchPodLogs(ns, pod, spec)
			return true, RunResult{
				Stdout:    logs,
				ExitCode:  0,
				StartedAt: started,
				EndedAt:   time.Now().UTC(),
			}
		case batchv1.JobFailed:
			logs := r.fetchPodLogs(ns, pod, spec)
			msg := strings.TrimSpace(cond.Reason + ": " + cond.Message)
			return true, RunResult{
				Stdout:    logs,
				Stderr:    redactOutput(msg, spec),
				ExitCode:  -1,
				StartedAt: started,
				EndedAt:   time.Now().UTC(),
				Err:       fmt.Errorf("kubernetes job failed: %s", redactOutput(msg, spec)),
			}
		}
	}

	return false, RunResult{}
}

func (r *K8sRunner) buildManifests(ns, jobName, secretName, jobLabel, script string, spec ExecutionSpec) (*corev1.Secret, *batchv1.Job, error) {
	cpuReq, err := resource.ParseQuantity(r.cfg.CPURequest)
	if err != nil {
		return nil, nil, fmt.Errorf("parse K8S_WORKER_CPU_REQUEST %q: %w", r.cfg.CPURequest, err)
	}
	cpuLim, err := resource.ParseQuantity(r.cfg.CPULimit)
	if err != nil {
		return nil, nil, fmt.Errorf("parse K8S_WORKER_CPU_LIMIT %q: %w", r.cfg.CPULimit, err)
	}
	memReq, err := resource.ParseQuantity(r.cfg.MemoryRequest)
	if err != nil {
		return nil, nil, fmt.Errorf("parse K8S_WORKER_MEMORY_REQUEST %q: %w", r.cfg.MemoryRequest, err)
	}
	memLim, err := resource.ParseQuantity(r.cfg.MemoryLimit)
	if err != nil {
		return nil, nil, fmt.Errorf("parse K8S_WORKER_MEMORY_LIMIT %q: %w", r.cfg.MemoryLimit, err)
	}

	labels := map[string]string{
		k8sPartOfLabel:    "pertaas",
		k8sComponentLabel: "k6-worker",
		k8sManagedByLabel: "pertaas-backend",
		k8sJobIDLabel:     jobLabel,
	}

	immutable := true
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      secretName,
			Namespace: ns,
			Labels:    labels,
		},
		Immutable: &immutable,
		Type:      corev1.SecretTypeOpaque,
		StringData: map[string]string{
			"test.js": script,
		},
	}

	startDelay := time.Until(spec.StartAt)
	if spec.StartAt.IsZero() || startDelay < 0 {
		startDelay = 0
	}
	activeDeadline := int64(spec.DurationSeconds+spec.TimeoutSeconds) + int64(startDelay.Seconds()) + int64(r.k6Cfg.ExecutionGracePeriod.Seconds())
	if activeDeadline < 10 {
		activeDeadline = 10
	}
	backoffLimit := int32(0)
	completions := int32(1)
	parallelism := int32(1)
	ttl := r.cfg.JobTTLSeconds

	automountToken := false
	runAsNonRoot := true
	uid := int64(12345)
	gid := int64(12345)
	allowPrivEsc := false
	readOnlyRoot := true
	secretMode := int32(0o440)
	outLimit := resource.MustParse("16Mi")
	tmpLimit := resource.MustParse("64Mi")
	ephemeralLimit := resource.MustParse("128Mi")

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName,
			Namespace: ns,
			Labels:    labels,
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            &backoffLimit,
			Completions:             &completions,
			Parallelism:             &parallelism,
			ActiveDeadlineSeconds:   &activeDeadline,
			TTLSecondsAfterFinished: &ttl,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
				},
				Spec: corev1.PodSpec{
					ServiceAccountName:           r.cfg.ServiceAccountName,
					AutomountServiceAccountToken: &automountToken,
					RestartPolicy:                corev1.RestartPolicyNever,
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: &runAsNonRoot,
						RunAsUser:    &uid,
						RunAsGroup:   &gid,
						FSGroup:      &gid,
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					Containers: []corev1.Container{
						{
							Name:            k8sWorkerContainer,
							Image:           r.cfg.WorkerImage,
							ImagePullPolicy: corev1.PullPolicy(r.cfg.ImagePullPolicy),
							Args: []string{
								"run",
								"--quiet",
								"--vus", strconv.Itoa(spec.VirtualUsers),
								"--duration", fmt.Sprintf("%ds", spec.DurationSeconds),
								"--summary-trend-stats", "avg,min,med,max,p(90),p(95),p(99)",
								"--summary-time-unit", "ms",
								"--summary-export", "/out/summary.json",
								"--no-color",
								"/work/test.js",
							},
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    cpuReq,
									corev1.ResourceMemory: memReq,
								},
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:              cpuLim,
									corev1.ResourceMemory:           memLim,
									corev1.ResourceEphemeralStorage: ephemeralLimit,
								},
							},
							SecurityContext: &corev1.SecurityContext{
								AllowPrivilegeEscalation: &allowPrivEsc,
								ReadOnlyRootFilesystem:   &readOnlyRoot,
								RunAsNonRoot:             &runAsNonRoot,
								RunAsUser:                &uid,
								RunAsGroup:               &gid,
								Capabilities: &corev1.Capabilities{
									Drop: []corev1.Capability{"ALL"},
								},
							},
							VolumeMounts: []corev1.VolumeMount{
								{Name: "work-secret", MountPath: "/work", ReadOnly: true},
								{Name: "out-dir", MountPath: "/out", ReadOnly: false},
								{Name: "tmp-dir", MountPath: "/tmp", ReadOnly: false},
							},
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "work-secret",
							VolumeSource: corev1.VolumeSource{
								Secret: &corev1.SecretVolumeSource{
									SecretName:  secretName,
									DefaultMode: &secretMode,
								},
							},
						},
						{
							Name: "out-dir",
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &outLimit},
							},
						},
						{
							Name: "tmp-dir",
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: &tmpLimit},
							},
						},
					},
				},
			},
		},
	}
	return secret, job, nil
}

func (r *K8sRunner) listJobPods(ctx context.Context, ns, jobName string) ([]corev1.Pod, error) {
	apiCtx, cancel := context.WithTimeout(ctx, r.cfg.APITimeout)
	defer cancel()
	list, err := r.client.CoreV1().Pods(ns).List(apiCtx, metav1.ListOptions{
		LabelSelector: "job-name=" + jobName,
	})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (r *K8sRunner) fetchPodLogs(ns string, pod *corev1.Pod, spec ExecutionSpec) string {
	if pod == nil || pod.Name == "" {
		return ""
	}
	logCtx, cancel := context.WithTimeout(context.Background(), r.cfg.APITimeout)
	defer cancel()
	limitBytes := int64(maxCapturedOutputBytes)
	req := r.client.CoreV1().Pods(ns).GetLogs(pod.Name, &corev1.PodLogOptions{
		Container:  k8sWorkerContainer,
		LimitBytes: &limitBytes,
	})
	stream, err := req.Stream(logCtx)
	if err != nil {
		return ""
	}
	defer stream.Close()
	raw, err := io.ReadAll(io.LimitReader(stream, int64(maxCapturedOutputBytes)))
	if err != nil && len(raw) == 0 {
		return ""
	}
	return redactOutput(string(raw), spec)
}

func (r *K8sRunner) attachSecretOwnerRef(ns, secretName string, job *batchv1.Job) {
	if job == nil || job.UID == "" {
		return
	}
	apiCtx, cancel := context.WithTimeout(context.Background(), r.cfg.APITimeout)
	defer cancel()
	sec, err := r.client.CoreV1().Secrets(ns).Get(apiCtx, secretName, metav1.GetOptions{})
	if err != nil {
		return
	}
	controller := true
	blockOwnerDel := false
	sec.OwnerReferences = append(sec.OwnerReferences, metav1.OwnerReference{
		APIVersion:         "batch/v1",
		Kind:               "Job",
		Name:               job.Name,
		UID:                job.UID,
		Controller:         &controller,
		BlockOwnerDeletion: &blockOwnerDel,
	})
	_, _ = r.client.CoreV1().Secrets(ns).Update(apiCtx, sec, metav1.UpdateOptions{})
}

func (r *K8sRunner) recordK8sMetadata(jobID, ns, jobName, podName string) {
	if r.tracker == nil || jobID == "" {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = r.tracker.UpdateK8sMetadata(saveCtx, jobID, ns, jobName, podName)
}

func (r *K8sRunner) recordExecutionMetadata(spec ExecutionSpec, ns, jobName, podName string) {
	if spec.DistributedWorkerID != "" && r.distributedStore != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = r.distributedStore.UpdateDistributedWorkerK8sMetadata(ctx, spec.DistributedWorkerID, ns, jobName, podName)
		return
	}
	r.recordK8sMetadata(spec.JobID, ns, jobName, podName)
}

func (r *K8sRunner) cleanupResources(ns, jobName, secretName string) {
	cleanCtx, cancel := context.WithTimeout(context.Background(), r.cfg.APITimeout)
	defer cancel()
	bg := metav1.DeletePropagationBackground
	_ = r.client.BatchV1().Jobs(ns).Delete(cleanCtx, jobName, metav1.DeleteOptions{PropagationPolicy: &bg})
	_ = r.client.CoreV1().Pods(ns).DeleteCollection(cleanCtx, metav1.DeleteOptions{}, metav1.ListOptions{LabelSelector: "job-name=" + jobName})
	_ = r.client.CoreV1().Secrets(ns).Delete(cleanCtx, secretName, metav1.DeleteOptions{})
}

func k8sResourceNames(jobID string) (jobName, secretName, labelVal string) {
	var b strings.Builder
	for _, ch := range strings.ToLower(strings.TrimSpace(jobID)) {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
			b.WriteRune(ch)
		}
		if b.Len() >= 44 {
			break
		}
	}
	clean := strings.Trim(b.String(), "-")
	if clean == "" {
		clean = strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return "pertaas-k6-" + clean, "pertaas-k6-sec-" + clean, clean
}

func selectLatestPod(pods []corev1.Pod) *corev1.Pod {
	if len(pods) == 0 {
		return nil
	}
	latest := &pods[0]
	for i := 1; i < len(pods); i++ {
		if pods[i].CreationTimestamp.After(latest.CreationTimestamp.Time) {
			latest = &pods[i]
		}
	}
	return latest
}

func workerTerminatedState(pod *corev1.Pod) *corev1.ContainerStateTerminated {
	if pod == nil {
		return nil
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == k8sWorkerContainer && cs.State.Terminated != nil {
			return cs.State.Terminated
		}
	}
	return nil
}

func fatalPodWaitingReason(pod *corev1.Pod) string {
	if pod == nil {
		return ""
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name != k8sWorkerContainer || cs.State.Waiting == nil {
			continue
		}
		reason := cs.State.Waiting.Reason
		switch reason {
		case "ImagePullBackOff", "ErrImagePull", "InvalidImageName", "CreateContainerConfigError", "CreateContainerError":
			return strings.TrimSpace(reason + ": " + cs.State.Waiting.Message)
		}
	}
	if pod.Status.Phase == corev1.PodFailed && workerTerminatedState(pod) == nil && pod.Status.Reason != "DeadlineExceeded" {
		if pod.Status.Message != "" {
			return strings.TrimSpace(pod.Status.Reason + ": " + pod.Status.Message)
		}
		if pod.Status.Reason != "" {
			return pod.Status.Reason
		}
		return "pod failed before container completion"
	}
	return ""
}

func isJobDeadlineExceeded(job *batchv1.Job, pod *corev1.Pod) bool {
	if job != nil {
		for _, cond := range job.Status.Conditions {
			if cond.Type == batchv1.JobFailed && cond.Status == corev1.ConditionTrue && cond.Reason == "DeadlineExceeded" {
				return true
			}
		}
	}
	return pod != nil && pod.Status.Reason == "DeadlineExceeded"
}

func jobStartFallback(job models.TestJob) time.Time {
	if job.StartedAt != nil {
		return job.StartedAt.UTC()
	}
	return job.CreatedAt.UTC()
}

// IsHTTPUnauthorizedOrForbidden checks whether a Kubernetes API error indicates missing RBAC permissions.
func IsHTTPUnauthorizedOrForbidden(err error) bool {
	return apierrors.IsUnauthorized(err) || apierrors.IsForbidden(err) || statusCodeFromErr(err) == http.StatusForbidden
}

func statusCodeFromErr(err error) int {
	var statusErr *apierrors.StatusError
	if errors.As(err, &statusErr) && statusErr.ErrStatus.Code > 0 {
		return int(statusErr.ErrStatus.Code)
	}
	return 0
}
