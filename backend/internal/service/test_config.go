package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
)

const (
	maskedSecretValue = "********"
	maxHeaderCount    = 50
)

// ErrTestConfigNotFound indicates the requested test configuration does not exist.
var ErrTestConfigNotFound = errors.New("test configuration not found")

// ProtectedSecrets is the encrypted secret bundle stored at rest and decrypted only for execution.
type ProtectedSecrets struct {
	Auth             models.TestAuthInput `json:"auth"`
	SensitiveHeaders map[string]string    `json:"sensitive_headers,omitempty"`
}

// String redacts all sensitive credentials.
func (p ProtectedSecrets) String() string {
	return "ProtectedSecrets{[REDACTED]}"
}

// GoString implements fmt.GoStringer to ensure %#v never leaks secrets.
func (p ProtectedSecrets) GoString() string {
	return p.String()
}

// TargetValidator validates HTTP(S) target URLs against SSRF and DNS rebinding rules.
type TargetValidator interface {
	ValidateTarget(ctx context.Context, rawURL string) (string, []netip.Addr, error)
}

// TestConfigService validates, previews, encrypts, and persists performance test configurations.
type TestConfigService struct {
	repo      repository.TestConfigRepository
	validator TargetValidator
	cipher    *security.SecretCipher
	limits    config.TestLimitsConfig
}

// NewTestConfigService creates a TestConfigService enforcing platform limits and secret encryption.
func NewTestConfigService(
	repo repository.TestConfigRepository,
	validator TargetValidator,
	cipher *security.SecretCipher,
	limits config.TestLimitsConfig,
) *TestConfigService {
	if validator == nil {
		validator = security.NewURLValidator()
	}
	return &TestConfigService{
		repo:      repo,
		validator: validator,
		cipher:    cipher,
		limits:    limits,
	}
}

// Limits returns the server-enforced platform limits.
func (s *TestConfigService) Limits() models.TestPlatformLimits {
	return models.TestPlatformLimits{
		MaxVirtualUsers:          s.limits.MaxVirtualUsers,
		MaxTestDurationSeconds:   s.limits.MaxTestDurationSeconds,
		MaxRequestTimeoutSeconds: s.limits.MaxRequestTimeoutSeconds,
		MaxRequestSizeBytes:      s.limits.MaxRequestSizeBytes,
	}
}

// Preview validates a configuration against all field rules, SSRF rules, and platform limits,
// returning a normalized, secret-redacted preview without persisting anything.
func (s *TestConfigService) Preview(ctx context.Context, input models.TestConfigInput) (models.TestConfigurationPreview, error) {
	norm, err := s.validateAndNormalize(ctx, input)
	if err != nil {
		return models.TestConfigurationPreview{}, err
	}

	return buildPreview(norm, s.Limits()), nil
}

// Create validates input, encrypts sensitive credentials, and stores the test configuration.
func (s *TestConfigService) Create(ctx context.Context, userID string, input models.TestConfigInput) (models.TestConfiguration, error) {
	if s.repo == nil {
		return models.TestConfiguration{}, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return models.TestConfiguration{}, err
	}

	norm, err := s.validateAndNormalize(ctx, input)
	if err != nil {
		return models.TestConfiguration{}, err
	}

	encryptedSecrets, err := s.encryptSecrets(norm.secrets)
	if err != nil {
		return models.TestConfiguration{}, err
	}

	cfg := models.TestConfiguration{
		ID:               uuid.NewString(),
		UserID:           userID,
		Name:             norm.name,
		URL:              norm.url,
		Method:           norm.method,
		VirtualUsers:     norm.virtualUsers,
		DurationSeconds:  norm.durationSeconds,
		TimeoutSeconds:   norm.timeoutSeconds,
		Headers:          norm.redactedHeaders,
		Auth:             norm.authPreview,
		Body:             norm.body,
		Thresholds:       norm.thresholds,
		EncryptedSecrets: encryptedSecrets,
	}

	return s.repo.Create(ctx, cfg)
}

// List returns all test configurations owned by userID with secrets redacted.
func (s *TestConfigService) List(ctx context.Context, userID string) ([]models.TestConfiguration, error) {
	if s.repo == nil {
		return nil, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return nil, err
	}
	return s.repo.ListByUser(ctx, userID)
}

// Get returns a saved test configuration owned by userID with secrets redacted.
func (s *TestConfigService) Get(ctx context.Context, userID, configID string) (models.TestConfiguration, error) {
	if s.repo == nil {
		return models.TestConfiguration{}, ErrServiceUnavailable
	}
	return s.requireOwnedConfig(ctx, userID, configID)
}

