package k6runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"k8s.io/client-go/kubernetes/fake"
)

type recordedK8sMeta struct {
	Namespace string
	JobName   string
	PodName   string
}

type memK8sTracker struct {
	mu      sync.Mutex
	records map[string]recordedK8sMeta
}

func newMemK8sTracker() *memK8sTracker {
	return &memK8sTracker{records: make(map[string]recordedK8sMeta)}
}

func (m *memK8sTracker) UpdateK8sMetadata(_ context.Context, jobID, ns, jobName, podName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.records[jobID]
	if ns != "" {
		cur.Namespace = ns
	}
	if jobName != "" {
		cur.JobName = jobName
	}
	if podName != "" {
		cur.PodName = podName
	}
	m.records[jobID] = cur
	return nil
}

func (m *memK8sTracker) ListActiveK8sJobs(_ context.Context) ([]models.TestJob, error) {
	return nil, nil
}

func (m *memK8sTracker) Get(jobID string) recordedK8sMeta {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.records[jobID]
}

// k8sAPISimulator emulates the Kubernetes apiserver endpoints used by K8sRunner over real HTTP.
type k8sAPISimulator struct {
	mu               sync.Mutex
	namespaces       map[string]*corev1.Namespace
	secrets          map[string]*corev1.Secret
	jobs             map[string]*batchv1.Job
	pods             map[string]*corev1.Pod
	logs             map[string]string
	forbidNamespaces bool
	failJobGet       bool
	behavior         func(job *batchv1.Job, pod *corev1.Pod, pollCount int) string
	polls            map[string]int
	srv              *httptest.Server
}

func newK8sAPISimulator(t *testing.T) (*k8sAPISimulator, kubernetes.Interface) {
	t.Helper()
	sim := &k8sAPISimulator{
		namespaces: make(map[string]*corev1.Namespace),
		secrets:    make(map[string]*corev1.Secret),
		jobs:       make(map[string]*batchv1.Job),
		pods:       make(map[string]*corev1.Pod),
		logs:       make(map[string]string),
		polls:      make(map[string]int),
	}
	sim.srv = httptest.NewServer(http.HandlerFunc(sim.handle))
	t.Cleanup(sim.srv.Close)

	client, err := kubernetes.NewForConfig(&rest.Config{
		Host: sim.srv.URL,
		ContentConfig: rest.ContentConfig{
			ContentType: "application/json",
		},
	})
	if err != nil {
		t.Fatalf("NewForConfig() error: %v", err)
	}
	return sim, client
}

func writeK8sStatus(w http.ResponseWriter, code int, reason metav1.StatusReason, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(metav1.Status{
		TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
		Status:   metav1.StatusFailure,
		Code:     int32(code),
		Reason:   reason,
		Message:  msg,
	})
}

