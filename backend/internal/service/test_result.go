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
	JobID               string                      `json:"job_id"`
	JobStatus           models.JobStatus            `json:"job_status"`
	ExecutionSucceeded  bool                        `json:"execution_succeeded"`
	ThresholdsPassed    bool                        `json:"thresholds_passed"`
	ThresholdEvaluation *models.ThresholdEvaluation `json:"threshold_evaluation,omitempty"`
	Results             models.TestResult           `json:"results"`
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

	eval := res.ThresholdEvaluation
	if eval == nil {
		evaluated := EvaluateThresholds(job.Configuration.Thresholds, res, res.ThresholdsPassed)
		eval = &evaluated
		res.ThresholdEvaluation = eval
	}

	return TestResultResponse{
		JobID:               job.ID,
		JobStatus:           job.Status,
		ExecutionSucceeded:  job.Status == models.JobStatusCompleted,
		ThresholdsPassed:    res.ThresholdsPassed,
		ThresholdEvaluation: eval,
		Results:             res,
	}, nil
}

// CompareTests compares two owned test runs side by side across latency, throughput, and error rate.
func (s *TestResultService) CompareTests(ctx context.Context, userID, baselineJobID, candidateJobID string) (TestComparisonResponse, error) {
	if s.jobRepo == nil || s.resultRepo == nil {
		return TestComparisonResponse{}, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return TestComparisonResponse{}, err
	}
	if err := validateUUID(baselineJobID, "baseline"); err != nil {
		return TestComparisonResponse{}, err
	}
	if err := validateUUID(candidateJobID, "candidate"); err != nil {
		return TestComparisonResponse{}, err
	}
	if baselineJobID == candidateJobID {
		return TestComparisonResponse{}, &ValidationError{Message: "baseline and candidate must reference two different test runs"}
	}

	baselineJob, err := s.requireOwnedJob(ctx, userID, baselineJobID)
	if err != nil {
		return TestComparisonResponse{}, err
	}
	candidateJob, err := s.requireOwnedJob(ctx, userID, candidateJobID)
	if err != nil {
		return TestComparisonResponse{}, err
	}

	baselineRes, err := s.resultRepo.GetByJobID(ctx, baselineJobID)
	if err != nil {
		if errors.Is(err, repository.ErrTestResultNotFound) {
			return TestComparisonResponse{}, ErrTestResultNotFound
		}
		return TestComparisonResponse{}, err
	}
	candidateRes, err := s.resultRepo.GetByJobID(ctx, candidateJobID)
	if err != nil {
		if errors.Is(err, repository.ErrTestResultNotFound) {
			return TestComparisonResponse{}, ErrTestResultNotFound
		}
		return TestComparisonResponse{}, err
	}

	return CompareRuns(baselineJob, candidateJob, baselineRes, candidateRes), nil
}

func (s *TestResultService) requireOwnedJob(ctx context.Context, userID, jobID string) (models.TestJob, error) {
	job, err := s.jobRepo.GetByID(ctx, jobID)
	if err != nil {
		if errors.Is(err, repository.ErrTestJobNotFound) {
			return models.TestJob{}, ErrTestJobNotFound
		}
		return models.TestJob{}, err
	}
	if job.UserID != userID {
		return models.TestJob{}, ErrForbidden
	}
	return job, nil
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
