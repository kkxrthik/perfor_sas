package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
)

type memoryTestConfigRepo struct {
	mu    sync.RWMutex
	items map[string]models.TestConfiguration
}

func newMemoryTestConfigRepo() *memoryTestConfigRepo {
	return &memoryTestConfigRepo{items: make(map[string]models.TestConfiguration)}
}

func (m *memoryTestConfigRepo) Create(_ context.Context, cfg models.TestConfiguration) (models.TestConfiguration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	cfg.CreatedAt = now
	cfg.UpdatedAt = now
	m.items[cfg.ID] = cfg
	return cfg, nil
}

func (m *memoryTestConfigRepo) ListByUser(_ context.Context, userID string) ([]models.TestConfiguration, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make([]models.TestConfiguration, 0)
	for _, item := range m.items {
		if item.UserID == userID {
			res = append(res, item)
		}
	}
	return res, nil
}

func (m *memoryTestConfigRepo) GetByID(_ context.Context, id string) (models.TestConfiguration, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	item, ok := m.items[id]
	if !ok {
		return models.TestConfiguration{}, repository.ErrTestConfigNotFound
	}
	return item, nil
}

func (m *memoryTestConfigRepo) Update(_ context.Context, cfg models.TestConfiguration) (models.TestConfiguration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.items[cfg.ID]
	if !ok || existing.UserID != cfg.UserID {
		return models.TestConfiguration{}, repository.ErrTestConfigNotFound
	}
	cfg.CreatedAt = existing.CreatedAt
	cfg.UpdatedAt = time.Now().UTC()
	m.items[cfg.ID] = cfg
	return cfg, nil
}

func (m *memoryTestConfigRepo) Delete(_ context.Context, id, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	existing, ok := m.items[id]
	if !ok || existing.UserID != userID {
		return repository.ErrTestConfigNotFound
	}
	delete(m.items, id)
	return nil
}

func newTestConfigServiceForUnitTest(t *testing.T) (*TestConfigService, *memoryTestConfigRepo) {
	t.Helper()
	repo := newMemoryTestConfigRepo()
	resolver := &mockIPResolver{
		ips: map[string][]net.IPAddr{
			"test.k6.io":      {{IP: net.ParseIP("93.184.216.34")}},
			"api.example.com": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}
	validator := security.NewURLValidatorWithResolver(resolver, time.Second)
	cipher, err := security.NewSecretCipher("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewSecretCipher() error: %v", err)
	}
	limits := config.TestLimitsConfig{
		MaxVirtualUsers:          50,
		MaxTestDurationSeconds:   120,
		MaxRequestTimeoutSeconds: 30,
		MaxRequestSizeBytes:      2048,
	}
	return NewTestConfigService(repo, validator, cipher, limits), repo
}

func TestTestConfigServiceValidPreviewCreateAndSecretProtection(t *testing.T) {
	svc, repo := newTestConfigServiceForUnitTest(t)
	ctx := context.Background()
	userA := uuid.NewString()
	userB := uuid.NewString()

	// Exact example payload from specification
	exampleInput := models.TestConfigInput{
		URL:             "https://test.k6.io",
		Method:          "GET",
		VirtualUsers:    10,
		DurationSeconds: 30,
		TimeoutSeconds:  10,
	}

	preview, err := svc.Preview(ctx, exampleInput)
	if err != nil {
		t.Fatalf("Preview(exampleInput) unexpected error: %v", err)
	}
	if !preview.Valid || preview.Method != "GET" || preview.VirtualUsers != 10 || preview.Limits.MaxVirtualUsers != 50 {
		t.Fatalf("unexpected preview: %+v", preview)
	}

	// Authenticated POST payload with headers, bearer auth, and JSON body
	postInput := models.TestConfigInput{
		Name:            "Create Order Load Test",
		URL:             "https://api.example.com/v1/orders",
		Method:          "post",
		VirtualUsers:    25,
		DurationSeconds: 60,
		TimeoutSeconds:  10,
		Headers: map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer header-secret-token",
		},
		Auth: &models.TestAuthInput{
			Type:  "bearer",
			Token: "my-top-secret-bearer-token",
		},
		Body: `{"item":"sku-123","qty":2}`,
	}

	postPreview, err := svc.Preview(ctx, postInput)
	if err != nil {
		t.Fatalf("Preview(postInput) unexpected error: %v", err)
	}
	previewJSON, _ := json.Marshal(postPreview)
	if strings.Contains(string(previewJSON), "my-top-secret-bearer-token") || strings.Contains(string(previewJSON), "header-secret-token") {
		t.Fatalf("preview exposed sensitive credentials: %s", string(previewJSON))
	}
	if postPreview.Headers["Authorization"] != maskedSecretValue {
		t.Errorf("Authorization header in preview = %q, want masked", postPreview.Headers["Authorization"])
	}
	if !postPreview.Auth.HasSecret || postPreview.Auth.SecretMasked != maskedSecretValue {
		t.Errorf("unexpected auth preview: %+v", postPreview.Auth)
	}

	created, err := svc.Create(ctx, userA, postInput)
	if err != nil {
		t.Fatalf("Create(postInput) unexpected error: %v", err)
	}

	createdJSON, _ := json.Marshal(created)
	if strings.Contains(string(createdJSON), "my-top-secret-bearer-token") || strings.Contains(string(createdJSON), "header-secret-token") {
		t.Fatalf("created JSON response exposed secrets: %s", string(createdJSON))
	}

	stored := repo.items[created.ID]
	if stored.EncryptedSecrets == "" || strings.Contains(stored.EncryptedSecrets, "my-top-secret-bearer-token") {
		t.Fatalf("encrypted secrets not properly protected: %q", stored.EncryptedSecrets)
	}

	// Decrypt only for execution by owner
	decrypted, err := svc.DecryptSecretsForExecution(ctx, userA, created.ID)
	if err != nil {
		t.Fatalf("DecryptSecretsForExecution() error: %v", err)
	}
	if decrypted.Auth.Token != "my-top-secret-bearer-token" || decrypted.SensitiveHeaders["Authorization"] != "Bearer header-secret-token" {
		t.Errorf("decrypted secrets did not match original inputs")
	}

	// Ownership isolation for User B
	if _, err := svc.Get(ctx, userB, created.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Get(userB) = %v, want ErrForbidden", err)
	}
	if _, err := svc.DecryptSecretsForExecution(ctx, userB, created.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("DecryptSecretsForExecution(userB) = %v, want ErrForbidden", err)
	}
}