// GetPreview returns a redacted preview for an existing saved test configuration.
func (s *TestConfigService) GetPreview(ctx context.Context, userID, configID string) (models.TestConfigurationPreview, error) {
	cfg, err := s.Get(ctx, userID, configID)
	if err != nil {
		return models.TestConfigurationPreview{}, err
	}

	headerBytes := estimateHeaderBytes(cfg.Headers)
	bodyBytes := len([]byte(cfg.Body))

	return models.TestConfigurationPreview{
		Valid:            true,
		Name:             cfg.Name,
		URL:              cfg.URL,
		Method:           cfg.Method,
		VirtualUsers:     cfg.VirtualUsers,
		DurationSeconds:  cfg.DurationSeconds,
		TimeoutSeconds:   cfg.TimeoutSeconds,
		Headers:          cfg.Headers,
		Auth:             cfg.Auth,
		HasBody:          bodyBytes > 0,
		BodySizeBytes:    bodyBytes,
		RequestSizeBytes: headerBytes + bodyBytes,
		Body:             cfg.Body,
		Thresholds:       cfg.Thresholds,
		Limits:           s.Limits(),
	}, nil
}

// Update revalidates and updates a saved test configuration owned by userID.
func (s *TestConfigService) Update(ctx context.Context, userID, configID string, input models.TestConfigInput) (models.TestConfiguration, error) {
	if s.repo == nil {
		return models.TestConfiguration{}, ErrServiceUnavailable
	}
	if _, err := s.requireOwnedConfig(ctx, userID, configID); err != nil {
		return models.TestConfiguration{}, err
	}

	norm, err := s.validateAndNormalize(ctx, input)
	if err != nil {
		return models.TestConfiguration{}, err
	}

	encryptedSecrets, err := s.encryptSecrets(norm.secrets)
	if err != nil {
		return models.TestConfiguration{}, err
	}

	updated, err := s.repo.Update(ctx, models.TestConfiguration{
		ID:               configID,
		UserID:           userID,
		Name:             norm.name,
		URL:              norm.url,
		Method:           norm.method,
		VirtualUsers:     norm.virtualUsers,
		DurationSeconds:  norm.durationSeconds,
		TimeoutSeconds:   norm.timeoutSeconds,
		Headers:          norm.redactedHeaders,
		Auth:             norm.authPreview,
		Body:             norm.body,
		Thresholds:       norm.thresholds,
		EncryptedSecrets: encryptedSecrets,
	})
	if err != nil {
		if errors.Is(err, repository.ErrTestConfigNotFound) {
			return models.TestConfiguration{}, ErrTestConfigNotFound
		}
		return models.TestConfiguration{}, err
	}
	return updated, nil
}

// Delete deletes a test configuration owned by userID.
func (s *TestConfigService) Delete(ctx context.Context, userID, configID string) error {
	if s.repo == nil {
		return ErrServiceUnavailable
	}
	if _, err := s.requireOwnedConfig(ctx, userID, configID); err != nil {
		return err
	}

	if err := s.repo.Delete(ctx, configID, userID); err != nil {
		if errors.Is(err, repository.ErrTestConfigNotFound) {
			return ErrTestConfigNotFound
		}
		return err
	}
	return nil
}

// DecryptSecretsForExecution decrypts stored target auth/headers solely for internal test execution.
func (s *TestConfigService) DecryptSecretsForExecution(ctx context.Context, userID, configID string) (ProtectedSecrets, error) {
	cfg, err := s.requireOwnedConfig(ctx, userID, configID)
	if err != nil {
		return ProtectedSecrets{}, err
	}
	return s.DecryptRawSecrets(cfg.EncryptedSecrets)
}

// DecryptRawSecrets decrypts an AES-256-GCM secret bundle in memory for job execution.
func (s *TestConfigService) DecryptRawSecrets(encryptedSecrets string) (ProtectedSecrets, error) {
	if encryptedSecrets == "" {
		return ProtectedSecrets{Auth: models.TestAuthInput{Type: "none"}}, nil
	}
	if s.cipher == nil {
		return ProtectedSecrets{}, ErrServiceUnavailable
	}

	plaintext, err := s.cipher.Decrypt(encryptedSecrets)
	if err != nil {
		return ProtectedSecrets{}, fmt.Errorf("decrypt test configuration secrets: %w", err)
	}
	var secrets ProtectedSecrets
	if err := json.Unmarshal(plaintext, &secrets); err != nil {
		return ProtectedSecrets{}, fmt.Errorf("decode decrypted test configuration secrets: %w", err)
	}
	return secrets, nil
}

