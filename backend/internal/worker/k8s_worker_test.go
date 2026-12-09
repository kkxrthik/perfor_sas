package worker

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/database"
	"github.com/kkxrthik/perfor_sas/backend/internal/k6runner"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

type stubK8sRepo struct {
	*memJobRepo
	activeK8s []models.TestJob
}

func (s *stubK8sRepo) UpdateK8sMetadata(_ context.Context, _, _, _, _ string) error {
	return nil
}

func (s *stubK8sRepo) ListActiveK8sJobs(_ context.Context) ([]models.TestJob, error) {
	return s.activeK8s, nil
}

type stubK8sExecutorAndReconciler struct {
	stubExecutor
	reconciled map[string]k6runner.RunResult
}

func (s stubK8sExecutorAndReconciler) ReconcileJob(_ context.Context, job models.TestJob, _ k6runner.ExecutionSpec) (bool, k6runner.RunResult) {
	res, ok := s.reconciled[job.ID]
	return ok, res
}

func TestWorkerReconcileOnceSkipsLocallyActiveAndSyncsOrphanedJobs(t *testing.T) {
	repo := &stubK8sRepo{memJobRepo: newMemJobRepo()}

	orphanCompleted := models.TestJob{
		ID:         "88888888-8888-8888-8888-000000000001",
		UserID:     "user-1",
		Status:     models.JobStatusRunning,
		K8sJobName: "pertaas-k6-orphan-1",
		Configuration: models.TestJobConfigSnapshot{
			Name:            "Orphan Completed",
			URL:             "https://example.org",
			Method:          "GET",
			VirtualUsers:    2,
			DurationSeconds: 2,
			TimeoutSeconds:  2,
			Headers:         map[string]string{},
		},
	}
	orphanMissing := models.TestJob{
		ID:         "99999999-9999-9999-9999-000000000002",
		UserID:     "user-1",
		Status:     models.JobStatusRunning,
		K8sJobName: "pertaas-k6-orphan-2",
		Configuration: models.TestJobConfigSnapshot{
			Name:            "Orphan Missing",
			URL:             "https://example.org",
			Method:          "GET",
			VirtualUsers:    1,
			DurationSeconds: 1,
			TimeoutSeconds:  2,
			Headers:         map[string]string{},
		},
	}
	activeLocal := models.TestJob{
		ID:         "aaaaaaaa-aaaa-aaaa-aaaa-000000000003",
		UserID:     "user-1",
		Status:     models.JobStatusRunning,
		K8sJobName: "pertaas-k6-active-3",
	}

	repo.mu.Lock()
	repo.jobs[orphanCompleted.ID] = orphanCompleted
	repo.jobs[orphanMissing.ID] = orphanMissing
	repo.jobs[activeLocal.ID] = activeLocal
	repo.mu.Unlock()
	repo.activeK8s = []models.TestJob{orphanCompleted, orphanMissing, activeLocal}

	exec := stubK8sExecutorAndReconciler{
		reconciled: map[string]k6runner.RunResult{
			orphanCompleted.ID: {
				ExitCode:  0,
				StartedAt: time.Now().Add(-3 * time.Second).UTC(),
				EndedAt:   time.Now().UTC(),
				Stdout: `
     http_req_duration..: avg=10.00ms min=4.00ms med=9.00ms max=20.00ms p(90)=16.00ms p(95)=18.00ms p(99)=19.00ms
     http_req_failed....: 0.00% 0 out of 50
     http_reqs..........: 50 25.00/s
     iterations.........: 50 25.00/s
     vus_max............: 2 min=2 max=2
`,
			},
			orphanMissing.ID: {
				ExitCode: -1,
				Err:      context.DeadlineExceeded,
				TimedOut: true,
			},
			activeLocal.ID: {
				ExitCode: 0,
			},
		},
	}

	w := NewWorker(repo, nil, nil, exec, config.TestLimitsConfig{MaxConcurrentJobsGlobal: 2, MaxConcurrentJobsPerUser: 2}, time.Second, nil)
	// Simulate activeLocal currently tracked in-memory by this worker.
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.registerCancel(activeLocal.ID, cancel)

	if err := w.ReconcileOnce(context.Background()); err != nil {
		t.Fatalf("ReconcileOnce() error: %v", err)
	}

	got1, _ := repo.GetByID(context.Background(), orphanCompleted.ID)
	if got1.Status != models.JobStatusCompleted {
		t.Fatalf("expected orphanCompleted -> COMPLETED, got %s", got1.Status)
	}
	got2, _ := repo.GetByID(context.Background(), orphanMissing.ID)
	if got2.Status != models.JobStatusTimedOut {
		t.Fatalf("expected orphanMissing -> TIMED_OUT, got %s", got2.Status)
	}
	got3, _ := repo.GetByID(context.Background(), activeLocal.ID)
	if got3.Status != models.JobStatusRunning {
		t.Fatalf("expected locally active job to stay RUNNING during reconciliation, got %s", got3.Status)
	}
}

