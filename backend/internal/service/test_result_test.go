package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

type memoryTestResultRepo struct {
	byJob map[string]models.TestResult
}

func newMemoryTestResultRepo() *memoryTestResultRepo {
	return &memoryTestResultRepo{byJob: make(map[string]models.TestResult)}
}

func (m *memoryTestResultRepo) CreateIfAbsent(_ context.Context, res models.TestResult) (models.TestResult, bool, error) {
	if existing, exists := m.byJob[res.JobID]; exists {
		return existing, false, nil
	}
	res.CreatedAt = time.Now().UTC()
	m.byJob[res.JobID] = res
	return res, true, nil
}

func (m *memoryTestResultRepo) GetByJobID(_ context.Context, jobID string) (models.TestResult, error) {
	res, ok := m.byJob[jobID]
	if !ok {
		return models.TestResult{}, repository.ErrTestResultNotFound
	}
	return res, nil
}

func (m *memoryTestResultRepo) GetDashboardSummary(_ context.Context, _ string) (repository.DashboardSummary, error) {
	return repository.DashboardSummary{RecentTests: []models.TestJob{}}, nil
}

func TestTestResultServiceOwnershipAndThresholds(t *testing.T) {
	jobRepo := newMemoryTestJobRepo()
	resRepo := newMemoryTestResultRepo()
	svc := NewTestResultService(jobRepo, resRepo)

	ctx := context.Background()
	ownerID := uuid.NewString()
	otherID := uuid.NewString()
	jobID := uuid.NewString()

	_, _ = jobRepo.Enqueue(ctx, models.TestJob{ID: jobID, UserID: ownerID}, 10)
	_, _ = jobRepo.ClaimNextJob(ctx, 10, 10)
	_, _ = jobRepo.TransitionStatus(ctx, jobID, models.JobStatusRunning, models.JobStatusCompleted, "")

	_, inserted, err := resRepo.CreateIfAbsent(ctx, models.TestResult{
		ID:                 uuid.NewString(),
		JobID:              jobID,
		TotalRequests:      100,
		SuccessfulRequests: 95,
		FailedRequests:     5,
		P99Latency:         88.5,
		ThresholdsPassed:   false,
		TestStartedAt:      time.Now().Add(-5 * time.Second).UTC(),
		TestEndedAt:        time.Now().UTC(),
	})
	if err != nil || !inserted {
		t.Fatalf("CreateIfAbsent() inserted=%v err=%v", inserted, err)
	}

	// Duplicate insert returns existing without inserting again
	_, insertedAgain, err := resRepo.CreateIfAbsent(ctx, models.TestResult{ID: uuid.NewString(), JobID: jobID, TotalRequests: 999})
	if err != nil || insertedAgain {
		t.Fatalf("duplicate CreateIfAbsent() inserted=%v err=%v", insertedAgain, err)
	}

	// Non-owner blocked
	if _, err := svc.GetResultsByJob(ctx, otherID, jobID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("GetResultsByJob(other) = %v, want ErrForbidden", err)
	}

	// Owner gets results distinguishing execution success from threshold failure
	resp, err := svc.GetResultsByJob(ctx, ownerID, jobID)
	if err != nil {
		t.Fatalf("GetResultsByJob(owner) error: %v", err)
	}
	if !resp.ExecutionSucceeded || resp.ThresholdsPassed || resp.Results.TotalRequests != 100 || resp.Results.P99Latency != 88.5 {
		t.Fatalf("unexpected result response: %+v", resp)
	}
}