func TestTestConfigServiceInvalidConfigurations(t *testing.T) {
	svc, _ := newTestConfigServiceForUnitTest(t)
	ctx := context.Background()

	invalidCases := []struct {
		name  string
		input models.TestConfigInput
	}{
		{
			name: "invalid URL scheme",
			input: models.TestConfigInput{
				URL: "ftp://test.k6.io", Method: "GET", VirtualUsers: 5, DurationSeconds: 10, TimeoutSeconds: 5,
			},
		},
		{
			name: "SSRF loopback URL",
			input: models.TestConfigInput{
				URL: "http://127.0.0.1:8080/health", Method: "GET", VirtualUsers: 5, DurationSeconds: 10, TimeoutSeconds: 5,
			},
		},
		{
			name: "unsupported HTTP method",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "TRACE", VirtualUsers: 5, DurationSeconds: 10, TimeoutSeconds: 5,
			},
		},
		{
			name: "zero virtual users",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 0, DurationSeconds: 10, TimeoutSeconds: 5,
			},
		},
		{
			name: "exceeds max virtual users limit",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 51, DurationSeconds: 10, TimeoutSeconds: 5,
			},
		},
		{
			name: "exceeds max duration limit",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 10, DurationSeconds: 121, TimeoutSeconds: 5,
			},
		},
		{
			name: "exceeds max timeout limit",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 10, DurationSeconds: 30, TimeoutSeconds: 31,
			},
		},
		{
			name: "body not allowed on GET",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 10, DurationSeconds: 30, TimeoutSeconds: 5, Body: `{"x":1}`,
			},
		},
		{
			name: "body not allowed on DELETE",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "DELETE", VirtualUsers: 10, DurationSeconds: 30, TimeoutSeconds: 5, Body: `{"x":1}`,
			},
		},
		{
			name: "exceeds max request size limit",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "POST", VirtualUsers: 10, DurationSeconds: 30, TimeoutSeconds: 5, Body: strings.Repeat("a", 2049),
			},
		},
		{
			name: "restricted Host header",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 10, DurationSeconds: 30, TimeoutSeconds: 5,
				Headers: map[string]string{"Host": "internal.service"},
			},
		},
		{
			name: "header value CRLF injection",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 10, DurationSeconds: 30, TimeoutSeconds: 5,
				Headers: map[string]string{"X-Custom": "val\r\nInjected: true"},
			},
		},
		{
			name: "bearer auth missing token",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 10, DurationSeconds: 30, TimeoutSeconds: 5,
				Auth: &models.TestAuthInput{Type: "bearer"},
			},
		},
		{
			name: "api_key auth missing key",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 10, DurationSeconds: 30, TimeoutSeconds: 5,
				Auth: &models.TestAuthInput{Type: "api_key", HeaderName: "X-API-Key"},
			},
		},
		{
			name: "basic auth colon in username",
			input: models.TestConfigInput{
				URL: "https://test.k6.io", Method: "GET", VirtualUsers: 10, DurationSeconds: 30, TimeoutSeconds: 5,
				Auth: &models.TestAuthInput{Type: "basic", Username: "bad:user", Password: "secret"},
			},
		},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			var valErr *ValidationError
			if _, err := svc.Preview(ctx, tc.input); !errors.As(err, &valErr) {
				t.Fatalf("Preview() error = %v, want *ValidationError", err)
			}
		})
	}
}
