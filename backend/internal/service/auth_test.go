package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

type memoryUserRepo struct {
	mu      sync.RWMutex
	byID    map[string]models.User
	byEmail map[string]models.User
	revoked map[string]time.Time
}

func newMemoryUserRepo() *memoryUserRepo {
	return &memoryUserRepo{
		byID:    make(map[string]models.User),
		byEmail: make(map[string]models.User),
		revoked: make(map[string]time.Time),
	}
}

func (m *memoryUserRepo) Create(_ context.Context, user models.User) (models.User, error) {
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

func (m *memoryUserRepo) GetByEmail(_ context.Context, email string) (models.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byEmail[email]
	if !ok {
		return models.User{}, repository.ErrUserNotFound
	}
	return u, nil
}

func (m *memoryUserRepo) GetByID(_ context.Context, id string) (models.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.byID[id]
	if !ok {
		return models.User{}, repository.ErrUserNotFound
	}
	return u, nil
}

func (m *memoryUserRepo) RevokeToken(_ context.Context, jti, _ string, expiresAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked[jti] = expiresAt
	return nil
}

func (m *memoryUserRepo) IsTokenRevoked(_ context.Context, jti string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.revoked[jti]
	return ok, nil
}

func testAuthConfig() config.AuthConfig {
	return config.AuthConfig{
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		JWTExpiry:  time.Hour,
		JWTIssuer:  "pertaas-test",
		BcryptCost: bcrypt.MinCost,
	}
}

func TestAuthServiceRegisterLoginAndRevoke(t *testing.T) {
	repo := newMemoryUserRepo()
	svc, err := NewAuthService(repo, testAuthConfig())
	if err != nil {
		t.Fatalf("NewAuthService() unexpected error: %v", err)
	}

	ctx := context.Background()

	// Register user
	regResult, err := svc.Register(ctx, "Alice Tester", "Alice@Example.COM ", "StrongPass123!")
	if err != nil {
		t.Fatalf("Register() unexpected error: %v", err)
	}
	if regResult.Token == "" {
		t.Fatal("expected non-empty JWT on registration")
	}
	if regResult.User.Email != "alice@example.com" {
		t.Errorf("Email = %q, want %q", regResult.User.Email, "alice@example.com")
	}
	if regResult.User.PasswordHash != "" {
		t.Fatal("PasswordHash must not be populated in returned AuthResult")
	}

	// Verify stored password is a bcrypt hash, not plaintext
	stored, err := repo.GetByEmail(ctx, "alice@example.com")
	if err != nil {
		t.Fatalf("GetByEmail() unexpected error: %v", err)
	}
	if stored.PasswordHash == "StrongPass123!" || !strings.HasPrefix(stored.PasswordHash, "$2") {
		t.Fatalf("stored PasswordHash is not a bcrypt hash: %q", stored.PasswordHash)
	}

	// Duplicate email registration (different casing)
	if _, err := svc.Register(ctx, "Alice Two", "alice@example.com", "AnotherPass123!"); !errors.Is(err, ErrDuplicateEmail) {
		t.Fatalf("duplicate Register() error = %v, want ErrDuplicateEmail", err)
	}

	// Invalid login password
	if _, err := svc.Login(ctx, "alice@example.com", "WrongPassword"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() wrong password error = %v, want ErrInvalidCredentials", err)
	}

	// Unknown email login
	if _, err := svc.Login(ctx, "unknown@example.com", "StrongPass123!"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() unknown email error = %v, want ErrInvalidCredentials", err)
	}

	// Valid login
	loginResult, err := svc.Login(ctx, "ALICE@example.com", "StrongPass123!")
	if err != nil {
		t.Fatalf("Login() unexpected error: %v", err)
	}
	if loginResult.Token == "" || loginResult.User.PasswordHash != "" {
		t.Fatalf("unexpected login result: %+v", loginResult)
	}

	// Authenticate token
	identity, err := svc.AuthenticateToken(ctx, loginResult.Token)
	if err != nil {
		t.Fatalf("AuthenticateToken() unexpected error: %v", err)
	}
	if identity.UserID != regResult.User.ID || identity.Email != "alice@example.com" {
		t.Errorf("unexpected identity: %+v", identity)
	}

	// Logout revokes token
	if err := svc.Logout(ctx, identity); err != nil {
		t.Fatalf("Logout() unexpected error: %v", err)
	}
	if _, err := svc.AuthenticateToken(ctx, loginResult.Token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("AuthenticateToken() after Logout error = %v, want ErrUnauthorized", err)
	}
}

func TestAuthServiceValidation(t *testing.T) {
	svc, err := NewAuthService(newMemoryUserRepo(), testAuthConfig())
	if err != nil {
		t.Fatalf("NewAuthService() unexpected error: %v", err)
	}

	cases := []struct {
		name     string
		userName string
		email    string
		password string
	}{
		{"short name", "A", "a@example.com", "StrongPass123!"},
		{"invalid email", "Alice", "not-an-email", "StrongPass123!"},
		{"invalid domain", "Alice", "alice@localhost", "StrongPass123!"},
		{"short password", "Alice", "alice@example.com", "short"},
		{"oversized password", "Alice", "alice@example.com", strings.Repeat("a", 73)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Register(context.Background(), tc.userName, tc.email, tc.password)
			var valErr *ValidationError
			if !errors.As(err, &valErr) {
				t.Fatalf("Register() error = %v, want *ValidationError", err)
			}
		})
	}
}
