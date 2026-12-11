package service

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
)

var (
	// ErrInvalidCredentials indicates a failed email/password login attempt.
	ErrInvalidCredentials = errors.New("invalid email or password")
	// ErrUnauthorized indicates a missing, malformed, expired, or revoked token.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrDuplicateEmail indicates an attempt to register with an already-used email.
	ErrDuplicateEmail = errors.New("email is already registered")
	// ErrAuthUnavailable indicates auth dependencies (e.g. database) are not available.
	ErrAuthUnavailable = errors.New("authentication service unavailable")
)

// ValidationError describes client input validation errors.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}

// AuthIdentity represents the authenticated caller extracted from a verified JWT.
type AuthIdentity struct {
	UserID    string
	Email     string
	TokenID   string
	ExpiresAt time.Time
	Scopes    []string
	APIToken  bool
}

// AuthResult holds a newly issued JWT and sanitized user details.
type AuthResult struct {
	Token     string      `json:"token"`
	ExpiresAt time.Time   `json:"expires_at"`
	User      models.User `json:"user"`
}

type authClaims struct {
	Email string `json:"email"`
	jwt.RegisteredClaims
}

// dummyBcryptHash mitigates user enumeration timing differences when an email does not exist.
var dummyBcryptHash = []byte("$2a$10$7EqJtq98hPqEX7fNZaFWoOhi5E0D7hF3V9f0p2r6N6e7w6u4v1J6W")

// AuthService encapsulates registration, login, JWT verification, and logout revocation.
type AuthService struct {
	repo       repository.UserRepository
	jwtSecret  []byte
	jwtExpiry  time.Duration
	issuer     string
	bcryptCost int
	now        func() time.Time
}

// NewAuthService creates an AuthService from AuthConfig and a UserRepository.
func NewAuthService(repo repository.UserRepository, cfg config.AuthConfig) (*AuthService, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	cost := cfg.BcryptCost
	if cost == 0 {
		cost = bcrypt.DefaultCost
	}
	issuer := cfg.JWTIssuer
	if issuer == "" {
		issuer = "pertaas"
	}

	return &AuthService{
		repo:       repo,
		jwtSecret:  []byte(cfg.JWTSecret),
		jwtExpiry:  cfg.JWTExpiry,
		issuer:     issuer,
		bcryptCost: cost,
		now:        time.Now,
	}, nil
}

// Register validates input, hashes the password with bcrypt, stores the user, and returns a signed JWT.
func (s *AuthService) Register(ctx context.Context, name, email, password string) (AuthResult, error) {
	if s.repo == nil {
		return AuthResult{}, ErrAuthUnavailable
	}

	cleanName := strings.TrimSpace(name)
	if utf8.RuneCountInString(cleanName) < 2 || utf8.RuneCountInString(cleanName) > 100 {
		return AuthResult{}, &ValidationError{Message: "name must be between 2 and 100 characters"}
	}

	cleanEmail, err := normalizeAndValidateEmail(email)
	if err != nil {
		return AuthResult{}, err
	}

	if err := validatePassword(password); err != nil {
		return AuthResult{}, err
	}

	if _, err := s.repo.GetByEmail(ctx, cleanEmail); err == nil {
		return AuthResult{}, ErrDuplicateEmail
	} else if !errors.Is(err, repository.ErrUserNotFound) {
		return AuthResult{}, fmt.Errorf("check existing user: %w", err)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.bcryptCost)
	if err != nil {
		return AuthResult{}, fmt.Errorf("hash password: %w", err)
	}

	user := models.User{
		ID:           uuid.NewString(),
		Name:         cleanName,
		Email:        cleanEmail,
		PasswordHash: string(hash),
	}

	created, err := s.repo.Create(ctx, user)
	if err != nil {
		if errors.Is(err, repository.ErrEmailAlreadyExists) {
			return AuthResult{}, ErrDuplicateEmail
		}
		return AuthResult{}, err
	}

	return s.issueAuthResult(created)
}

// Login verifies email and password and issues a signed JWT.
func (s *AuthService) Login(ctx context.Context, email, password string) (AuthResult, error) {
	if s.repo == nil {
		return AuthResult{}, ErrAuthUnavailable
	}

	cleanEmail, err := normalizeAndValidateEmail(email)
	if err != nil {
		return AuthResult{}, err
	}
	if strings.TrimSpace(password) == "" {
		return AuthResult{}, &ValidationError{Message: "password is required"}
	}

	user, err := s.repo.GetByEmail(ctx, cleanEmail)
	if err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			_ = bcrypt.CompareHashAndPassword(dummyBcryptHash, []byte(password))
			return AuthResult{}, ErrInvalidCredentials
		}
		return AuthResult{}, fmt.Errorf("lookup user: %w", err)
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return AuthResult{}, ErrInvalidCredentials
	}

	return s.issueAuthResult(user)
}

