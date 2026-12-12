package service

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

var (
	// ErrTestJobNotFound indicates the requested test job does not exist.
	ErrTestJobNotFound = errors.New("test job not found")
	// ErrInvalidJobTransition indicates an illegal job state transition.
	ErrInvalidJobTransition = errors.New("invalid job state transition")
	// ErrConcurrencyLimitExceeded indicates the user's active job quota has been reached.
	ErrConcurrencyLimitExceeded = errors.New("active job concurrency limit exceeded")
)

// JobExecutionHooks notifies background workers of newly queued or cancelled jobs.
type JobExecutionHooks interface {
	NotifyQueued()
	CancelRunningJob(jobID string)
}

// TestJobService manages test job submission, queueing, ownership, cancellation, and safe worker claiming.
type TestJobService struct {
	jobRepo       repository.TestJobRepository
	appRepo       repository.ApplicationRepository
	configService *TestConfigService
	limits        config.TestLimitsConfig
	hooks         JobExecutionHooks
}

// SetExecutionHooks attaches optional worker notification and cancellation hooks.
func (s *TestJobService) SetExecutionHooks(hooks JobExecutionHooks) {
	s.hooks = hooks
}

// NotifyQueued wakes the worker after an externally coordinated queue transaction commits.
func (s *TestJobService) NotifyQueued() {
	if s.hooks != nil {
		s.hooks.NotifyQueued()
	}
}

// SubmitSavedTest creates a job from an owned saved configuration, restoring encrypted
// credentials only in memory and revalidating the target through the normal submission path.
func (s *TestJobService) SubmitSavedTest(ctx context.Context, userID, configID string) (models.TestJob, error) {
	return s.SubmitSavedTestWithID(ctx, userID, configID, "")
}

// SubmitSavedTestWithID supports idempotent scheduler retries using a stable internal job ID.
func (s *TestJobService) SubmitSavedTestWithID(ctx context.Context, userID, configID, jobID string) (models.TestJob, error) {
	cfg, err := s.configService.Get(ctx, userID, configID)
	if err != nil {
		return models.TestJob{}, err
	}
	secrets, err := s.configService.DecryptRawSecrets(cfg.EncryptedSecrets)
	if err != nil {
		return models.TestJob{}, err
	}
	headers := map[string]string{}
	for k, v := range cfg.Headers {
		if v != "********" {
			headers[k] = v
		}
	}
	for k, v := range secrets.SensitiveHeaders {
		headers[k] = v
	}
	auth := secrets.Auth
	return s.SubmitTest(ctx, userID, models.SubmitTestRequest{JobID: jobID, Name: cfg.Name, URL: cfg.URL, Method: cfg.Method, VirtualUsers: cfg.VirtualUsers, DurationSeconds: cfg.DurationSeconds, TimeoutSeconds: cfg.TimeoutSeconds, Headers: headers, Auth: &auth, Body: cfg.Body, Thresholds: cfg.Thresholds})
}

// NewTestJobService constructs a TestJobService.
func NewTestJobService(
	jobRepo repository.TestJobRepository,
	appRepo repository.ApplicationRepository,
	configService *TestConfigService,
	limits config.TestLimitsConfig,
) *TestJobService {
	return &TestJobService{
		jobRepo:       jobRepo,
		appRepo:       appRepo,
		configService: configService,
		limits:        limits,
	}
}

// Limits returns the platform limits enforced by the underlying configuration service.
func (s *TestJobService) Limits() models.TestPlatformLimits {
	if s.configService != nil {
		return s.configService.Limits()
	}
	return models.TestPlatformLimits{
		MaxVirtualUsers:          s.limits.MaxVirtualUsers,
		MaxTestDurationSeconds:   s.limits.MaxTestDurationSeconds,
		MaxRequestTimeoutSeconds: s.limits.MaxRequestTimeoutSeconds,
		MaxRequestSizeBytes:      s.limits.MaxRequestSizeBytes,
	}
}

