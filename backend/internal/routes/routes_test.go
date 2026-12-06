package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type stubDBPinger struct {
	err error
}

func (s stubDBPinger) Ping(context.Context) error {
	return s.err
}

type inMemoryUserRepo struct {
	mu      sync.RWMutex
	byID    map[string]models.User
	byEmail map[string]models.User
	revoked map[string]time.Time
}

func newInMemoryUserRepo() *inMemoryUserRepo {
	return &inMemoryUserRepo{
		byID:    make(map[string]models.User),
		byEmail: make(map[string]models.User),
		revoked: make(map[string]time.Time),
	}
}

func (m *inMemoryUserRepo) Create(_ context.Context, user models.User) (models.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.byEmail[user.Email]; exists {
		return models.User{}, repository.ErrEmailAlreadyExists
	}
	now := time.Now().UTC()
	user.CreatedAt = now
	user.UpdatedAt = now
	m.byID[user.ID] = user
	m.byEmail[user.Email] = user
	return user, nil
}

func (m *inMemoryUserRepo) GetByEmail(_ context.Context, email string) (models.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byEmail[email]
	if !ok {
		return models.User{}, repository.ErrUserNotFound
	}
	return u, nil
}

func (m *inMemoryUserRepo) GetByID(_ context.Context, id string) (models.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byID[id]
	if !ok {
		return models.User{}, repository.ErrUserNotFound
	}
	return u, nil
}

func (m *inMemoryUserRepo) RevokeToken(_ context.Context, jti, _ string, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked[jti] = expiresAt
	return nil
}

func (m *inMemoryUserRepo) IsTokenRevoked(_ context.Context, jti string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.revoked[jti]
	return ok, nil
}

func TestRouterHealthAndMiddleware(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)
	fixedTime := time.Date(2026, 12, 6, 10, 30, 0, 0, time.UTC)

	svc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, func() time.Time {
		return fixedTime
	})
	healthHandler := handlers.NewHealthHandler(svc)
	readyHandler := handlers.NewReadyHandler(svc)
	cfg := config.Config{
		ServiceName:        "pertaas-backend",
		CORSAllowedOrigins: []string{"http://localhost:5173"},
	}

	router := NewRouter(healthHandler, readyHandler, cfg, logger)

	t.Run("GET /health returns 200 and CORS headers", func(t *testing.T) {
		logBuf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Header.Set("Origin", "http://localhost:5173")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
			t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "http://localhost:5173")
		}

		var body service.HealthReport
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode body: %v", err)
		}
		if body.Status != "ok" || body.Service != "pertaas-backend" || !body.Timestamp.Equal(fixedTime) {
			t.Errorf("unexpected health payload: %+v", body)
		}
		if !strings.Contains(logBuf.String(), "GET /health status=200") {
			t.Errorf("expected request log entry, got %q", logBuf.String())
		}
	})

	t.Run("GET /health/ready returns 200 when database is up", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
		}
		var body service.ReadinessReport
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode body: %v", err)
		}
		if body.Status != "ready" || body.Database != "up" {
			t.Errorf("unexpected readiness payload: %+v", body)
		}
	})

	t.Run("GET /health/ready returns 503 when database is down", func(t *testing.T) {
		downSvc := service.NewHealthServiceWithDeps(
			"pertaas-backend",
			stubDBPinger{err: errors.New("dial refused")},
			func() time.Time { return fixedTime },
		)
		downRouter := NewRouter(handlers.NewHealthHandler(downSvc), handlers.NewReadyHandler(downSvc), cfg, logger)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		downRouter.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}
	})

	t.Run("OPTIONS /health succeeds for allowed origin", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodOptions, "/health", nil)
		req.Header.Set("Origin", "http://localhost:5173")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusNoContent)
		}
	})

	t.Run("POST /health returns 405 Method Not Allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/health", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
		}
	})

	t.Run("unknown route returns 404 Not Found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/unknown", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusNotFound)
		}
	})
}