// AuthenticateToken validates a JWT, checks revocation status, and confirms user existence.
func (s *AuthService) AuthenticateToken(ctx context.Context, tokenString string) (AuthIdentity, error) {
	if s.repo == nil {
		return AuthIdentity{}, ErrAuthUnavailable
	}
	if strings.TrimSpace(tokenString) == "" {
		return AuthIdentity{}, ErrUnauthorized
	}

	claims := &authClaims{}
	token, err := jwt.ParseWithClaims(
		tokenString,
		claims,
		func(t *jwt.Token) (any, error) {
			if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
				return nil, fmt.Errorf("unexpected signing method: %s", t.Method.Alg())
			}
			return s.jwtSecret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(s.issuer),
		jwt.WithTimeFunc(s.now),
	)
	if err != nil || !token.Valid {
		return AuthIdentity{}, ErrUnauthorized
	}

	if claims.Subject == "" || claims.ID == "" || claims.ExpiresAt == nil {
		return AuthIdentity{}, ErrUnauthorized
	}

	revoked, err := s.repo.IsTokenRevoked(ctx, claims.ID)
	if err != nil {
		return AuthIdentity{}, fmt.Errorf("verify token revocation: %w", err)
	}
	if revoked {
		return AuthIdentity{}, ErrUnauthorized
	}

	user, err := s.repo.GetByID(ctx, claims.Subject)
	if err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			return AuthIdentity{}, ErrUnauthorized
		}
		return AuthIdentity{}, fmt.Errorf("verify token user: %w", err)
	}

	return AuthIdentity{
		UserID:    user.ID,
		Email:     user.Email,
		TokenID:   claims.ID,
		ExpiresAt: claims.ExpiresAt.Time.UTC(),
	}, nil
}

// Logout revokes the authenticated caller's token so it cannot be reused.
func (s *AuthService) Logout(ctx context.Context, identity AuthIdentity) error {
	if s.repo == nil {
		return ErrAuthUnavailable
	}
	if identity.TokenID == "" || identity.UserID == "" {
		return ErrUnauthorized
	}
	return s.repo.RevokeToken(ctx, identity.TokenID, identity.UserID, identity.ExpiresAt)
}

// GetCurrentUser loads the authenticated user's profile without exposing password hashes.
func (s *AuthService) GetCurrentUser(ctx context.Context, userID string) (models.User, error) {
	if s.repo == nil {
		return models.User{}, ErrAuthUnavailable
	}
	if strings.TrimSpace(userID) == "" {
		return models.User{}, ErrUnauthorized
	}

	user, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		if errors.Is(err, repository.ErrUserNotFound) {
			return models.User{}, ErrUnauthorized
		}
		return models.User{}, err
	}
	user.PasswordHash = ""
	return user, nil
}

func (s *AuthService) issueAuthResult(user models.User) (AuthResult, error) {
	now := s.now().UTC()
	expiresAt := now.Add(s.jwtExpiry)
	jti := uuid.NewString()

	claims := authClaims{
		Email: user.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    s.issuer,
			Subject:   user.ID,
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(s.jwtSecret)
	if err != nil {
		return AuthResult{}, fmt.Errorf("sign jwt: %w", err)
	}

	user.PasswordHash = ""
	return AuthResult{
		Token:     signed,
		ExpiresAt: expiresAt,
		User:      user,
	}, nil
}

func normalizeAndValidateEmail(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return "", &ValidationError{Message: "email is required"}
	}
	if len(clean) > 254 {
		return "", &ValidationError{Message: "email must not exceed 254 characters"}
	}

	addr, err := mail.ParseAddress(clean)
	if err != nil || addr.Address != clean {
		return "", &ValidationError{Message: "invalid email address"}
	}

	at := strings.LastIndex(clean, "@")
	if at <= 0 || at >= len(clean)-1 {
		return "", &ValidationError{Message: "invalid email address"}
	}
	domain := clean[at+1:]
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", &ValidationError{Message: "invalid email domain"}
	}

	return clean, nil
}

func validatePassword(password string) error {
	if len(password) < 8 {
		return &ValidationError{Message: "password must be at least 8 characters"}
	}
	if len([]byte(password)) > 72 {
		return &ValidationError{Message: "password must not exceed 72 bytes"}
	}
	return nil
}
