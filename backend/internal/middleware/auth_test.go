package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type stubAuthenticator struct {
	identity service.AuthIdentity
	err      error
}

func (s stubAuthenticator) AuthenticateToken(_ context.Context, token string) (service.AuthIdentity, error) {
	if s.err != nil {
		return service.AuthIdentity{}, s.err
	}
	if token == "valid-token" {
		return s.identity, nil
	}
	return service.AuthIdentity{}, service.ErrUnauthorized
}

func TestRequireAuth(t *testing.T) {
	expectedIdentity := service.AuthIdentity{
		UserID:    "user-123",
		Email:     "user@example.com",
		TokenID:   "jti-123",
		ExpiresAt: time.Now().Add(time.Hour),
	}

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, ok := AuthIdentityFromContext(r.Context())
		if !ok || identity.UserID != expectedIdentity.UserID {
			t.Fatalf("missing or wrong identity in context: %+v ok=%v", identity, ok)
		}
		w.WriteHeader(http.StatusOK)
	})

	mw := RequireAuth(stubAuthenticator{identity: expectedIdentity})(next)

	t.Run("rejects missing authorization header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("rejects non-bearer authorization header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		req.Header.Set("Authorization", "Basic abc123")
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("rejects invalid bearer token", func(t *testing.T) {
		badMW := RequireAuth(stubAuthenticator{err: errors.New("invalid")})(next)
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		req.Header.Set("Authorization", "Bearer bad-token")
		rec := httptest.NewRecorder()
		badMW.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
		}
	})

	t.Run("allows valid bearer token and populates identity", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		req.Header.Set("Authorization", "Bearer valid-token")
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
		}
	})
}

func TestRequireScopeAndUserSession(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	call := func(identity service.AuthIdentity, mw Middleware) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req = req.WithContext(WithAuthIdentity(req.Context(), identity))
		rec := httptest.NewRecorder()
		mw(next).ServeHTTP(rec, req)
		return rec
	}
	if got := call(service.AuthIdentity{APIToken: true, Scopes: []string{"tests:read"}}, RequireScope("tests:run")); got.Code != http.StatusForbidden {
		t.Fatalf("missing scope status=%d, want 403", got.Code)
	}
	if got := call(service.AuthIdentity{APIToken: true}, RequireScope("tests:run")); got.Code != http.StatusForbidden {
		t.Fatalf("empty API token scopes status=%d, want 403", got.Code)
	}
	if got := call(service.AuthIdentity{APIToken: true, Scopes: []string{"tests:read"}}, RequireScope("tests:read")); got.Code != http.StatusNoContent {
		t.Fatalf("granted scope status=%d, want 204", got.Code)
	}
	if got := call(service.AuthIdentity{APIToken: true}, RequireUserSession()); got.Code != http.StatusForbidden {
		t.Fatalf("API token management status=%d, want 403", got.Code)
	}
	if got := call(service.AuthIdentity{}, RequireUserSession()); got.Code != http.StatusNoContent {
		t.Fatalf("user session status=%d, want 204", got.Code)
	}
}