func TestRouterAuthFlow(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)

	healthSvc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, nil)
	authSvc, err := service.NewAuthService(newInMemoryUserRepo(), config.AuthConfig{
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		JWTExpiry:  time.Hour,
		JWTIssuer:  "pertaas-test",
		BcryptCost: bcrypt.MinCost,
	})
	if err != nil {
		t.Fatalf("NewAuthService() unexpected error: %v", err)
	}

	router := NewRouterWithAuth(
		handlers.NewHealthHandler(healthSvc),
		handlers.NewReadyHandler(healthSvc),
		handlers.NewAuthHandler(authSvc),
		authSvc,
		config.Config{
			ServiceName:        "pertaas-backend",
			CORSAllowedOrigins: []string{"http://localhost:5173"},
		},
		logger,
	)

	// Protected routes without token fail with 401
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/auth/me"},
		{http.MethodPost, "/api/auth/logout"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d, want %d", tc.method, tc.path, rec.Code, http.StatusUnauthorized)
		}
	}

	// Register User A
	regRec := httptest.NewRecorder()
	router.ServeHTTP(regRec, httptest.NewRequest(
		http.MethodPost,
		"/api/auth/register",
		bytes.NewBufferString(`{"name":"User A","email":"usera@example.com","password":"Password123!"}`),
	))
	if regRec.Code != http.StatusCreated {
		t.Fatalf("register User A status = %d, want %d (%s)", regRec.Code, http.StatusCreated, regRec.Body.String())
	}

	// Duplicate registration returns 409
	dupRec := httptest.NewRecorder()
	router.ServeHTTP(dupRec, httptest.NewRequest(
		http.MethodPost,
		"/api/auth/register",
		bytes.NewBufferString(`{"name":"User A Dup","email":"usera@example.com","password":"Password123!"}`),
	))
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("duplicate register status = %d, want %d", dupRec.Code, http.StatusConflict)
	}

	// Register User B
	regBRec := httptest.NewRecorder()
	router.ServeHTTP(regBRec, httptest.NewRequest(
		http.MethodPost,
		"/api/auth/register",
		bytes.NewBufferString(`{"name":"User B","email":"userb@example.com","password":"Password123!"}`),
	))
	if regBRec.Code != http.StatusCreated {
		t.Fatalf("register User B status = %d, want %d", regBRec.Code, http.StatusCreated)
	}

	// Login User A
	loginRec := httptest.NewRecorder()
	router.ServeHTTP(loginRec, httptest.NewRequest(
		http.MethodPost,
		"/api/auth/login",
		bytes.NewBufferString(`{"email":"usera@example.com","password":"Password123!"}`),
	))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d, want %d", loginRec.Code, http.StatusOK)
	}
	var loginPayload service.AuthResult
	if err := json.NewDecoder(loginRec.Body).Decode(&loginPayload); err != nil {
		t.Fatalf("decode login payload failed: %v", err)
	}

	// GET /api/auth/me returns only User A
	meReq := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+loginPayload.Token)
	meRec := httptest.NewRecorder()
	router.ServeHTTP(meRec, meReq)
	if meRec.Code != http.StatusOK {
		t.Fatalf("GET /api/auth/me status = %d, want %d", meRec.Code, http.StatusOK)
	}
	var mePayload map[string]models.User
	if err := json.NewDecoder(meRec.Body).Decode(&mePayload); err != nil {
		t.Fatalf("decode me payload failed: %v", err)
	}
	if mePayload["user"].Email != "usera@example.com" {
		t.Errorf("GET /api/auth/me returned %q, want usera@example.com", mePayload["user"].Email)
	}

	// Logout invalidates token
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+loginPayload.Token)
	logoutRec := httptest.NewRecorder()
	router.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("POST /api/auth/logout status = %d, want %d", logoutRec.Code, http.StatusOK)
	}

	// Token no longer works after logout
	meAfterLogout := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	meAfterLogout.Header.Set("Authorization", "Bearer "+loginPayload.Token)
	meAfterLogoutRec := httptest.NewRecorder()
	router.ServeHTTP(meAfterLogoutRec, meAfterLogout)
	if meAfterLogoutRec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/auth/me after logout = %d, want %d", meAfterLogoutRec.Code, http.StatusUnauthorized)
	}
}
