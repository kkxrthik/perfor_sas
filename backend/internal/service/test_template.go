package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

var ErrForbiddenTemplate = errors.New("forbidden")
var ErrInvalidTemplate = errors.New("invalid template")

type TestTemplateService struct {
	repo    repository.TestTemplateRepository
	configs *TestConfigService
}

func NewTestTemplateService(repo repository.TestTemplateRepository, configs *TestConfigService) *TestTemplateService {
	return &TestTemplateService{repo: repo, configs: configs}
}
func (s *TestTemplateService) List(ctx context.Context, user, category, kind string) ([]models.TestTemplate, error) {
	if s.repo == nil {
		return nil, ErrServiceUnavailable
	}
	items, e := s.repo.List(ctx, user)
	if e != nil {
		return nil, e
	}
	category = strings.TrimSpace(category)
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind != "" && kind != "built_in" && kind != "custom" {
		return nil, fmt.Errorf("%w: type must be built_in or custom", ErrInvalidTemplate)
	}
	out := items[:0]
	for _, t := range items {
		if category != "" && !strings.EqualFold(category, t.Category) {
			continue
		}
		if kind == "built_in" && t.Visibility != "PLATFORM" {
			continue
		}
		if kind == "custom" && t.Visibility != "PRIVATE" {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}
func (s *TestTemplateService) Get(ctx context.Context, user, id string) (models.TestTemplate, error) {
	if s.repo == nil {
		return models.TestTemplate{}, ErrServiceUnavailable
	}
	if _, e := uuid.Parse(id); e != nil {
		return models.TestTemplate{}, fmt.Errorf("%w: invalid template id", ErrInvalidTemplate)
	}
	t, e := s.repo.Get(ctx, id)
	if e != nil {
		return t, e
	}
	if t.Visibility != "PLATFORM" && (t.OwnerID == nil || *t.OwnerID != user) {
		return models.TestTemplate{}, ErrForbiddenTemplate
	}
	return t, nil
}
func (s *TestTemplateService) Use(ctx context.Context, user, id string) (models.TestConfigInput, error) {
	if s.configs == nil {
		return models.TestConfigInput{}, ErrServiceUnavailable
	}
	t, e := s.Get(ctx, user, id)
	if e != nil {
		return models.TestConfigInput{}, e
	}
	in := t.Configuration
	in.Name = t.Name
	in.URL = ""
	in.Auth = &models.TestAuthInput{Type: "none"}
	limits := s.configs.Limits()
	if limits.MaxVirtualUsers > 0 && in.VirtualUsers > limits.MaxVirtualUsers {
		in.VirtualUsers = limits.MaxVirtualUsers
	}
	if limits.MaxTestDurationSeconds > 0 && in.DurationSeconds > limits.MaxTestDurationSeconds {
		in.DurationSeconds = limits.MaxTestDurationSeconds
	}
	if limits.MaxRequestTimeoutSeconds > 0 && in.TimeoutSeconds > limits.MaxRequestTimeoutSeconds {
		in.TimeoutSeconds = limits.MaxRequestTimeoutSeconds
	}
	return in, nil
}
func (s *TestTemplateService) Create(ctx context.Context, user string, in models.TestTemplateInput) (models.TestTemplate, error) {
	return s.save(ctx, user, "", in)
}
func (s *TestTemplateService) Update(ctx context.Context, user, id string, in models.TestTemplateInput) (models.TestTemplate, error) {
	t, e := s.Get(ctx, user, id)
	if e != nil {
		return models.TestTemplate{}, e
	}
	if t.Visibility != "PRIVATE" {
		return models.TestTemplate{}, ErrForbiddenTemplate
	}
	return s.save(ctx, user, id, in)
}
func (s *TestTemplateService) save(ctx context.Context, user, id string, in models.TestTemplateInput) (models.TestTemplate, error) {
	if s.repo == nil || s.configs == nil {
		return models.TestTemplate{}, ErrServiceUnavailable
	}
	if _, e := uuid.Parse(user); e != nil {
		return models.TestTemplate{}, fmt.Errorf("%w: invalid user", ErrInvalidTemplate)
	}
	name := strings.TrimSpace(in.Name)
	category := strings.TrimSpace(in.Category)
	desc := strings.TrimSpace(in.Description)
	if name == "" || len(name) > 120 {
		return models.TestTemplate{}, fmt.Errorf("%w: name is required (maximum 120 characters)", ErrInvalidTemplate)
	}
	if category == "" || len(category) > 60 {
		return models.TestTemplate{}, fmt.Errorf("%w: category is required (maximum 60 characters)", ErrInvalidTemplate)
	}
	if len(desc) > 1000 {
		return models.TestTemplate{}, fmt.Errorf("%w: description cannot exceed 1000 characters", ErrInvalidTemplate)
	}
	if _, err := uuid.Parse(in.TestConfigID); err != nil {
		return models.TestTemplate{}, fmt.Errorf("%w: test_config_id must be a UUID", ErrInvalidTemplate)
	}
	cfg, e := s.configs.Get(ctx, user, in.TestConfigID)
	if e != nil {
		return models.TestTemplate{}, e
	}
	// Keep only standard content negotiation headers. Arbitrary custom headers and
	// request bodies can carry credentials, so templates deliberately omit them.
	headers := map[string]string{}
	for k, v := range cfg.Headers {
		if strings.EqualFold(k, "Accept") || strings.EqualFold(k, "Content-Type") {
			headers[k] = v
		}
	}
	configuration := models.TestConfigInput{Name: cfg.Name, Method: cfg.Method, VirtualUsers: cfg.VirtualUsers, DurationSeconds: cfg.DurationSeconds, TimeoutSeconds: cfg.TimeoutSeconds, Headers: headers, Auth: &models.TestAuthInput{Type: "none"}, Thresholds: cfg.Thresholds}
	sourceID := cfg.ID
	t := models.TestTemplate{ID: id, OwnerID: &user, SourceConfigID: &sourceID, Name: name, Description: desc, Category: category, Configuration: configuration, Visibility: "PRIVATE"}
	if id == "" {
		return s.repo.Create(ctx, t)
	}
	return s.repo.Update(ctx, t)
}
func (s *TestTemplateService) Delete(ctx context.Context, user, id string) error {
	t, e := s.Get(ctx, user, id)
	if e != nil {
		return e
	}
	if t.Visibility != "PRIVATE" {
		return ErrForbiddenTemplate
	}
	return s.repo.Delete(ctx, id, user)
}
