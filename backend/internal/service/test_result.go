package service

import (
	"context"
	"errors"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

// ErrTestResultNotFound indicates no metrics have been recorded for the test job.
var ErrTestResultNotFound = errors.New("test results not found")

// TestResultResponse presents a job's execution outcome separately from performance threshold status.
type TestResultResponse struct {
	JobID              string            `json:"job_id"`
	JobStatus          models.JobStatus  `json:"job_status"`
	ExecutionSucceeded bool              `json:"execution_succeeded"`
	ThresholdsPassed   bool              `json:"thresholds_passed"`
	Results            models.TestResult `json:"results"`
}

// TestResultService retrieves persisted performance metrics with strict job ownership enforcement.
type TestResultService struct {
	jobRepo    repository.TestJobRepository
	resultRepo repository.TestResultRepository
}

// NewTestResultService constructs a TestResultService.
func NewTestResultService(jobRepo repository.TestJobRepository, resultRepo repository.TestResultRepository) *TestResultService {
	return &TestResultService{
		jobRepo:    jobRepo,
		resultRepo: resultRepo,
	}
}

// GetResultsByJob verifies job ownership and returns persisted k6 metrics for jobID.
func (s *TestResultService) GetResultsByJob(ctx context.Context, userID, jobID string) (TestResultResponse, error) {
	if s.jobRepo == nil || s.resultRepo == nil {
		return TestResultResponse{}, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return TestResultResponse{}, err
	}
	if err := validateUUID(jobID, "job_id"); err != nil {
		return TestResultResponse{}, err
	}

	job, err := s.jobRepo.GetByID(ctx, jobID)
	if err != nil {
		if errors.Is(err, repository.ErrTestJobNotFound) {
			return TestResultResponse{}, ErrTestJobNotFound
		}
		return TestResultResponse{}, err
	}
	if job.UserID != userID {
		return TestResultResponse{}, ErrForbidden
	}

	res, err := s.resultRepo.GetByJobID(ctx, jobID)
	if err != nil {
		if errors.Is(err, repository.ErrTestResultNotFound) {
			return TestResultResponse{}, ErrTestResultNotFound
		}
		return TestResultResponse{}, err
	}

	return TestResultResponse{
		JobID:              job.ID,
		JobStatus:          job.Status,
		ExecutionSucceeded: job.Status == models.JobStatusCompleted,
		ThresholdsPassed:   res.ThresholdsPassed,
		Results:            res,
	}, nil
}

// GetDashboardSummary returns aggregated test counts, averages, and recent activity for userID.
func (s *TestResultService) GetDashboardSummary(ctx context.Context, userID string) (repository.DashboardSummary, error) {
	if s.resultRepo == nil {
		return repository.DashboardSummary{}, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return repository.DashboardSummary{}, err
	}
	return s.resultRepo.GetDashboardSummary(ctx, userID)
}