func writeK8sJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *k8sAPISimulator) handle(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path

	s.mu.Lock()
	defer s.mu.Unlock()

	switch {
	case p == "/api/v1/namespaces":
		if s.forbidNamespaces {
			writeK8sStatus(w, http.StatusForbidden, metav1.StatusReasonForbidden, "namespaces is forbidden")
			return
		}
		if r.Method == http.MethodPost {
			var ns corev1.Namespace
			_ = json.NewDecoder(r.Body).Decode(&ns)
			ns.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Namespace"}
			s.namespaces[ns.Name] = &ns
			writeK8sJSON(w, http.StatusCreated, ns)
			return
		}
	case strings.HasPrefix(p, "/api/v1/namespaces/") && strings.Count(p, "/") == 4:
		nsName := strings.TrimPrefix(p, "/api/v1/namespaces/")
		if s.forbidNamespaces {
			writeK8sStatus(w, http.StatusForbidden, metav1.StatusReasonForbidden, "namespaces get is forbidden")
			return
		}
		if r.Method == http.MethodGet {
			ns, ok := s.namespaces[nsName]
			if !ok {
				writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "not found")
				return
			}
			writeK8sJSON(w, http.StatusOK, ns)
			return
		}
	case strings.Contains(p, "/secrets"):
		parts := strings.Split(strings.Trim(p, "/"), "/")
		// api/v1/namespaces/{ns}/secrets or api/v1/namespaces/{ns}/secrets/{name}
		ns := parts[3]
		if len(parts) == 5 && r.Method == http.MethodPost {
			var sec corev1.Secret
			_ = json.NewDecoder(r.Body).Decode(&sec)
			sec.Namespace = ns
			key := ns + "/" + sec.Name
			if _, exists := s.secrets[key]; exists {
				writeK8sStatus(w, http.StatusConflict, metav1.StatusReasonAlreadyExists, "secret already exists")
				return
			}
			s.secrets[key] = &sec
			writeK8sJSON(w, http.StatusCreated, sec)
			return
		}
		if len(parts) == 6 {
			key := ns + "/" + parts[5]
			switch r.Method {
			case http.MethodGet:
				sec, ok := s.secrets[key]
				if !ok {
					writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "secret not found")
					return
				}
				writeK8sJSON(w, http.StatusOK, sec)
				return
			case http.MethodPut:
				var sec corev1.Secret
				_ = json.NewDecoder(r.Body).Decode(&sec)
				s.secrets[key] = &sec
				writeK8sJSON(w, http.StatusOK, sec)
				return
			case http.MethodDelete:
				delete(s.secrets, key)
				writeK8sJSON(w, http.StatusOK, metav1.Status{Status: metav1.StatusSuccess})
				return
			}
		}
	case strings.Contains(p, "/jobs"):
		parts := strings.Split(strings.Trim(p, "/"), "/")
		// apis/batch/v1/namespaces/{ns}/jobs or .../jobs/{name}
		ns := parts[4]
		if len(parts) == 6 && r.Method == http.MethodPost {
			var job batchv1.Job
			_ = json.NewDecoder(r.Body).Decode(&job)
			job.Namespace = ns
			if job.UID == "" {
				job.UID = types.UID("uid-" + job.Name)
			}
			key := ns + "/" + job.Name
			if _, exists := s.jobs[key]; exists {
				writeK8sStatus(w, http.StatusConflict, metav1.StatusReasonAlreadyExists, "job already exists")
				return
			}
			s.jobs[key] = &job
			// Spawn a tracked Pod belonging to this Job.
			podName := job.Name + "-pod-abcde"
			pod := &corev1.Pod{
				TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"},
				ObjectMeta: metav1.ObjectMeta{
					Name:              podName,
					Namespace:         ns,
					CreationTimestamp: metav1.Now(),
					Labels: map[string]string{
						"job-name":    job.Name,
						k8sJobIDLabel: job.Labels[k8sJobIDLabel],
					},
				},
				Spec: job.Spec.Template.Spec,
				Status: corev1.PodStatus{
					Phase: corev1.PodRunning,
				},
			}
			s.pods[ns+"/"+podName] = pod
			writeK8sJSON(w, http.StatusCreated, job)
			return
		}
		if len(parts) == 7 {
			key := ns + "/" + parts[6]
			switch r.Method {
			case http.MethodGet:
				if s.failJobGet {
					writeK8sStatus(w, http.StatusInternalServerError, metav1.StatusReasonInternalError, "simulated apiserver outage")
					return
				}
				job, ok := s.jobs[key]
				if !ok {
					writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "job not found")
					return
				}
				s.polls[key]++
				pod := s.pods[ns+"/"+job.Name+"-pod-abcde"]
				if s.behavior != nil && pod != nil {
					if logStr := s.behavior(job, pod, s.polls[key]); logStr != "" {
						s.logs[ns+"/"+pod.Name] = logStr
					}
				}
				writeK8sJSON(w, http.StatusOK, job)
				return
			case http.MethodDelete:
				delete(s.jobs, key)
				writeK8sJSON(w, http.StatusOK, metav1.Status{Status: metav1.StatusSuccess})
				return
			}
		}
	case strings.Contains(p, "/pods"):
		parts := strings.Split(strings.Trim(p, "/"), "/")
		// api/v1/namespaces/{ns}/pods | .../pods/{name} | .../pods/{name}/log
		ns := parts[3]
		if len(parts) == 5 && r.Method == http.MethodGet {
			sel := r.URL.Query().Get("labelSelector")
			var items []corev1.Pod
			for _, pod := range s.pods {
				if pod.Namespace != ns {
					continue
				}
				if strings.HasPrefix(sel, "job-name=") && pod.Labels["job-name"] != strings.TrimPrefix(sel, "job-name=") {
					continue
				}
				items = append(items, *pod)
			}
			writeK8sJSON(w, http.StatusOK, corev1.PodList{
				TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"},
				Items:    items,
			})
			return
		}
		if len(parts) == 5 && r.Method == http.MethodDelete {
			sel := r.URL.Query().Get("labelSelector")
			for key, pod := range s.pods {
				if pod.Namespace != ns {
					continue
				}
				if strings.HasPrefix(sel, "job-name=") && pod.Labels["job-name"] == strings.TrimPrefix(sel, "job-name=") {
					delete(s.pods, key)
				}
			}
			writeK8sJSON(w, http.StatusOK, metav1.Status{Status: metav1.StatusSuccess})
			return
		}
		if len(parts) == 7 && parts[6] == "log" && r.Method == http.MethodGet {
			key := ns + "/" + parts[5]
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(s.logs[key]))
			return
		}
	}
	writeK8sStatus(w, http.StatusNotFound, metav1.StatusReasonNotFound, "unhandled route "+p)
}

