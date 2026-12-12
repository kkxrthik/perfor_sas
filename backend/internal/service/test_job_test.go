package service

import (
	"context"
	"errors"
	"net"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
)

type memoryTestJobRepo struct {
	mu   sync.Mutex
	jobs map[string]models.TestJob
	seq  int64
}

func newMemoryTestJobRepo() *memoryTestJobRepo {
	return &memoryTestJobRepo{jobs: make(map[string]models.TestJob)}
}

func (m *memoryTestJobRepo) Enqueue(_ context.Context, job models.TestJob, maxActivePerUser int) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if maxActivePerUser > 0 {
		active := 0
		for _, existing := range m.jobs {
			if existing.UserID == job.UserID && (existing.Status == models.JobStatusQueued || existing.Status == models.JobStatusRunning) {
				active++
			}
		}
		if active >= maxActivePerUser {
			return models.TestJob{}, repository.ErrConcurrencyLimitExceeded
		}
	}

	m.seq++
	job.Status = models.JobStatusQueued
	job.CreatedAt = time.Unix(1700000000, m.seq*int64(time.Millisecond)).UTC()
	m.jobs[job.ID] = job
	return job, nil
}

func (m *memoryTestJobRepo) ListByUser(_ context.Context, userID string) ([]models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := make([]models.TestJob, 0)
	for _, j := range m.jobs {
		if j.UserID == userID {
			res = append(res, j)
		}
	}
	sort.Slice(res, func(i, j int) bool {
		return res[i].CreatedAt.After(res[j].CreatedAt)
	})
	return res, nil
}

func (m *memoryTestJobRepo) GetByID(_ context.Context, id string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	return j, nil
}

func (m *memoryTestJobRepo) ClaimNextJob(_ context.Context, maxGlobalRunning, maxPerUserRunning int) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	globalRunning := 0
	runningByUser := make(map[string]int)
	var queued []models.TestJob
	for _, j := range m.jobs {
		if j.Status == models.JobStatusRunning {
			globalRunning++
			runningByUser[j.UserID]++
		} else if j.Status == models.JobStatusQueued {
			queued = append(queued, j)
		}
	}

	if maxGlobalRunning > 0 && globalRunning >= maxGlobalRunning {
		return models.TestJob{}, repository.ErrNoQueuedJobs
	}

	sort.Slice(queued, func(i, j int) bool {
		return queued[i].CreatedAt.Before(queued[j].CreatedAt)
	})

	for _, candidate := range queued {
		if maxPerUserRunning > 0 && runningByUser[candidate.UserID] >= maxPerUserRunning {
			continue
		}
		now := time.Now().UTC()
		candidate.Status = models.JobStatusRunning
		candidate.StartedAt = &now
		m.jobs[candidate.ID] = candidate
		return candidate, nil
	}

	return models.TestJob{}, repository.ErrNoQueuedJobs
}

func (m *memoryTestJobRepo) CancelByOwner(_ context.Context, jobID, userID string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	if j.UserID != userID {
		return models.TestJob{}, repository.ErrJobForbidden
	}
	if !models.CanTransition(j.Status, models.JobStatusCancelled) {
		return models.TestJob{}, repository.ErrInvalidJobTransition
	}
	now := time.Now().UTC()
	j.Status = models.JobStatusCancelled
	j.CompletedAt = &now
	m.jobs[jobID] = j
	return j, nil
}

func (m *memoryTestJobRepo) TransitionStatus(_ context.Context, jobID string, from, to models.JobStatus, errorMessage string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	if j.Status != from || !models.CanTransition(from, to) {
		return models.TestJob{}, repository.ErrInvalidJobTransition
	}
	now := time.Now().UTC()
	j.Status = to
	if errorMessage != "" {
		j.ErrorMessage = errorMessage
	}
	if to.IsTerminal() {
		j.CompletedAt = &now
	}
	m.jobs[jobID] = j
	return j, nil
}

func (m *memoryTestJobRepo) SaveExecutionResult(
	_ context.Context,
	jobID string,
	to models.JobStatus,
	stdout, stderr string,
	exitCode *int,
	errorMessage string,
) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	if j.Status != models.JobStatusRunning && j.Status != models.JobStatusCancelled {
		return models.TestJob{}, repository.ErrInvalidJobTransition
	}
	j.Stdout = stdout
	j.Stderr = stderr
	j.ExitCode = exitCode
	if j.Status != models.JobStatusCancelled {
		j.Status = to
		if errorMessage != "" {
			j.ErrorMessage = errorMessage
		}
	}
	if j.CompletedAt == nil {
		now := time.Now().UTC()
		j.CompletedAt = &now
	}
	m.jobs[jobID] = j
	return j, nil
}