func TestPostgresK8sMetadataTrackingAndReconcile(t *testing.T) {
	if os.Getenv("PERTAAS_PG_INTEGRATION") != "1" {
		t.Skip("set PERTAAS_PG_INTEGRATION=1 to run PostgreSQL Kubernetes metadata tracking test")
	}

	_ = config.LoadDotEnv("../../.env", ".env")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load() error: %v", err)
	}

	db, err := database.OpenPool(cfg.DB)
	if err != nil {
		t.Fatalf("database.OpenPool() error: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	if err := db.Ping(ctx); err != nil {
		t.Fatalf("db.Ping() error: %v", err)
	}

	userRepo := repository.NewPostgresUserRepository(db.SQL())
	jobRepo := repository.NewPostgresTestJobRepository(db.SQL())
	resRepo := repository.NewPostgresTestResultRepository(db.SQL())

	userID := uuid.NewString()
	if _, err := userRepo.Create(ctx, models.User{
		ID:           userID,
		Name:         "K8s PG Tester",
		Email:        "k8s-pg-" + userID[:8] + "@example.com",
		PasswordHash: "hash",
	}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	defer func() {
		_, _ = db.SQL().ExecContext(context.Background(), `DELETE FROM users WHERE id = $1`, userID)
	}()

	jobID := uuid.NewString()
	if _, err := jobRepo.Enqueue(ctx, models.TestJob{
		ID:     jobID,
		UserID: userID,
		Configuration: models.TestJobConfigSnapshot{
			Name:            "PG K8s Tracking",
			URL:             "https://example.org",
			Method:          "GET",
			VirtualUsers:    2,
			DurationSeconds: 2,
			TimeoutSeconds:  2,
			Headers:         map[string]string{},
		},
	}, 5); err != nil {
		t.Fatalf("Enqueue() error: %v", err)
	}

	claimed, err := jobRepo.ClaimNextJob(ctx, 10, 5)
	if err != nil {
		t.Fatalf("ClaimNextJob() error: %v", err)
	}
	if claimed.ID != jobID {
		t.Fatalf("claimed unexpected job %s (want %s)", claimed.ID, jobID)
	}

	k8sJobName := "pertaas-k6-" + jobID
	k8sPodName := k8sJobName + "-pod-xyz"
	if err := jobRepo.UpdateK8sMetadata(ctx, jobID, "pertaas-workers", k8sJobName, k8sPodName); err != nil {
		t.Fatalf("UpdateK8sMetadata() error: %v", err)
	}

	active, err := jobRepo.ListActiveK8sJobs(ctx)
	if err != nil {
		t.Fatalf("ListActiveK8sJobs() error: %v", err)
	}
	var found bool
	for _, j := range active {
		if j.ID == jobID && j.K8sNamespace == "pertaas-workers" && j.K8sJobName == k8sJobName && j.K8sPodName == k8sPodName {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected job %s with persisted K8s metadata in ListActiveK8sJobs, got %+v", jobID, active)
	}

	exec := stubK8sExecutorAndReconciler{
		reconciled: map[string]k6runner.RunResult{
			jobID: {
				ExitCode:  0,
				StartedAt: time.Now().Add(-2 * time.Second).UTC(),
				EndedAt:   time.Now().UTC(),
				Stdout: `
     http_req_duration..: avg=11.00ms min=5.00ms med=10.00ms max=22.00ms p(90)=17.00ms p(95)=19.00ms p(99)=21.00ms
     http_req_failed....: 0.00% 0 out of 40
     http_reqs..........: 40 20.00/s
     iterations.........: 40 20.00/s
     vus_max............: 2 min=2 max=2
`,
			},
		},
	}

	w := NewWorker(jobRepo, nil, nil, exec, cfg.TestLimits, time.Second, nil)
	w.SetResultRepository(resRepo)
	if err := w.ReconcileOnce(ctx); err != nil {
		t.Fatalf("ReconcileOnce() error: %v", err)
	}

	finalJob, err := jobRepo.GetByID(ctx, jobID)
	if err != nil || finalJob.Status != models.JobStatusCompleted {
		t.Fatalf("expected COMPLETED after ReconcileOnce, got %+v err=%v", finalJob, err)
	}
	savedRes, err := resRepo.GetByJobID(ctx, jobID)
	if err != nil || savedRes.TotalRequests != 40 {
		t.Fatalf("expected 40 persisted requests after reconcile, got %+v err=%v", savedRes, err)
	}

	remainingActive, err := jobRepo.ListActiveK8sJobs(ctx)
	if err != nil {
		t.Fatalf("ListActiveK8sJobs(after) error: %v", err)
	}
	for _, j := range remainingActive {
		if j.ID == jobID {
			t.Fatalf("completed job %s should no longer be in ListActiveK8sJobs", jobID)
		}
	}
}