func (s *TestConfigService) requireOwnedConfig(ctx context.Context, userID, configID string) (models.TestConfiguration, error) {
	if err := validateUUID(userID, "user_id"); err != nil {
		return models.TestConfiguration{}, err
	}
	if err := validateUUID(configID, "test_config_id"); err != nil {
		return models.TestConfiguration{}, err
	}

	cfg, err := s.repo.GetByID(ctx, configID)
	if err != nil {
		if errors.Is(err, repository.ErrTestConfigNotFound) {
			return models.TestConfiguration{}, ErrTestConfigNotFound
		}
		return models.TestConfiguration{}, err
	}
	if cfg.UserID != userID {
		return models.TestConfiguration{}, ErrForbidden
	}
	return cfg, nil
}

type normalizedTestConfig struct {
	name             string
	url              string
	method           string
	virtualUsers     int
	durationSeconds  int
	timeoutSeconds   int
	redactedHeaders  map[string]string
	authPreview      models.TestAuthPreview
	body             string
	thresholds       *models.PerformanceThresholds
	bodySizeBytes    int
	requestSizeBytes int
	secrets          ProtectedSecrets
}

func (s *TestConfigService) validateAndNormalize(ctx context.Context, input models.TestConfigInput) (normalizedTestConfig, error) {
	method, err := validateHTTPMethod(input.Method)
	if err != nil {
		return normalizedTestConfig{}, err
	}

	normalizedURL, _, err := s.validator.ValidateTarget(ctx, input.URL)
	if err != nil {
		return normalizedTestConfig{}, &ValidationError{Message: err.Error()}
	}

	if input.VirtualUsers < 1 {
		return normalizedTestConfig{}, &ValidationError{Message: "virtual_users must be at least 1"}
	}
	if input.VirtualUsers > s.limits.MaxVirtualUsers {
		return normalizedTestConfig{}, &ValidationError{
			Message: fmt.Sprintf("virtual_users (%d) exceeds platform limit of %d", input.VirtualUsers, s.limits.MaxVirtualUsers),
		}
	}

	if input.DurationSeconds < 1 {
		return normalizedTestConfig{}, &ValidationError{Message: "duration_seconds must be at least 1"}
	}
	if input.DurationSeconds > s.limits.MaxTestDurationSeconds {
		return normalizedTestConfig{}, &ValidationError{
			Message: fmt.Sprintf("duration_seconds (%d) exceeds platform limit of %d", input.DurationSeconds, s.limits.MaxTestDurationSeconds),
		}
	}

	if input.TimeoutSeconds < 1 {
		return normalizedTestConfig{}, &ValidationError{Message: "timeout_seconds must be at least 1"}
	}
	if input.TimeoutSeconds > s.limits.MaxRequestTimeoutSeconds {
		return normalizedTestConfig{}, &ValidationError{
			Message: fmt.Sprintf("timeout_seconds (%d) exceeds platform limit of %d", input.TimeoutSeconds, s.limits.MaxRequestTimeoutSeconds),
		}
	}

	redactedHeaders, sensitiveHeaders, headerBytes, err := normalizeAndValidateHeaders(input.Headers)
	if err != nil {
		return normalizedTestConfig{}, err
	}

	cleanAuth, authPreview, err := normalizeAndValidateAuth(input.Auth)
	if err != nil {
		return normalizedTestConfig{}, err
	}

	cleanThresholds, err := normalizeAndValidateThresholds(input.Thresholds)
	if err != nil {
		return normalizedTestConfig{}, err
	}

	if input.Body != "" && !methodAllowsBody(method) {
		return normalizedTestConfig{}, &ValidationError{Message: "request body is only allowed for POST, PUT, and PATCH methods"}
	}

	bodyBytes := len([]byte(input.Body))
	totalRequestSize := headerBytes + bodyBytes
	if totalRequestSize > s.limits.MaxRequestSizeBytes {
		return normalizedTestConfig{}, &ValidationError{
			Message: fmt.Sprintf("request size (%d bytes) exceeds platform limit of %d bytes", totalRequestSize, s.limits.MaxRequestSizeBytes),
		}
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = method + " " + normalizedURL
		if utf8.RuneCountInString(name) > 100 {
			name = string([]rune(name)[:100])
		}
	} else if utf8.RuneCountInString(name) < 2 || utf8.RuneCountInString(name) > 100 {
		return normalizedTestConfig{}, &ValidationError{Message: "name must be between 2 and 100 characters"}
	}

	return normalizedTestConfig{
		name:             name,
		url:              normalizedURL,
		method:           method,
		virtualUsers:     input.VirtualUsers,
		durationSeconds:  input.DurationSeconds,
		timeoutSeconds:   input.TimeoutSeconds,
		redactedHeaders:  redactedHeaders,
		authPreview:      authPreview,
		body:             input.Body,
		thresholds:       cleanThresholds,
		bodySizeBytes:    bodyBytes,
		requestSizeBytes: totalRequestSize,
		secrets: ProtectedSecrets{
			Auth:             cleanAuth,
			SensitiveHeaders: sensitiveHeaders,
		},
	}, nil
}