func sampleK6Stdout(totalReqs int64, rps float64, vus int, leakedSecret string) string {
	return fmt.Sprintf(`
     checks_succeeded...: 100.00%% 1 out of 1
     http_req_duration..: avg=12.40ms min=5.10ms med=11.00ms max=29.20ms p(90)=21.00ms p(95)=24.50ms p(99)=28.10ms
     http_req_failed....: 0.00%% 0 out of %d
     http_reqs..........: %d %.2f/s
     iterations.........: %d %.2f/s
     vus_max............: %d min=%d max=%d
     debug_secret.......: %s
`, totalReqs, totalReqs, rps, totalReqs, rps, vus, vus, vus, leakedSecret)
}

func TestLoadK8sConfigDefaultsAndValidation(t *testing.T) {
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("DB_NAME", "pertaas")
	t.Setenv("DB_USER", "user")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("TEST_AUTH_ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("K6_EXECUTION_MODE", "kubernetes")
	t.Setenv("K8S_NAMESPACE", "pertaas-workers")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load() error: %v", err)
	}
	if cfg.K6.ExecutionMode != "kubernetes" {
		t.Fatalf("ExecutionMode = %q, want kubernetes", cfg.K6.ExecutionMode)
	}
	if cfg.K8s.Namespace != "pertaas-workers" || cfg.K8s.ServiceAccountName != "pertaas-k6-worker" {
		t.Fatalf("unexpected K8s defaults: %+v", cfg.K8s)
	}
	if cfg.K8s.CPURequest != "250m" || cfg.K8s.CPULimit != "1000m" || cfg.K8s.MemoryRequest != "128Mi" || cfg.K8s.MemoryLimit != "512Mi" {
		t.Fatalf("unexpected K8s resource defaults: %+v", cfg.K8s)
	}

	// Verify explicit kubeconfig loading works out-of-cluster.
	kubePath := filepath.Join(t.TempDir(), "kubeconfig")
	kubeYAML := `apiVersion: v1
kind: Config
clusters:
- cluster:
    server: https://127.0.0.1:6443
  name: test-cluster
contexts:
- context:
    cluster: test-cluster
    user: test-user
  name: test-ctx
current-context: test-ctx
users:
- name: test-user
  user:
    token: test-token
`
	if err := os.WriteFile(kubePath, []byte(kubeYAML), 0o600); err != nil {
		t.Fatalf("write temp kubeconfig: %v", err)
	}
	restCfg, err := LoadK8sRESTConfig(config.K8sConfig{
		InCluster:      "false",
		KubeconfigPath: kubePath,
		Context:        "test-ctx",
	})
	if err != nil {
		t.Fatalf("LoadK8sRESTConfig() error: %v", err)
	}
	if restCfg.Host != "https://127.0.0.1:6443" {
		t.Fatalf("unexpected kubeconfig host %q", restCfg.Host)
	}

	t.Setenv("K8S_NAMESPACE", "INVALID_NS!")
	if _, err := config.Load(); err == nil {
		t.Fatal("expected error for invalid K8S_NAMESPACE")
	}
}