func newTestJobServiceForUnitTest(t *testing.T, limits config.TestLimitsConfig) (*TestJobService, *memoryAppRepo) {
	t.Helper()
	resolver := &mockIPResolver{
		ips: map[string][]net.IPAddr{
			"test.k6.io": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}
	validator := security.NewURLValidatorWithResolver(resolver, time.Second)
	cipher, err := security.NewSecretCipher("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewSecretCipher() error: %v", err)
	}
	appRepo := newMemoryAppRepo()
	cfgSvc := NewTestConfigService(newMemoryTestConfigRepo(), validator, cipher, limits)
	jobSvc := NewTestJobService(newMemoryTestJobRepo(), appRepo, cfgSvc, limits)
	return jobSvc, appRepo
}

func TestTestJobServiceLifecycleOwnershipAndConcurrency(t *testing.T) {
	limits := config.TestLimitsConfig{
		MaxVirtualUsers:          50,
		MaxTestDurationSeconds:   120,
		MaxRequestTimeoutSeconds: 30,
		MaxRequestSizeBytes:      4096,
		MaxActiveJobsPerUser:     2,
		MaxConcurrentJobsGlobal:  2,
		MaxConcurrentJobsPerUser: 1,
	}
	svc, appRepo := newTestJobServiceForUnitTest(t, limits)
	ctx := context.Background()

	userA := uuid.NewString()
	userB := uuid.NewString()

	// Seed an endpoint owned by User A
	appA, _ := appRepo.CreateApplication(ctx, models.Application{ID: uuid.NewString(), UserID: userA, ApplicationName: "App A"})
	epA, _ := appRepo.CreateEndpoint(ctx, models.Endpoint{
		ID:            uuid.NewString(),
		ApplicationID: appA.ID,
		EndpointURL:   "https://test.k6.io",
		HTTPMethod:    "GET",
		AuthType:      "none",
	})

	// User B cannot submit a test referencing User A's endpoint
	if _, err := svc.SubmitTest(ctx, userB, models.SubmitTestRequest{
		EndpointID:      epA.ID,
		VirtualUsers:    5,
		DurationSeconds: 10,
		TimeoutSeconds:  5,
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("SubmitTest(userB, epA) = %v, want ErrForbidden", err)
	}

	// User A submits 2 jobs (reaches MaxActiveJobsPerUser=2)
	job1, err := svc.SubmitTest(ctx, userA, models.SubmitTestRequest{
		EndpointID:      epA.ID,
		VirtualUsers:    10,
		DurationSeconds: 30,
		TimeoutSeconds:  10,
	})
	if err != nil {
		t.Fatalf("SubmitTest(job1) error: %v", err)
	}
	if job1.Status != models.JobStatusQueued || job1.StartedAt != nil || job1.CompletedAt != nil {
		t.Fatalf("unexpected initial job1 state: %+v", job1)
	}

	job2, err := svc.SubmitTest(ctx, userA, models.SubmitTestRequest{
		URL:             "https://test.k6.io/post",
		Method:          "POST",
		VirtualUsers:    5,
		DurationSeconds: 15,
		TimeoutSeconds:  5,
		Body:            `{"ping":true}`,
	})
	if err != nil {
		t.Fatalf("SubmitTest(job2) error: %v", err)
	}

	// 3rd active job for User A rejected by MaxActiveJobsPerUser=2
	if _, err := svc.SubmitTest(ctx, userA, models.SubmitTestRequest{
		URL:             "https://test.k6.io",
		Method:          "GET",
		VirtualUsers:    5,
		DurationSeconds: 10,
		TimeoutSeconds:  5,
	}); !errors.Is(err, ErrConcurrencyLimitExceeded) {
		t.Fatalf("3rd SubmitTest(userA) = %v, want ErrConcurrencyLimitExceeded", err)
	}

	// User B submits a job
	jobB, err := svc.SubmitTest(ctx, userB, models.SubmitTestRequest{
		URL:             "https://test.k6.io",
		Method:          "GET",
		VirtualUsers:    5,
		DurationSeconds: 10,
		TimeoutSeconds:  5,
	})
	if err != nil {
		t.Fatalf("SubmitTest(jobB) error: %v", err)
	}

	// User B cannot view or stop User A's job
	if _, err := svc.GetJob(ctx, userB, job1.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("GetJob(userB, job1) = %v, want ErrForbidden", err)
	}
	if _, err := svc.StopJob(ctx, userB, job1.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("StopJob(userB, job1) = %v, want ErrForbidden", err)
	}

	// ClaimNextJob claims job1 (oldest for User A)
	claimed1, err := svc.ClaimNextJob(ctx)
	if err != nil {
		t.Fatalf("ClaimNextJob(1) error: %v", err)
	}
	if claimed1.ID != job1.ID || claimed1.Status != models.JobStatusRunning || claimed1.StartedAt == nil {
		t.Fatalf("unexpected claimed1: %+v", claimed1)
	}

	// Next ClaimNextJob skips job2 (User A already at MaxConcurrentJobsPerUser=1) and claims jobB
	claimed2, err := svc.ClaimNextJob(ctx)
	if err != nil {
		t.Fatalf("ClaimNextJob(2) error: %v", err)
	}
	if claimed2.ID != jobB.ID || claimed2.Status != models.JobStatusRunning {
		t.Fatalf("unexpected claimed2: %+v", claimed2)
	}

	// Global concurrency limit=2 blocks further claims
	if _, err := svc.ClaimNextJob(ctx); !errors.Is(err, repository.ErrNoQueuedJobs) {
		t.Fatalf("ClaimNextJob(3) = %v, want ErrNoQueuedJobs", err)
	}

	// Complete job1, then User A's job2 becomes claimable once claimed2 is also completed or global slots free
	completed1, err := svc.TransitionJob(ctx, job1.ID, models.JobStatusRunning, models.JobStatusCompleted, "")
	if err != nil || completed1.Status != models.JobStatusCompleted || completed1.CompletedAt == nil {
		t.Fatalf("TransitionJob(COMPLETED) failed: %+v err=%v", completed1, err)
	}

	// Cannot cancel a completed job
	if _, err := svc.StopJob(ctx, userA, job1.ID); !errors.Is(err, ErrInvalidJobTransition) {
		t.Fatalf("StopJob(completed job1) = %v, want ErrInvalidJobTransition", err)
	}

	// Cancel queued job2
	cancelled2, err := svc.StopJob(ctx, userA, job2.ID)
	if err != nil || cancelled2.Status != models.JobStatusCancelled || cancelled2.CompletedAt == nil {
		t.Fatalf("StopJob(job2) failed: %+v err=%v", cancelled2, err)
	}

	// Stopping already-cancelled job2 fails safely
	if _, err := svc.StopJob(ctx, userA, job2.ID); !errors.Is(err, ErrInvalidJobTransition) {
		t.Fatalf("StopJob(already cancelled) = %v, want ErrInvalidJobTransition", err)
	}
}

func TestDistributedSubmissionRequiresKubernetesAndStoresEvenAllocation(t *testing.T) {
	limits := config.TestLimitsConfig{MaxVirtualUsers: 1000, MaxTestDurationSeconds: 120, MaxRequestTimeoutSeconds: 30, MaxRequestSizeBytes: 4096, MaxActiveJobsPerUser: 2, MaxConcurrentJobsGlobal: 2, MaxConcurrentJobsPerUser: 1}
	svc, _ := newTestJobServiceForUnitTest(t, limits)
	userID := uuid.NewString()
	req := models.SubmitTestRequest{URL: "https://test.k6.io", Method: "GET", VirtualUsers: 1000, DurationSeconds: 10, TimeoutSeconds: 5, WorkerCount: 3}
	if _, err := svc.SubmitTest(context.Background(), userID, req); err == nil {
		t.Fatal("expected distributed execution to be rejected outside Kubernetes mode")
	}
	svc.SetDistributedExecutionEnabled(true)
	job, err := svc.SubmitTest(context.Background(), userID, req)
	if err != nil {
		t.Fatal(err)
	}
	if job.Configuration.Distributed == nil || !reflect.DeepEqual(job.Configuration.Distributed.Allocations, []int{334, 333, 333}) {
		t.Fatalf("unexpected distributed configuration: %+v", job.Configuration.Distributed)
	}
}

func TestClaimNextJobConcurrentWorkersNoDuplicateExecution(t *testing.T) {
	limits := config.TestLimitsConfig{
		MaxVirtualUsers:          50,
		MaxTestDurationSeconds:   120,
		MaxRequestTimeoutSeconds: 30,
		MaxRequestSizeBytes:      4096,
		MaxActiveJobsPerUser:     10,
		MaxConcurrentJobsGlobal:  10,
		MaxConcurrentJobsPerUser: 10,
	}
	svc, _ := newTestJobServiceForUnitTest(t, limits)
	ctx := context.Background()
	userID := uuid.NewString()

	const totalJobs = 6
	for i := 0; i < totalJobs; i++ {
		if _, err := svc.SubmitTest(ctx, userID, models.SubmitTestRequest{
			URL:             "https://test.k6.io",
			Method:          "GET",
			VirtualUsers:    5,
			DurationSeconds: 10,
			TimeoutSeconds:  5,
		}); err != nil {
			t.Fatalf("SubmitTest(%d) error: %v", i, err)
		}
	}

	var wg sync.WaitGroup
	claimedCh := make(chan string, totalJobs*2)
	for w := 0; w < 10; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				job, err := svc.ClaimNextJob(ctx)
				if errors.Is(err, repository.ErrNoQueuedJobs) {
					return
				}
				if err != nil {
					t.Errorf("ClaimNextJob() unexpected error: %v", err)
					return
				}
				claimedCh <- job.ID
			}
		}()
	}
	wg.Wait()
	close(claimedCh)

	seen := make(map[string]int)
	for id := range claimedCh {
		seen[id]++
		if seen[id] > 1 {
			t.Fatalf("job %s was claimed more than once (%d times)", id, seen[id])
		}
	}
	if len(seen) != totalJobs {
		t.Fatalf("claimed %d unique jobs, want %d", len(seen), totalJobs)
	}
}