func (s *TestConfigService) encryptSecrets(secrets ProtectedSecrets) (string, error) {
	if secrets.Auth.Type == "none" && len(secrets.SensitiveHeaders) == 0 {
		return "", nil
	}
	if s.cipher == nil {
		return "", ErrServiceUnavailable
	}

	raw, err := json.Marshal(secrets)
	if err != nil {
		return "", fmt.Errorf("encode configuration secrets: %w", err)
	}
	encrypted, err := s.cipher.Encrypt(raw)
	if err != nil {
		return "", fmt.Errorf("encrypt configuration secrets: %w", err)
	}
	return encrypted, nil
}

func buildPreview(norm normalizedTestConfig, limits models.TestPlatformLimits) models.TestConfigurationPreview {
	return models.TestConfigurationPreview{
		Valid:            true,
		Name:             norm.name,
		URL:              norm.url,
		Method:           norm.method,
		VirtualUsers:     norm.virtualUsers,
		DurationSeconds:  norm.durationSeconds,
		TimeoutSeconds:   norm.timeoutSeconds,
		Headers:          norm.redactedHeaders,
		Auth:             norm.authPreview,
		HasBody:          norm.bodySizeBytes > 0,
		BodySizeBytes:    norm.bodySizeBytes,
		RequestSizeBytes: norm.requestSizeBytes,
		Body:             norm.body,
		Thresholds:       norm.thresholds,
		Limits:           limits,
	}
}

func normalizeAndValidateThresholds(raw *models.PerformanceThresholds) (*models.PerformanceThresholds, error) {
	if raw == nil || !raw.HasAny() {
		return nil, nil
	}

	out := &models.PerformanceThresholds{}
	if raw.P95LatencyMs != nil {
		v := *raw.P95LatencyMs
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return nil, &ValidationError{Message: "thresholds.p95_latency_ms must be a finite number greater than 0"}
		}
		out.P95LatencyMs = &v
	}
	if raw.P99LatencyMs != nil {
		v := *raw.P99LatencyMs
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return nil, &ValidationError{Message: "thresholds.p99_latency_ms must be a finite number greater than 0"}
		}
		out.P99LatencyMs = &v
	}
	if out.P95LatencyMs != nil && out.P99LatencyMs != nil && *out.P99LatencyMs < *out.P95LatencyMs {
		return nil, &ValidationError{Message: "thresholds.p99_latency_ms must be greater than or equal to thresholds.p95_latency_ms"}
	}
	if raw.MaxErrorRate != nil {
		v := *raw.MaxErrorRate
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
			return nil, &ValidationError{Message: "thresholds.max_error_rate must be a percentage between 0 and 100"}
		}
		out.MaxErrorRate = &v
	}
	if raw.MinRequestsPerSecond != nil {
		v := *raw.MinRequestsPerSecond
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return nil, &ValidationError{Message: "thresholds.min_requests_per_second must be a finite number greater than 0"}
		}
		out.MinRequestsPerSecond = &v
	}
	return out, nil
}

func methodAllowsBody(method string) bool {
	return method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch
}

func normalizeAndValidateHeaders(raw map[string]string) (redacted map[string]string, sensitive map[string]string, totalBytes int, err error) {
	redacted = make(map[string]string)
	if len(raw) == 0 {
		return redacted, nil, 0, nil
	}
	if len(raw) > maxHeaderCount {
		return nil, nil, 0, &ValidationError{Message: fmt.Sprintf("headers count cannot exceed %d", maxHeaderCount)}
	}

	sensitive = make(map[string]string)
	for k, v := range raw {
		key := strings.TrimSpace(k)
		if !isValidHTTPHeaderName(key) {
			return nil, nil, 0, &ValidationError{Message: fmt.Sprintf("invalid header name %q", k)}
		}
		if isRestrictedHeader(key) {
			return nil, nil, 0, &ValidationError{Message: fmt.Sprintf("header %q is restricted", key)}
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return nil, nil, 0, &ValidationError{Message: fmt.Sprintf("header %q contains invalid control characters", key)}
		}

		canonical := http.CanonicalHeaderKey(key)
		totalBytes += len(canonical) + len(v) + 4 // "Key: Value\r\n"

		if isSensitiveHeader(canonical) {
			sensitive[canonical] = v
			redacted[canonical] = maskedSecretValue
		} else {
			redacted[canonical] = v
		}
	}

	if len(sensitive) == 0 {
		sensitive = nil
	}
	return redacted, sensitive, totalBytes, nil
}