func TestK8sRunnerBuildManifestsSecurityAndSecrets(t *testing.T) {
	r := NewK8sRunner(config.K8sConfig{}, config.K6Config{}, nil, nil)
	spec := ExecutionSpec{
		JobID:           "45e302ad-7ba8-4d8e-95c1-007f60b383bb",
		URL:             "https://api.example.com/v1/orders",
		Method:          "POST",
		VirtualUsers:    5,
		DurationSeconds: 15,
		TimeoutSeconds:  5,
		Headers: map[string]string{
			"Authorization": "Bearer secret-k8s-bearer-token",
			"X-API-Key":     "secret-k8s-api-key",
		},
		Body:        `{"secret":"payload-value"}`,
		ResolvedIPs: []string{"93.184.216.34"},
	}
	script, err := GenerateScript(spec)
	if err != nil {
		t.Fatalf("GenerateScript() error: %v", err)
	}
	jobName, secretName, jobLabel := k8sResourceNames(spec.JobID)
	sec, job, err := r.buildManifests("pertaas-workers", jobName, secretName, jobLabel, script, spec)
	if err != nil {
		t.Fatalf("buildManifests() error: %v", err)
	}

	if sec.Immutable == nil || !*sec.Immutable || sec.StringData["test.js"] == "" {
		t.Fatalf("expected immutable Secret with test.js payload")
	}
	if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit != 0 {
		t.Fatalf("expected BackoffLimit=0 to prevent duplicate execution")
	}
	if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds < 20 {
		t.Fatalf("expected ActiveDeadlineSeconds >= Duration+Timeout, got %v", job.Spec.ActiveDeadlineSeconds)
	}
	podSpec := job.Spec.Template.Spec
	if podSpec.AutomountServiceAccountToken == nil || *podSpec.AutomountServiceAccountToken {
		t.Fatal("AutomountServiceAccountToken must be false on worker Pods")
	}
	if podSpec.SecurityContext == nil || podSpec.SecurityContext.RunAsNonRoot == nil || !*podSpec.SecurityContext.RunAsNonRoot || *podSpec.SecurityContext.RunAsUser != 12345 {
		t.Fatalf("expected non-root PodSecurityContext UID 12345, got %+v", podSpec.SecurityContext)
	}
	c := podSpec.Containers[0]
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Fatal("AllowPrivilegeEscalation must be false")
	}
	if c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem {
		t.Fatal("ReadOnlyRootFilesystem must be true")
	}
	if len(c.SecurityContext.Capabilities.Drop) != 1 || c.SecurityContext.Capabilities.Drop[0] != "ALL" {
		t.Fatalf("expected Capabilities.Drop=[ALL], got %+v", c.SecurityContext.Capabilities)
	}
	if c.Resources.Requests.Cpu().String() != "250m" || c.Resources.Limits.Memory().String() != "512Mi" {
		t.Fatalf("unexpected container resources: %+v", c.Resources)
	}

	jobJSON, _ := json.Marshal(job)
	for _, secret := range []string{"secret-k8s-bearer-token", "secret-k8s-api-key", "payload-value"} {
		if strings.Contains(string(jobJSON), secret) {
			t.Fatalf("Kubernetes Job spec leaked secret %q outside Secret resource", secret)
		}
	}
}

type distributedStoreStub struct{}

func (distributedStoreStub) ListDistributedWorkers(context.Context, string) ([]models.DistributedWorkerJob, error) {
	return nil, nil
}
func (distributedStoreStub) SaveDistributedWorkerResult(context.Context, models.DistributedWorkerJob) error {
	return nil
}
func (distributedStoreStub) UpdateDistributedWorkerK8sMetadata(context.Context, string, string, string, string) error {
	return nil
}
func (distributedStoreStub) ListActiveDistributedParents(context.Context) ([]models.TestJob, error) {
	return nil, nil
}
func (distributedStoreStub) SetDistributedStartAt(context.Context, string, time.Time) error {
	return nil
}

