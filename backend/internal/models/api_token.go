package models

import (
	"fmt"
	"time"
)

const (
	ScopeTestsRun    = "tests:run"
	ScopeTestsRead   = "tests:read"
	ScopeConfigsRead = "configs:read"
)

// APIToken represents stored metadata for a revocable CI/CD API token without the secret value.
type APIToken struct {
	ID          string     `json:"id"`
	UserID      string     `json:"user_id"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"token_prefix"`
	TokenHash   string     `json:"-"`
	Scopes      []string   `json:"scopes"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// String redacts token hash details.
func (t APIToken) String() string {
	return fmt.Sprintf("APIToken{ID:%s Name:%s Prefix:%s Scopes:%v}", t.ID, t.Name, t.TokenPrefix, t.Scopes)
}

// CreateAPITokenRequest configures a new revocable API token for CI integrations.
type CreateAPITokenRequest struct {
	Name          string   `json:"name"`
	Scopes        []string `json:"scopes,omitempty"`
	ExpiresInDays *int     `json:"expires_in_days,omitempty"`
}

// CreatedAPITokenResult returns the newly minted plaintext token once alongside its persisted metadata.
// String/GoString redact the plaintext token to prevent accidental log exposure.
type CreatedAPITokenResult struct {
	APIToken APIToken `json:"api_token"`
	Token    string   `json:"token"`
}

// String redacts the raw API token value.
func (r CreatedAPITokenResult) String() string {
	return fmt.Sprintf("CreatedAPITokenResult{APIToken:%s Token:[REDACTED]}", r.APIToken.String())
}

// GoString implements fmt.GoStringer to ensure %#v never leaks the raw API token.
func (r CreatedAPITokenResult) GoString() string {
	return r.String()
}