func normalizeAndValidateAuth(input *models.TestAuthInput) (models.TestAuthInput, models.TestAuthPreview, error) {
	if input == nil {
		return models.TestAuthInput{Type: "none"}, models.TestAuthPreview{Type: "none", HasSecret: false}, nil
	}

	authType, err := validateAuthType(input.Type)
	if err != nil {
		return models.TestAuthInput{}, models.TestAuthPreview{}, err
	}

	switch authType {
	case "none":
		return models.TestAuthInput{Type: "none"}, models.TestAuthPreview{Type: "none", HasSecret: false}, nil

	case "bearer":
		token := strings.TrimSpace(input.Token)
		if token == "" {
			return models.TestAuthInput{}, models.TestAuthPreview{}, &ValidationError{Message: "auth.token is required for bearer authentication"}
		}
		if len(token) > 4096 || strings.ContainsAny(token, "\r\n\x00") {
			return models.TestAuthInput{}, models.TestAuthPreview{}, &ValidationError{Message: "auth.token is invalid"}
		}
		return models.TestAuthInput{Type: "bearer", Token: token},
			models.TestAuthPreview{Type: "bearer", HasSecret: true, SecretMasked: maskedSecretValue}, nil

	case "api_key":
		headerName := strings.TrimSpace(input.HeaderName)
		if headerName == "" {
			headerName = "X-API-Key"
		}
		if !isValidHTTPHeaderName(headerName) || isRestrictedHeader(headerName) {
			return models.TestAuthInput{}, models.TestAuthPreview{}, &ValidationError{Message: "auth.header_name must be a valid HTTP header name"}
		}
		apiKey := strings.TrimSpace(input.APIKey)
		if apiKey == "" {
			return models.TestAuthInput{}, models.TestAuthPreview{}, &ValidationError{Message: "auth.api_key is required for api_key authentication"}
		}
		if len(apiKey) > 4096 || strings.ContainsAny(apiKey, "\r\n\x00") {
			return models.TestAuthInput{}, models.TestAuthPreview{}, &ValidationError{Message: "auth.api_key is invalid"}
		}
		canonicalHeader := http.CanonicalHeaderKey(headerName)
		return models.TestAuthInput{Type: "api_key", HeaderName: canonicalHeader, APIKey: apiKey},
			models.TestAuthPreview{Type: "api_key", HeaderName: canonicalHeader, HasSecret: true, SecretMasked: maskedSecretValue}, nil

	case "basic":
		username := strings.TrimSpace(input.Username)
		if username == "" || strings.ContainsAny(username, ":\r\n\x00") {
			return models.TestAuthInput{}, models.TestAuthPreview{}, &ValidationError{Message: "auth.username is required and cannot contain ':' or control characters"}
		}
		if input.Password == "" || len(input.Password) > 4096 || strings.ContainsAny(input.Password, "\r\n\x00") {
			return models.TestAuthInput{}, models.TestAuthPreview{}, &ValidationError{Message: "auth.password is required and must be valid"}
		}
		return models.TestAuthInput{Type: "basic", Username: username, Password: input.Password},
			models.TestAuthPreview{Type: "basic", Username: username, HasSecret: true, SecretMasked: maskedSecretValue}, nil
	}

	return models.TestAuthInput{}, models.TestAuthPreview{}, &ValidationError{Message: "unsupported auth.type"}
}

func isValidHTTPHeaderName(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		isTokenPunct := strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c))
		if !isAlphaNum && !isTokenPunct {
			return false
		}
	}
	return true
}

func isRestrictedHeader(name string) bool {
	switch strings.ToLower(name) {
	case "host", "content-length", "transfer-encoding", "connection", "upgrade":
		return true
	default:
		return false
	}
}

func isSensitiveHeader(canonical string) bool {
	switch strings.ToLower(canonical) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key", "x-auth-token":
		return true
	default:
		return false
	}
}

func estimateHeaderBytes(headers map[string]string) int {
	total := 0
	for k, v := range headers {
		total += len(k) + len(v) + 4
	}
	return total
}
