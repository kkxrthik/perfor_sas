package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type stubAuthManager struct {
	registerFn func(ctx context.Context, name, email, password string) (service.AuthResult, error)
	loginFn    func(ctx context.Context, email, password string) (service.AuthResult, error)
	logoutFn   func(ctx context.Context, identity service.AuthIdentity) error
	meFn       func(ctx context.Context, userID string) (models.User, error)
}

func (s *stubAuthManager) Register(ctx context.Context, name, email, password string) (service.AuthResult, error) {
	return s.registerFn(ctx, name, email, password)
}

func (s *stubAuthManager) Login(ctx context.Context, email, password string) (service.AuthResult, error) {
	return s.loginFn(ctx, email, password)
}

func (s *stubAuthManager) Logout(ctx context.Context, identity service.AuthIdentity) error {
	return s.logoutFn(ctx, identity)
}

func (s *stubAuthManager) GetCurrentUser(ctx context.Context, userID string) (models.User, error) {
	return s.meFn(ctx, userID)
}

func TestAuthHandlerEndpoints(t *testing.T) {
	user := models.User{
		ID:           "user-1",
		Name:         "Alice",
		Email:        "alice@example.com",
		PasswordHash: "should-never-serialize",
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}

	mgr := &stubAuthManager{
		registerFn: func(_ context.Context, _, _, _ string) (service.AuthResult, error) {
			return service.AuthResult{Token: "jwt-token", ExpiresAt: time.Now().Add(time.Hour), User: user}, nil
		},
		loginFn: func(_ context.Context, _, _ string) (service.AuthResult, error) {
			return service.AuthResult{Token: "jwt-token", ExpiresAt: time.Now().Add(time.Hour), User: user}, nil
		},
		logoutFn: func(_ context.Context, _ service.AuthIdentity) error {
			return nil
		},
		meFn: func(_ context.Context, _ string) (models.User, error) {
			return user, nil
		},
	}

	h := NewAuthHandler(mgr)

	t.Run("register returns 201 and never leaks password hash", func(t *testing.T) {
		body := `{"name":"Alice","email":"alice@example.com","password":"Password123!"}`
		req := httptest.NewRequest(http.MethodPost, "/api/auth/register", bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		h.Register(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusCreated)
		}
		if strings.Contains(rec.Body.String(), "should-never-serialize") || strings.Contains(rec.Body.String(), "password_hash") {
			t.Fatalf("response exposed password hash: %s", rec.Body.String())
		}
	})

	t.Run("register duplicate email returns 409", func(t *testing.T) {
		mgr.registerFn = func(_ context.Context, _, _, _ string) (service.AuthResult, error) {
			return service.AuthResult{}, service.ErrDuplicateEmail
		}
		req := httptest.NewRequest(http.MethodPost, "/api/auth/register", bytes.NewBufferString(`{"name":"Alice","email":"alice@example.com","password":"Password123!"}`))
		rec := httptest.NewRecorder()
		h.Register(rec, req)

		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
		}
	})

	t.Run("login invalid credentials returns 401", func(t *testing.T) {
		mgr.loginFn = func(_ context.Context, _, _ string) (service.AuthResult, error) {
			return service.AuthResult{}, service.ErrInvalidCredentials
		}
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewBufferString(`{"email":"alice@example.com","password":"wrong"}`))
		rec := httptest.NewRecorder()
		h.Login(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("me without auth identity returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		rec := httptest.NewRecorder()
		h.Me(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("me with auth identity returns 200 user", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		ctx := middleware.WithAuthIdentity(req.Context(), service.AuthIdentity{UserID: "user-1", Email: "alice@example.com", TokenID: "jti-1"})
		rec := httptest.NewRecorder()
		h.Me(rec, req.WithContext(ctx))

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
		var resp map[string]models.User
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if resp["user"].Email != "alice@example.com" {
			t.Errorf("unexpected user in response: %+v", resp["user"])
		}
	})
}
