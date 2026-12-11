package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

type memoryAPITokenRepo struct {
	byHash   map[string]models.APIToken
	lastUsed time.Time
}

func newMemoryAPITokenRepo() *memoryAPITokenRepo {
	return &memoryAPITokenRepo{byHash: map[string]models.APIToken{}}
}
func (r *memoryAPITokenRepo) Create(_ context.Context, t models.APIToken, _ int) (models.APIToken, error) {
	r.byHash[t.TokenHash] = t
	return t, nil
}
func (r *memoryAPITokenRepo) ListByUser(_ context.Context, user string) ([]models.APIToken, error) {
	out := []models.APIToken{}
	for _, v := range r.byHash {
		if v.UserID == user {
			out = append(out, v)
		}
	}
	return out, nil
}
func (r *memoryAPITokenRepo) GetByHash(_ context.Context, hash string) (models.APIToken, error) {
	v, ok := r.byHash[hash]
	if !ok {
		return models.APIToken{}, repository.ErrAPITokenNotFound
	}
	return v, nil
}
func (r *memoryAPITokenRepo) RevokeByOwner(_ context.Context, id, user string) (models.APIToken, error) {
	for hash, v := range r.byHash {
		if v.ID == id && v.UserID == user {
			n := time.Now().UTC()
			v.RevokedAt = &n
			r.byHash[hash] = v
			return v, nil
		}
	}
	return models.APIToken{}, repository.ErrAPITokenNotFound
}
func (r *memoryAPITokenRepo) TouchLastUsed(_ context.Context, _ string, used time.Time) error {
	r.lastUsed = used
	return nil
}

type apiTokenUserRepo struct {
	id  string
	err error
}

func (r apiTokenUserRepo) Create(context.Context, models.User) (models.User, error) {
	return models.User{}, nil
}
func (r apiTokenUserRepo) GetByEmail(context.Context, string) (models.User, error) {
	return models.User{}, repository.ErrUserNotFound
}
func (r apiTokenUserRepo) GetByID(_ context.Context, id string) (models.User, error) {
	if r.err != nil {
		return models.User{}, r.err
	}
	if id != r.id {
		return models.User{}, repository.ErrUserNotFound
	}
	return models.User{ID: id}, nil
}
func (r apiTokenUserRepo) RevokeToken(context.Context, string, string, time.Time) error { return nil }
func (r apiTokenUserRepo) IsTokenRevoked(context.Context, string) (bool, error)         { return false, nil }

func TestAPITokenLifecycleAndAuthentication(t *testing.T) {
	ctx := context.Background()
	userID := "user-ci"
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	repo := newMemoryAPITokenRepo()
	users := apiTokenUserRepo{id: userID}
	svc := NewAPITokenService(repo, users)
	svc.now = func() time.Time { return now }
	days := 90
	created, err := svc.Create(ctx, userID, models.CreateAPITokenRequest{Name: "gha", Scopes: []string{models.ScopeTestsRun, models.ScopeTestsRead}, ExpiresInDays: &days})
	if err != nil {
		t.Fatalf("Create() error: %v", err)
	}
	if len(created.Token) != 68 || created.APIToken.ExpiresAt == nil || !created.APIToken.ExpiresAt.Equal(now.Add(90*24*time.Hour)) {
		t.Fatalf("unexpected created token metadata: %+v", created.APIToken)
	}
	encoded, _ := json.Marshal(created.APIToken)
	if string(encoded) == "" || containsToken(string(encoded), created.Token) || containsToken(fmt.Sprintf("%v %#v", created, created), created.Token) {
		t.Fatal("API token leaked into metadata or formatted output")
	}

	hash := sha256.Sum256([]byte(created.Token))
	stored, ok := repo.byHash[hex.EncodeToString(hash[:])]
	if !ok || stored.TokenHash == created.Token {
		t.Fatal("plaintext API token was not stored as a hash")
	}
	auth := APITokenAuthenticator{Repo: repo, Users: users, Now: func() time.Time { return now }}
	identity, err := auth.AuthenticateToken(ctx, created.Token)
	if err != nil {
		t.Fatalf("AuthenticateToken(valid) error: %v", err)
	}
	if identity.UserID != userID || !identity.APIToken || len(identity.Scopes) != 2 || repo.lastUsed.IsZero() {
		t.Fatalf("unexpected authenticated identity: %+v", identity)
	}
	if _, err := auth.AuthenticateToken(ctx, "pts_"+string(make([]byte, 64))); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("invalid token error=%v, want ErrUnauthorized", err)
	}

	if _, err := svc.Revoke(ctx, userID, stored.ID); err != nil {
		t.Fatalf("Revoke() error: %v", err)
	}
	if _, err := auth.AuthenticateToken(ctx, created.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked token error=%v, want ErrUnauthorized", err)
	}

	stored.RevokedAt = nil
	expired := now
	stored.ExpiresAt = &expired
	repo.byHash[stored.TokenHash] = stored
	if _, err := auth.AuthenticateToken(ctx, created.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expired token error=%v, want ErrUnauthorized", err)
	}
}

func TestAPITokenCreateRejectsInvalidScopesAndLifetime(t *testing.T) {
	svc := NewAPITokenService(newMemoryAPITokenRepo(), nil)
	days := 366
	if _, err := svc.Create(context.Background(), "u", models.CreateAPITokenRequest{Name: "ci", Scopes: []string{"admin"}}); err == nil {
		t.Fatal("expected invalid scope rejection")
	}
	if _, err := svc.Create(context.Background(), "u", models.CreateAPITokenRequest{Name: "ci", ExpiresInDays: &days}); err == nil {
		t.Fatal("expected excessive lifetime rejection")
	}
}

func containsToken(text, token string) bool { return strings.Contains(text, token) }
