package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

var ErrAPITokenNotFound = errors.New("api token not found")

const MaxActiveAPITokensPerUser = 10

type APITokenService struct {
	repo  repository.APITokenRepository
	users repository.UserRepository
	now   func() time.Time
}

func NewAPITokenService(repo repository.APITokenRepository, users repository.UserRepository) *APITokenService {
	return &APITokenService{repo: repo, users: users, now: time.Now}
}

func (s *APITokenService) Create(ctx context.Context, userID string, req models.CreateAPITokenRequest) (models.CreatedAPITokenResult, error) {
	if s.repo == nil {
		return models.CreatedAPITokenResult{}, ErrServiceUnavailable
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		return models.CreatedAPITokenResult{}, &ValidationError{Message: "token name must be between 1 and 100 characters"}
	}
	scopes := req.Scopes
	if len(scopes) == 0 {
		scopes = []string{models.ScopeTestsRun, models.ScopeTestsRead}
	}
	allowed := map[string]bool{models.ScopeTestsRun: true, models.ScopeTestsRead: true}
	seen := map[string]bool{}
	clean := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		scope = strings.TrimSpace(scope)
		if !allowed[scope] || seen[scope] {
			return models.CreatedAPITokenResult{}, &ValidationError{Message: "scopes must be unique values from tests:run and tests:read"}
		}
		seen[scope] = true
		clean = append(clean, scope)
	}
	var expires *time.Time
	if req.ExpiresInDays != nil {
		if *req.ExpiresInDays < 1 || *req.ExpiresInDays > 365 {
			return models.CreatedAPITokenResult{}, &ValidationError{Message: "expires_in_days must be between 1 and 365"}
		}
		t := s.now().UTC().Add(time.Duration(*req.ExpiresInDays) * 24 * time.Hour)
		expires = &t
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return models.CreatedAPITokenResult{}, fmt.Errorf("generate api token: %w", err)
	}
	secret := "pts_" + hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(secret))
	tok := models.APIToken{ID: uuid.NewString(), UserID: userID, Name: name, TokenPrefix: secret[:12], TokenHash: hex.EncodeToString(sum[:]), Scopes: clean, ExpiresAt: expires}
	created, err := s.repo.Create(ctx, tok, MaxActiveAPITokensPerUser)
	if errors.Is(err, repository.ErrAPITokenLimitExceeded) {
		return models.CreatedAPITokenResult{}, ErrAPITokenQuota
	}
	if err != nil {
		return models.CreatedAPITokenResult{}, err
	}
	return models.CreatedAPITokenResult{APIToken: created, Token: secret}, nil
}

var ErrAPITokenQuota = errors.New("active API token quota exceeded")

func (s *APITokenService) List(ctx context.Context, userID string) ([]models.APIToken, error) {
	if s.repo == nil {
		return nil, ErrServiceUnavailable
	}
	return s.repo.ListByUser(ctx, userID)
}
func (s *APITokenService) Revoke(ctx context.Context, userID, id string) (models.APIToken, error) {
	if s.repo == nil {
		return models.APIToken{}, ErrServiceUnavailable
	}
	tok, err := s.repo.RevokeByOwner(ctx, id, userID)
	if errors.Is(err, repository.ErrAPITokenNotFound) {
		return models.APIToken{}, ErrAPITokenNotFound
	}
	return tok, err
}

// APITokenAuthenticator supports CI tokens while preserving ordinary JWT authentication.
type APITokenAuthenticator struct {
	JWT interface {
		AuthenticateToken(context.Context, string) (AuthIdentity, error)
	}
	Repo  repository.APITokenRepository
	Users repository.UserRepository
	Now   func() time.Time
}

func (a APITokenAuthenticator) AuthenticateToken(ctx context.Context, raw string) (AuthIdentity, error) {
	if strings.HasPrefix(raw, "pts_") {
		if a.Repo == nil || a.Users == nil {
			return AuthIdentity{}, ErrUnauthorized
		}
		sum := sha256.Sum256([]byte(raw))
		tok, err := a.Repo.GetByHash(ctx, hex.EncodeToString(sum[:]))
		if err != nil {
			return AuthIdentity{}, ErrUnauthorized
		}
		now := time.Now
		if a.Now != nil {
			now = a.Now
		}
		if tok.RevokedAt != nil || (tok.ExpiresAt != nil && !tok.ExpiresAt.After(now())) {
			return AuthIdentity{}, ErrUnauthorized
		}
		if _, err := a.Users.GetByID(ctx, tok.UserID); err != nil {
			return AuthIdentity{}, ErrUnauthorized
		}
		_ = a.Repo.TouchLastUsed(ctx, tok.ID, now().UTC())
		return AuthIdentity{UserID: tok.UserID, TokenID: tok.ID, ExpiresAt: time.Time{}, Scopes: tok.Scopes, APIToken: true}, nil
	}
	if a.JWT == nil {
		return AuthIdentity{}, ErrUnauthorized
	}
	return a.JWT.AuthenticateToken(ctx, raw)
}
