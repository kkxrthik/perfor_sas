package models

import (
	"fmt"
	"time"
)

// TestAuthInput captures authentication credentials for a performance test target.
// Its String/GoString methods redact secrets so credentials are never printed in logs.
type TestAuthInput struct {
	Type       string `json:"type"`
	Token      string `json:"token,omitempty"`
	HeaderName string `json:"header_name,omitempty"`
	APIKey     string `json:"api_key,omitempty"`
	Username   string `json:"username,omitempty"`
	Password   string `json:"password,omitempty"`
}

// String redacts sensitive authentication secrets.
func (a TestAuthInput) String() string {
	return fmt.Sprintf("TestAuthInput{Type:%s HeaderName:%s Username:%s Secrets:[REDACTED]}", a.Type, a.HeaderName, a.Username)
}

// GoString implements fmt.GoStringer to ensure %#v never leaks secrets.
func (a TestAuthInput) GoString() string {
	return a.String()
}

// TestAuthPreview is the non-sensitive representation of target auth returned by APIs.
type TestAuthPreview struct {
	Type         string `json:"type"`
	HeaderName   string `json:"header_name,omitempty"`
	Username     string `json:"username,omitempty"`
	HasSecret    bool   `json:"has_secret"`
	SecretMasked string `json:"secret_masked,omitempty"`
}

// PerformanceThresholds defines developer-configured pass/fail SLA criteria for a test run.
// MaxErrorRate is specified as a percentage between 0 and 100 (for example, 1 means 1%).
type PerformanceThresholds struct {
	P95LatencyMs         *float64 `json:"p95_latency_ms,omitempty"`
	P99LatencyMs         *float64 `json:"p99_latency_ms,omitempty"`
	MaxErrorRate         *float64 `json:"max_error_rate,omitempty"`
	MinRequestsPerSecond *float64 `json:"min_requests_per_second,omitempty"`
}

// HasAny reports whether at least one threshold condition is set.
func (t *PerformanceThresholds) HasAny() bool {
	if t == nil {
		return false
	}
	return t.P95LatencyMs != nil || t.P99LatencyMs != nil || t.MaxErrorRate != nil || t.MinRequestsPerSecond != nil
}

// TestConfigInput defines the payload accepted to preview, create, or update a test configuration.
type TestConfigInput struct {
	Name            string                 `json:"name,omitempty"`
	URL             string                 `json:"url"`
	Method          string                 `json:"method"`
	VirtualUsers    int                    `json:"virtual_users"`
	DurationSeconds int                    `json:"duration_seconds"`
	TimeoutSeconds  int                    `json:"timeout_seconds"`
	Headers         map[string]string      `json:"headers,omitempty"`
	Auth            *TestAuthInput         `json:"auth,omitempty"`
	Body            string                 `json:"body,omitempty"`
	Thresholds      *PerformanceThresholds `json:"thresholds,omitempty"`
}

// TestConfiguration represents a validated, persisted test configuration with secrets redacted.
type TestConfiguration struct {
	ID               string                 `json:"id"`
	UserID           string                 `json:"user_id"`
	Name             string                 `json:"name"`
	URL              string                 `json:"url"`
	Method           string                 `json:"method"`
	VirtualUsers     int                    `json:"virtual_users"`
	DurationSeconds  int                    `json:"duration_seconds"`
	TimeoutSeconds   int                    `json:"timeout_seconds"`
	Headers          map[string]string      `json:"headers"`
	Auth             TestAuthPreview        `json:"auth"`
	Body             string                 `json:"body,omitempty"`
	Thresholds       *PerformanceThresholds `json:"thresholds,omitempty"`
	EncryptedSecrets string                 `json:"-"`
	CreatedAt        time.Time              `json:"created_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

// TestPlatformLimits describes server-enforced ceiling limits exposed in previews.
type TestPlatformLimits struct {
	MaxVirtualUsers          int `json:"max_virtual_users"`
	MaxTestDurationSeconds   int `json:"max_test_duration_seconds"`
	MaxRequestTimeoutSeconds int `json:"max_request_timeout_seconds"`
	MaxRequestSizeBytes      int `json:"max_request_size_bytes"`
}

// TestConfigurationPreview represents a validated, redacted pre-submission summary.
type TestConfigurationPreview struct {
	Valid            bool                   `json:"valid"`
	Name             string                 `json:"name"`
	URL              string                 `json:"url"`
	Method           string                 `json:"method"`
	VirtualUsers     int                    `json:"virtual_users"`
	DurationSeconds  int                    `json:"duration_seconds"`
	TimeoutSeconds   int                    `json:"timeout_seconds"`
	Headers          map[string]string      `json:"headers"`
	Auth             TestAuthPreview        `json:"auth"`
	HasBody          bool                   `json:"has_body"`
	BodySizeBytes    int                    `json:"body_size_bytes"`
	RequestSizeBytes int                    `json:"request_size_bytes"`
	Body             string                 `json:"body,omitempty"`
	Thresholds       *PerformanceThresholds `json:"thresholds,omitempty"`
	Limits           TestPlatformLimits     `json:"platform_limits"`
}