// SubmitTest validates the configuration, enforces ownership and concurrency limits, and enqueues a QUEUED job.
func (s *TestJobService) SubmitTest(ctx context.Context, userID string, req models.SubmitTestRequest) (models.TestJob, error) {
	if s.jobRepo == nil || s.configService == nil {
		return models.TestJob{}, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return models.TestJob{}, err
	}

	var endpointIDPtr *string
	cleanEndpointID := strings.TrimSpace(req.EndpointID)
	if cleanEndpointID != "" {
		if err := validateUUID(cleanEndpointID, "endpoint_id"); err != nil {
			return models.TestJob{}, err
		}
		if s.appRepo == nil {
			return models.TestJob{}, ErrServiceUnavailable
		}
		ep, ownerUserID, err := s.appRepo.GetEndpointWithOwner(ctx, cleanEndpointID)
		if err != nil {
			if errors.Is(err, repository.ErrEndpointNotFound) {
				return models.TestJob{}, ErrEndpointNotFound
			}
			return models.TestJob{}, err
		}
		if ownerUserID != userID {
			return models.TestJob{}, ErrForbidden
		}
		endpointIDPtr = &cleanEndpointID
		if strings.TrimSpace(req.URL) == "" {
			req.URL = ep.EndpointURL
		}
		if strings.TrimSpace(req.Method) == "" {
			req.Method = ep.HTTPMethod
		}
	}

	norm, err := s.configService.validateAndNormalize(ctx, models.TestConfigInput{
		Name:            req.Name,
		URL:             req.URL,
		Method:          req.Method,
		VirtualUsers:    req.VirtualUsers,
		DurationSeconds: req.DurationSeconds,
		TimeoutSeconds:  req.TimeoutSeconds,
		Headers:         req.Headers,
		Auth:            req.Auth,
		Body:            req.Body,
		Thresholds:      req.Thresholds,
	})
	if err != nil {
		return models.TestJob{}, err
	}

	encryptedSecrets, err := s.configService.encryptSecrets(norm.secrets)
	if err != nil {
		return models.TestJob{}, err
	}

	jobID := strings.TrimSpace(req.JobID)
	if jobID == "" {
		jobID = uuid.NewString()
	} else if _, err := uuid.Parse(jobID); err != nil {
		return models.TestJob{}, &ValidationError{Message: "invalid internal job id"}
	}
	job := models.TestJob{
		ID:         jobID,
		UserID:     userID,
		EndpointID: endpointIDPtr,
		Configuration: models.TestJobConfigSnapshot{
			Name:            norm.name,
			URL:             norm.url,
			Method:          norm.method,
			VirtualUsers:    norm.virtualUsers,
			DurationSeconds: norm.durationSeconds,
			TimeoutSeconds:  norm.timeoutSeconds,
			Headers:         norm.redactedHeaders,
			Auth:            norm.authPreview,
			Body:            norm.body,
			Thresholds:      norm.thresholds,
		},
		EncryptedSecrets: encryptedSecrets,
		Status:           models.JobStatusQueued,
	}

	created, err := s.jobRepo.Enqueue(ctx, job, s.limits.MaxActiveJobsPerUser)
	if err != nil {
		if errors.Is(err, repository.ErrConcurrencyLimitExceeded) {
			return models.TestJob{}, ErrConcurrencyLimitExceeded
		}
		return models.TestJob{}, err
	}
	if s.hooks != nil {
		s.hooks.NotifyQueued()
	}
	return created, nil
}

// ListJobs returns all test jobs owned by userID.
func (s *TestJobService) ListJobs(ctx context.Context, userID string) ([]models.TestJob, error) {
	if s.jobRepo == nil {
		return nil, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return nil, err
	}
	return s.jobRepo.ListByUser(ctx, userID)
}

// GetJob returns a single test job if owned by userID.
func (s *TestJobService) GetJob(ctx context.Context, userID, jobID string) (models.TestJob, error) {
	if s.jobRepo == nil {
		return models.TestJob{}, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return models.TestJob{}, err
	}
	if err := validateUUID(jobID, "job_id"); err != nil {
		return models.TestJob{}, err
	}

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

// StopJob safely cancels a QUEUED or RUNNING job owned by userID.
func (s *TestJobService) StopJob(ctx context.Context, userID, jobID string) (models.TestJob, error) {
	if s.jobRepo == nil {
		return models.TestJob{}, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return models.TestJob{}, err
	}
	if err := validateUUID(jobID, "job_id"); err != nil {
		return models.TestJob{}, err
	}

	cancelled, err := s.jobRepo.CancelByOwner(ctx, jobID, userID)
	if err != nil {
		switch {
		case errors.Is(err, repository.ErrTestJobNotFound):
			return models.TestJob{}, ErrTestJobNotFound
		case errors.Is(err, repository.ErrJobForbidden):
			return models.TestJob{}, ErrForbidden
		case errors.Is(err, repository.ErrInvalidJobTransition):
			return models.TestJob{}, ErrInvalidJobTransition
		default:
			return models.TestJob{}, err
		}
	}
	if s.hooks != nil {
		s.hooks.CancelRunningJob(jobID)
	}
	return cancelled, nil
}

// ClaimNextJob claims the next QUEUED job under global and per-user concurrency limits.
func (s *TestJobService) ClaimNextJob(ctx context.Context) (models.TestJob, error) {
	if s.jobRepo == nil {
		return models.TestJob{}, ErrServiceUnavailable
	}
	return s.jobRepo.ClaimNextJob(ctx, s.limits.MaxConcurrentJobsGlobal, s.limits.MaxConcurrentJobsPerUser)
}

// TransitionJob advances a job's status safely using state-machine rules.
func (s *TestJobService) TransitionJob(ctx context.Context, jobID string, from, to models.JobStatus, errMsg string) (models.TestJob, error) {
	if s.jobRepo == nil {
		return models.TestJob{}, ErrServiceUnavailable
	}
	updated, err := s.jobRepo.TransitionStatus(ctx, jobID, from, to, errMsg)
	if err != nil {
		switch {
		case errors.Is(err, repository.ErrTestJobNotFound):
			return models.TestJob{}, ErrTestJobNotFound
		case errors.Is(err, repository.ErrInvalidJobTransition):
			return models.TestJob{}, ErrInvalidJobTransition
		default:
			return models.TestJob{}, err
		}
	}
	return updated, nil
}