func TestRunDistributedRejectsAllocationMismatchWithoutCreatingJobs(t *testing.T) {
	runner := NewK8sRunner(config.K8sConfig{}, config.K6Config{}, fake.NewSimpleClientset(), newMemK8sTracker())
	runner.SetDistributedWorkerStore(distributedStoreStub{})
	parent := ExecutionSpec{JobID: "parent", VirtualUsers: 1000, DurationSeconds: 10, TimeoutSeconds: 5}
	children := []models.DistributedWorkerJob{{ID: "child-1", VirtualUsers: 500}, {ID: "child-2", VirtualUsers: 499}}
	result := runner.RunDistributed(context.Background(), parent, children)
	if result.Err == nil || !strings.Contains(result.Err.Error(), "do not equal") {
		t.Fatalf("expected allocation mismatch error, got %+v", result)
	}
	if actions := runner.client.(*fake.Clientset).Actions(); len(actions) != 0 {
		t.Fatalf("invalid allocation made Kubernetes API calls: %+v", actions)
	}
}

func TestK8sRunnerMultipleConcurrentJobsFailureCancellationAndCleanup(t *testing.T) {
	t.Run("multiple concurrent jobs get isolated Pods, collect metrics, redact secrets, and clean up", func(t *testing.T) {
		sim, client := newK8sAPISimulator(t)
		tracker := newMemK8sTracker()
		sim.behavior = func(job *batchv1.Job, pod *corev1.Pod, pollCount int) string {
			if pollCount < 2 {
				return ""
			}
			pod.Status.Phase = corev1.PodSucceeded
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
				Name:  k8sWorkerContainer,
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}},
			}}
			job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
			return sampleK6Stdout(120, 40.0, 2, "Bearer tok-"+job.Labels[k8sJobIDLabel])
		}

		runner := NewK8sRunner(config.K8sConfig{
			Namespace:    "pertaas-workers",
			PollInterval: 10 * time.Millisecond,
			APITimeout:   2 * time.Second,
		}, config.K6Config{ExecutionGracePeriod: 5 * time.Second}, client, tracker)

		const count = 3
		results := make([]RunResult, count)
		var wg sync.WaitGroup
		for i := 0; i < count; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				jobID := fmt.Sprintf("11111111-1111-1111-1111-00000000000%d", idx+1)
				results[idx] = runner.Run(context.Background(), ExecutionSpec{
					JobID:           jobID,
					URL:             "https://example.org/test",
					Method:          "GET",
					VirtualUsers:    2,
					DurationSeconds: 2,
					TimeoutSeconds:  3,
					Headers:         map[string]string{"Authorization": "Bearer tok-" + jobID},
				})
			}(i)
		}
		wg.Wait()

		seenJobs := make(map[string]bool)
		seenPods := make(map[string]bool)
		for i := 0; i < count; i++ {
			jobID := fmt.Sprintf("11111111-1111-1111-1111-00000000000%d", i+1)
			res := results[i]
			if res.Err != nil || res.ExitCode != 0 {
				t.Fatalf("job %d failed: %+v", i, res)
			}
			meta := tracker.Get(jobID)
			if meta.Namespace != "pertaas-workers" || meta.JobName == "" || meta.PodName == "" {
				t.Fatalf("missing tracked k8s metadata for job %s: %+v", jobID, meta)
			}
			seenJobs[meta.JobName] = true
			seenPods[meta.PodName] = true
			if strings.Contains(res.Stdout, "tok-"+jobID) {
				t.Fatalf("job %s leaked token in stdout", jobID)
			}
			metrics, err := ParseMetrics(res.SummaryJSON, res.Stdout, res.ExitCode)
			if err != nil || metrics.TotalRequests != 120 {
				t.Fatalf("unexpected parsed metrics for job %s: %+v err=%v", jobID, metrics, err)
			}
		}
		if len(seenJobs) != count || len(seenPods) != count {
			t.Fatalf("expected %d unique Jobs and Pods, got jobs=%d pods=%d", count, len(seenJobs), len(seenPods))
		}
		sim.mu.Lock()
		nsCreated := sim.namespaces["pertaas-workers"] != nil
		remJobs, remPods, remSecrets := len(sim.jobs), len(sim.pods), len(sim.secrets)
		sim.mu.Unlock()
		if !nsCreated || remJobs != 0 || remPods != 0 || remSecrets != 0 {
			t.Fatalf("expected dedicated namespace created and 0 leftover resources, got ns=%v jobs=%d pods=%d secrets=%d", nsCreated, remJobs, remPods, remSecrets)
		}
	})

	t.Run("least-privilege namespace Forbidden is tolerated and Secret/Job/Pod failures clean up", func(t *testing.T) {
		sim, client := newK8sAPISimulator(t)
		sim.forbidNamespaces = true
		sim.behavior = func(job *batchv1.Job, pod *corev1.Pod, pollCount int) string {
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
				Name: k8sWorkerContainer,
				State: corev1.ContainerState{
					Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "Back-off pulling invalid image"},
				},
			}}
			return ""
		}

		runner := NewK8sRunner(config.K8sConfig{
			Namespace:    "pertaas-workers",
			PollInterval: 10 * time.Millisecond,
			APITimeout:   2 * time.Second,
		}, config.K6Config{}, client, nil)

		res := runner.Run(context.Background(), ExecutionSpec{
			JobID:           "22222222-2222-2222-2222-000000000001",
			URL:             "https://example.org/fail",
			Method:          "GET",
			VirtualUsers:    1,
			DurationSeconds: 1,
			TimeoutSeconds:  2,
			Headers:         map[string]string{"Authorization": "Bearer secret-never-shown"},
		})
		if res.Err == nil || !strings.Contains(res.Err.Error(), "ImagePullBackOff") {
			t.Fatalf("expected ImagePullBackOff error, got %+v", res)
		}
		if strings.Contains(res.Err.Error(), "secret-never-shown") {
			t.Fatal("error leaked secret")
		}
		sim.mu.Lock()
		remJobs, remPods, remSecrets := len(sim.jobs), len(sim.pods), len(sim.secrets)
		sim.mu.Unlock()
		if remJobs != 0 || remPods != 0 || remSecrets != 0 {
			t.Fatalf("expected cleanup after ImagePullBackOff failure, got jobs=%d pods=%d secrets=%d", remJobs, remPods, remSecrets)
		}
	})

	t.Run("cancellation deletes Job, Pod, Secret and returns Cancelled=true", func(t *testing.T) {
		sim, client := newK8sAPISimulator(t)
		runner := NewK8sRunner(config.K8sConfig{
			Namespace:    "pertaas-workers",
			PollInterval: 10 * time.Millisecond,
			APITimeout:   2 * time.Second,
		}, config.K6Config{}, client, nil)

		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(40 * time.Millisecond)
			cancel()
		}()

		res := runner.Run(ctx, ExecutionSpec{
			JobID:           "33333333-3333-3333-3333-000000000001",
			URL:             "https://example.org/cancel",
			Method:          "GET",
			VirtualUsers:    1,
			DurationSeconds: 20,
			TimeoutSeconds:  5,
		})
		if !res.Cancelled || !strings.Contains(res.Err.Error(), "canceled") {
			t.Fatalf("expected Cancelled=true, got %+v", res)
		}
		sim.mu.Lock()
		remJobs, remPods, remSecrets := len(sim.jobs), len(sim.pods), len(sim.secrets)
		sim.mu.Unlock()
		if remJobs != 0 || remPods != 0 || remSecrets != 0 {
			t.Fatalf("expected cleanup on cancel, got jobs=%d pods=%d secrets=%d", remJobs, remPods, remSecrets)
		}
	})

	t.Run("Kubernetes API failure cleans up and deadline exceeded maps to TimedOut", func(t *testing.T) {
		sim, client := newK8sAPISimulator(t)
		sim.failJobGet = true
		runner := NewK8sRunner(config.K8sConfig{
			Namespace:    "pertaas-workers",
			PollInterval: 5 * time.Millisecond,
			APITimeout:   time.Second,
		}, config.K6Config{}, client, nil)

		apiFail := runner.Run(context.Background(), ExecutionSpec{
			JobID:           "44444444-4444-4444-4444-000000000001",
			URL:             "https://example.org/apifail",
			Method:          "GET",
			VirtualUsers:    1,
			DurationSeconds: 5,
			TimeoutSeconds:  2,
		})
		if apiFail.Err == nil || !strings.Contains(apiFail.Err.Error(), "kubernetes API unavailable") {
			t.Fatalf("expected API unavailable error, got %+v", apiFail)
		}

		sim.failJobGet = false
		sim.behavior = func(job *batchv1.Job, pod *corev1.Pod, pollCount int) string {
			pod.Status.Phase = corev1.PodFailed
			pod.Status.Reason = "DeadlineExceeded"
			job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "DeadlineExceeded"}}
			return ""
		}
		timedOut := runner.Run(context.Background(), ExecutionSpec{
			JobID:           "55555555-5555-5555-5555-000000000001",
			URL:             "https://example.org/timeout",
			Method:          "GET",
			VirtualUsers:    1,
			DurationSeconds: 1,
			TimeoutSeconds:  1,
		})
		if !timedOut.TimedOut {
			t.Fatalf("expected TimedOut=true, got %+v", timedOut)
		}
	})

	t.Run("ReconcileJob recovers completed and missing orphaned Kubernetes Jobs", func(t *testing.T) {
		sim, client := newK8sAPISimulator(t)
		runner := NewK8sRunner(config.K8sConfig{
			Namespace:  "pertaas-workers",
			APITimeout: 2 * time.Second,
		}, config.K6Config{}, client, nil)

		const doneJobID = "66666666-6666-6666-6666-000000000001"
		jobName, secretName, labelVal := k8sResourceNames(doneJobID)
		sim.secrets["pertaas-workers/"+secretName] = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: "pertaas-workers"}}
		sim.jobs["pertaas-workers/"+jobName] = &batchv1.Job{
			ObjectMeta: metav1.ObjectMeta{Name: jobName, Namespace: "pertaas-workers", Labels: map[string]string{k8sJobIDLabel: labelVal}},
			Status:     batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}},
		}
		podName := jobName + "-pod"
		sim.pods["pertaas-workers/"+podName] = &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: podName, Namespace: "pertaas-workers", Labels: map[string]string{"job-name": jobName}},
			Status: corev1.PodStatus{
				Phase:             corev1.PodSucceeded,
				ContainerStatuses: []corev1.ContainerStatus{{Name: k8sWorkerContainer, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}}}},
			},
		}
		sim.logs["pertaas-workers/"+podName] = sampleK6Stdout(80, 20.0, 2, "none")

		done, res := runner.ReconcileJob(context.Background(), models.TestJob{
			ID:           doneJobID,
			K8sNamespace: "pertaas-workers",
			K8sJobName:   jobName,
		}, ExecutionSpec{JobID: doneJobID})
		if !done || res.Err != nil || res.ExitCode != 0 {
			t.Fatalf("expected completed reconcile result, got done=%v res=%+v", done, res)
		}
		sim.mu.Lock()
		remJobs, remSecrets := len(sim.jobs), len(sim.secrets)
		sim.mu.Unlock()
		if remJobs != 0 || remSecrets != 0 {
			t.Fatalf("expected reconcile cleanup, got jobs=%d secrets=%d", remJobs, remSecrets)
		}

		// Missing K8s job should reconcile cleanly as failed.
		done2, res2 := runner.ReconcileJob(context.Background(), models.TestJob{
			ID:           "77777777-7777-7777-7777-000000000001",
			K8sNamespace: "pertaas-workers",
			K8sJobName:   "pertaas-k6-missing",
		}, ExecutionSpec{})
		if !done2 || res2.Err == nil {
			t.Fatalf("expected missing job reconcile failure, got done=%v res=%+v", done2, res2)
		}
	})
}
