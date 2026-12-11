package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type authContextKey struct{}

// TokenAuthenticator validates a bearer token and returns the authenticated caller identity.
type TokenAuthenticator interface {
	AuthenticateToken(ctx context.Context, token string) (service.AuthIdentity, error)
}

// WithAuthIdentity attaches an AuthIdentity to ctx.
func WithAuthIdentity(ctx context.Context, identity service.AuthIdentity) context.Context {
	return context.WithValue(ctx, authContextKey{}, identity)
}

// AuthIdentityFromContext extracts the authenticated caller identity from ctx.
func AuthIdentityFromContext(ctx context.Context) (service.AuthIdentity, bool) {
	identity, ok := ctx.Value(authContextKey{}).(service.AuthIdentity)
	return identity, ok
}

// RequireAuth validates the Bearer JWT on incoming requests and injects user identity into context.
func RequireAuth(authenticator TokenAuthenticator) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if authenticator == nil {
				writeUnauthorized(w)
				return
			}

			token, ok := extractBearerToken(r.Header.Get("Authorization"))
			if !ok {
				writeUnauthorized(w)
				return
			}

			identity, err := authenticator.AuthenticateToken(r.Context(), token)
			if err != nil {
				writeUnauthorized(w)
				return
			}

			ctx := WithAuthIdentity(r.Context(), identity)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireScope restricts API tokens to the explicitly granted scope; JWT sessions remain unrestricted.
func RequireScope(scope string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			identity, ok := AuthIdentityFromContext(r.Context())
			if !ok {
				writeUnauthorized(w)
				return
			}
			if len(identity.Scopes) > 0 {
				for _, granted := range identity.Scopes {
					if granted == scope {
						next.ServeHTTP(w, r)
						return
					}
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "API token lacks required scope: " + scope})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireUserSession prevents CI tokens from managing other API credentials.
func RequireUserSession() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			identity, ok := AuthIdentityFromContext(r.Context())
			if !ok {
				writeUnauthorized(w)
				return
			}
			if identity.APIToken {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "API token management requires a user session"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func extractBearerToken(header string) (string, bool) {
	parts := strings.SplitN(strings.TrimSpace(header), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(parts[1])
	if token == "" {
		return "", false
	}
	return token, true
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
}
