package service

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

var ErrScheduleLimitExceeded = errors.New("schedule limit exceeded (maximum 20 active schedules)")

type TestScheduleService struct {
	repo    repository.TestScheduleRepository
	configs *TestConfigService
	jobs    *TestJobService
	metrics interface{ RecordScheduledTestAttempt(string) }
}

func (s *TestScheduleService) SetMetrics(m interface{ RecordScheduledTestAttempt(string) }) {
	s.metrics = m
}

func NewTestScheduleService(repo repository.TestScheduleRepository, configs *TestConfigService, jobs *TestJobService) *TestScheduleService {
	return &TestScheduleService{repo: repo, configs: configs, jobs: jobs}
}
func (s *TestScheduleService) Create(ctx context.Context, user string, in models.TestScheduleInput) (models.TestSchedule, error) {
	if s.repo == nil || s.configs == nil {
		return models.TestSchedule{}, ErrServiceUnavailable
	}
	if _, e := s.configs.Get(ctx, user, in.TestConfigID); e != nil {
		return models.TestSchedule{}, e
	}
	items, e := s.repo.ListByUser(ctx, user)
	if e != nil {
		return models.TestSchedule{}, e
	}
	n := 0
	for _, x := range items {
		if x.Status == models.ScheduleEnabled || x.Status == models.SchedulePaused {
			n++
		}
	}
	if n >= 20 {
		return models.TestSchedule{}, ErrScheduleLimitExceeded
	}
	x, e := models.NormalizeScheduleInput(in, user, time.Now())
	if e != nil {
		return x, e
	}
	x.ID = uuid.NewString()
	created, e := s.repo.Create(ctx, x)
	if errors.Is(e, repository.ErrScheduleLimitExceeded) {
		return models.TestSchedule{}, ErrScheduleLimitExceeded
	}
	return created, e
}
func (s *TestScheduleService) List(ctx context.Context, user string) ([]models.TestSchedule, error) {
	return s.repo.ListByUser(ctx, user)
}
func (s *TestScheduleService) Get(ctx context.Context, id, user string) (models.TestSchedule, error) {
	return s.repo.GetByOwner(ctx, id, user)
}
func (s *TestScheduleService) Update(ctx context.Context, id, user string, in models.TestScheduleInput) (models.TestSchedule, error) {
	if _, e := s.repo.GetByOwner(ctx, id, user); e != nil {
		return models.TestSchedule{}, e
	}
	if _, e := s.configs.Get(ctx, user, in.TestConfigID); e != nil {
		return models.TestSchedule{}, e
	}
	x, e := models.NormalizeScheduleInput(in, user, time.Now())
	if e != nil {
		return x, e
	}
	x.ID = id
	return s.repo.Update(ctx, x)
}
func (s *TestScheduleService) Pause(ctx context.Context, id, user string) error {
	return s.repo.SetStatus(ctx, id, user, models.SchedulePaused)
}
func (s *TestScheduleService) Resume(ctx context.Context, id, user string) error {
	x, e := s.repo.GetByOwner(ctx, id, user)
	if e != nil {
		return e
	}
	if x.Type == models.ScheduleOnce && x.NextExecutionAt != nil && !x.NextExecutionAt.After(time.Now()) {
		return models.ErrInvalidSchedule
	}
	return s.repo.SetStatus(ctx, id, user, models.ScheduleEnabled)
}
func (s *TestScheduleService) Delete(ctx context.Context, id, user string) error {
	return s.repo.Delete(ctx, id, user)
}
func (s *TestScheduleService) History(ctx context.Context, id, user string) ([]models.ScheduleExecution, error) {
	return s.repo.History(ctx, id, user)
}
func (s *TestScheduleService) RunDue(ctx context.Context) {
	// Database-backed claims serialize scheduler instances. A unique (schedule_id,scheduled_for)
	// history key is the final idempotency guard; missed repeats are coalesced to one run.
	if s.jobs == nil {
		return
	}
	due, ok := s.repo.(interface {
		ClaimDue(context.Context, int) ([]models.TestSchedule, error)
		CompleteDue(context.Context, models.TestSchedule, string, string, string) error
	})
	if !ok {
		return
	}
	items, e := due.ClaimDue(ctx, 50)
	if e != nil {
		return
	}
	for _, x := range items {
		if x.NextExecutionAt == nil {
			continue
		}
		current, checkErr := s.repo.GetByOwner(ctx, x.ID, x.UserID)
		if checkErr != nil || current.Status != models.ScheduleEnabled {
			continue
		}
		stableID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("pertaas:schedule:"+x.ID+":"+x.NextExecutionAt.UTC().Format(time.RFC3339Nano))).String()
		job, e := s.jobs.SubmitSavedTestWithID(ctx, x.UserID, x.TestConfigID, stableID)
		status := "QUEUED"
		reason := ""
		jobID := ""
		if e != nil {
			status = "FAILED"
			reason = "scheduled test could not be queued"
			if s.metrics != nil {
				s.metrics.RecordScheduledTestAttempt("failed")
			}
		} else {
			jobID = job.ID
			s.jobs.NotifyQueued()
			if s.metrics != nil {
				s.metrics.RecordScheduledTestAttempt("queued")
			}
		}
		_ = due.CompleteDue(ctx, x, jobID, status, reason)
	}
}

var _ = repository.ErrTestScheduleNotFound
