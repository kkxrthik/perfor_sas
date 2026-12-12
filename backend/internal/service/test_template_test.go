package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

type memoryTemplateRepo struct {
	items map[string]models.TestTemplate
}

func newMemoryTemplateRepo() *memoryTemplateRepo {
	return &memoryTemplateRepo{items: map[string]models.TestTemplate{}}
}
func (m *memoryTemplateRepo) List(_ context.Context, user string) ([]models.TestTemplate, error) {
	out := []models.TestTemplate{}
	for _, t := range m.items {
		if t.Visibility == "PLATFORM" || t.OwnerID != nil && *t.OwnerID == user {
			out = append(out, t)
		}
	}
	return out, nil
}
func (m *memoryTemplateRepo) Get(_ context.Context, id string) (models.TestTemplate, error) {
	t, ok := m.items[id]
	if !ok {
		return t, repository.ErrTestTemplateNotFound
	}
	return t, nil
}
func (m *memoryTemplateRepo) Create(_ context.Context, t models.TestTemplate) (models.TestTemplate, error) {
	t.ID = uuid.NewString()
	t.Version = 1
	t.CreatedAt = time.Now()
	t.UpdatedAt = t.CreatedAt
	m.items[t.ID] = t
	return t, nil
}
func (m *memoryTemplateRepo) Update(_ context.Context, t models.TestTemplate) (models.TestTemplate, error) {
	old, ok := m.items[t.ID]
	if !ok || old.OwnerID == nil || *old.OwnerID != *t.OwnerID {
		return t, repository.ErrTestTemplateNotFound
	}
	t.Version = old.Version + 1
	t.CreatedAt = old.CreatedAt
	t.UpdatedAt = time.Now()
	m.items[t.ID] = t
	return t, nil
}
func (m *memoryTemplateRepo) Delete(_ context.Context, id, user string) error {
	t, ok := m.items[id]
	if !ok || t.OwnerID == nil || *t.OwnerID != user {
		return repository.ErrTestTemplateNotFound
	}
	delete(m.items, id)
	return nil
}

func TestTestTemplateServiceSanitizesCredentialsEnforcesOwnerAndVersions(t *testing.T) {
	ctx := context.Background()
	cfgSvc, cfgRepo := newTestConfigServiceForUnitTest(t)
	u1, u2 := uuid.NewString(), uuid.NewString()
	cfg, err := cfgSvc.Create(ctx, u1, models.TestConfigInput{Name: "login", URL: "https://api.example.com/login", Method: "POST", VirtualUsers: 5, DurationSeconds: 30, TimeoutSeconds: 10, Headers: map[string]string{"Authorization": "secret-header", "X-Password": "header-private"}, Auth: &models.TestAuthInput{Type: "bearer", Token: "very-secret-token"}, Body: "password=body-private"})
	if err != nil {
		t.Fatal(err)
	}
	repo := newMemoryTemplateRepo()
	svc := NewTestTemplateService(repo, cfgSvc)
	input := models.TestTemplateInput{Name: "Team Login", Description: "Safe starter", Category: "API", TestConfigID: cfg.ID}
	template, err := svc.Create(ctx, u1, input)
	if err != nil {
		t.Fatal(err)
	}
	serialized, _ := json.Marshal(template)
	for _, secret := range []string{"very-secret-token", "secret-header", "header-private", "body-private", cfg.URL, "********"} {
		if strings.Contains(string(serialized), secret) {
			t.Fatalf("template leaked sensitive source data %q", secret)
		}
	}
	if template.Configuration.Auth == nil || template.Configuration.Auth.Type != "none" || template.Configuration.URL != "" {
		t.Fatalf("unsafe template defaults: %+v", template.Configuration)
	}
	if template.Configuration.Body != "" {
		t.Fatal("user template retained its source request body")
	}
	if _, err := svc.Get(ctx, u2, template.ID); err != ErrForbiddenTemplate {
		t.Fatalf("cross-user read err=%v", err)
	}
	updatedInput := input
	updatedInput.Name = "Team Login v2"
	updated, err := svc.Update(ctx, u1, template.ID, updatedInput)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != template.Version+1 {
		t.Fatalf("version=%d want %d", updated.Version, template.Version+1)
	}
	jobSnapshot := models.TestJobConfigSnapshot{Name: template.Name, VirtualUsers: template.Configuration.VirtualUsers}
	if jobSnapshot.Name != "Team Login" {
		t.Fatal("unexpected prior job snapshot")
	}
	if updated.Name == jobSnapshot.Name {
		t.Fatal("template update did not change template metadata")
	}
	if err := svc.Delete(ctx, u2, template.ID); err != ErrForbiddenTemplate {
		t.Fatalf("cross-user delete err=%v", err)
	}
	_ = cfgRepo
}
