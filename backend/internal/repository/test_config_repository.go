package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

// ErrTestConfigNotFound indicates no test configuration matched the given ID.
var ErrTestConfigNotFound = errors.New("test configuration not found")

// TestConfigRepository defines persistence operations for performance test configurations.
type TestConfigRepository interface {
	Create(ctx context.Context, cfg models.TestConfiguration) (models.TestConfiguration, error)
	ListByUser(ctx context.Context, userID string) ([]models.TestConfiguration, error)
	GetByID(ctx context.Context, id string) (models.TestConfiguration, error)
	Update(ctx context.Context, cfg models.TestConfiguration) (models.TestConfiguration, error)
	Delete(ctx context.Context, id, userID string) error
}

// PostgresTestConfigRepository implements TestConfigRepository using PostgreSQL.
type PostgresTestConfigRepository struct {
	db *sql.DB
}

// NewPostgresTestConfigRepository constructs a PostgreSQL-backed TestConfigRepository.
func NewPostgresTestConfigRepository(db *sql.DB) *PostgresTestConfigRepository {
	return &PostgresTestConfigRepository{db: db}
}

// Create stores a validated test configuration with encrypted secrets.
func (r *PostgresTestConfigRepository) Create(ctx context.Context, cfg models.TestConfiguration) (models.TestConfiguration, error) {
	headersJSON, authJSON, thresholdsJSON, err := marshalConfigMetadata(cfg.Headers, cfg.Auth, cfg.Thresholds)
	if err != nil {
		return models.TestConfiguration{}, err
	}

	const query = `
		INSERT INTO test_configurations (
			id, user_id, name, target_url, http_method,
			virtual_users, duration_seconds, timeout_seconds,
			headers_redacted, auth_type, auth_metadata, request_body, thresholds, encrypted_secrets
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11::jsonb, $12, $13::jsonb, $14)
		RETURNING id, user_id, name, target_url, http_method,
			virtual_users, duration_seconds, timeout_seconds,
			headers_redacted, auth_metadata, request_body, thresholds, encrypted_secrets, created_at, updated_at`

	return scanTestConfigRow(r.db.QueryRowContext(
		ctx,
		query,
		cfg.ID,
		cfg.UserID,
		cfg.Name,
		cfg.URL,
		cfg.Method,
		cfg.VirtualUsers,
		cfg.DurationSeconds,
		cfg.TimeoutSeconds,
		headersJSON,
		cfg.Auth.Type,
		authJSON,
		cfg.Body,
		thresholdsJSON,
		cfg.EncryptedSecrets,
	))
}

// ListByUser returns all test configurations owned by userID ordered newest first.
func (r *PostgresTestConfigRepository) ListByUser(ctx context.Context, userID string) ([]models.TestConfiguration, error) {
	const query = `
		SELECT id, user_id, name, target_url, http_method,
			virtual_users, duration_seconds, timeout_seconds,
			headers_redacted, auth_metadata, request_body, thresholds, encrypted_secrets, created_at, updated_at
		FROM test_configurations
		WHERE user_id = $1
		ORDER BY created_at DESC`

	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("list test configurations: %w", err)
	}
	defer rows.Close()

	items := make([]models.TestConfiguration, 0)
	for rows.Next() {
		item, err := scanTestConfigRow(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate test configurations: %w", err)
	}
	return items, nil
}

// GetByID fetches a test configuration by its UUID.
func (r *PostgresTestConfigRepository) GetByID(ctx context.Context, id string) (models.TestConfiguration, error) {
	const query = `
		SELECT id, user_id, name, target_url, http_method,
			virtual_users, duration_seconds, timeout_seconds,
			headers_redacted, auth_metadata, request_body, thresholds, encrypted_secrets, created_at, updated_at
		FROM test_configurations
		WHERE id = $1`

	item, err := scanTestConfigRow(r.db.QueryRowContext(ctx, query, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.TestConfiguration{}, ErrTestConfigNotFound
		}
		return models.TestConfiguration{}, err
	}
	return item, nil
}

// Update updates a test configuration owned by user_id.
func (r *PostgresTestConfigRepository) Update(ctx context.Context, cfg models.TestConfiguration) (models.TestConfiguration, error) {
	headersJSON, authJSON, thresholdsJSON, err := marshalConfigMetadata(cfg.Headers, cfg.Auth, cfg.Thresholds)
	if err != nil {
		return models.TestConfiguration{}, err
	}

	const query = `
		UPDATE test_configurations
		SET name = $3,
			target_url = $4,
			http_method = $5,
			virtual_users = $6,
			duration_seconds = $7,
			timeout_seconds = $8,
			headers_redacted = $9::jsonb,
			auth_type = $10,
			auth_metadata = $11::jsonb,
			request_body = $12,
			thresholds = $13::jsonb,
			encrypted_secrets = $14,
			updated_at = NOW()
		WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, name, target_url, http_method,
			virtual_users, duration_seconds, timeout_seconds,
			headers_redacted, auth_metadata, request_body, thresholds, encrypted_secrets, created_at, updated_at`

	item, err := scanTestConfigRow(r.db.QueryRowContext(
		ctx,
		query,
		cfg.ID,
		cfg.UserID,
		cfg.Name,
		cfg.URL,
		cfg.Method,
		cfg.VirtualUsers,
		cfg.DurationSeconds,
		cfg.TimeoutSeconds,
		headersJSON,
		cfg.Auth.Type,
		authJSON,
		cfg.Body,
		thresholdsJSON,
		cfg.EncryptedSecrets,
	))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.TestConfiguration{}, ErrTestConfigNotFound
		}
		return models.TestConfiguration{}, err
	}
	return item, nil
}

// Delete removes a test configuration owned by userID.
func (r *PostgresTestConfigRepository) Delete(ctx context.Context, id, userID string) error {
	const query = `DELETE FROM test_configurations WHERE id = $1 AND user_id = $2`

	res, err := r.db.ExecContext(ctx, query, id, userID)
	if err != nil {
		return fmt.Errorf("delete test configuration: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete test configuration rows affected: %w", err)
	}
	if affected == 0 {
		return ErrTestConfigNotFound
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTestConfigRow(row rowScanner) (models.TestConfiguration, error) {
	var cfg models.TestConfiguration
	var headersRaw []byte
	var authRaw []byte
	var thresholdsRaw []byte

	err := row.Scan(
		&cfg.ID,
		&cfg.UserID,
		&cfg.Name,
		&cfg.URL,
		&cfg.Method,
		&cfg.VirtualUsers,
		&cfg.DurationSeconds,
		&cfg.TimeoutSeconds,
		&headersRaw,
		&authRaw,
		&cfg.Body,
		&thresholdsRaw,
		&cfg.EncryptedSecrets,
		&cfg.CreatedAt,
		&cfg.UpdatedAt,
	)
	if err != nil {
		return models.TestConfiguration{}, err
	}

	cfg.Headers = make(map[string]string)
	if len(headersRaw) > 0 {
		if err := json.Unmarshal(headersRaw, &cfg.Headers); err != nil {
			return models.TestConfiguration{}, fmt.Errorf("decode headers_redacted: %w", err)
		}
	}
	if len(authRaw) > 0 {
		if err := json.Unmarshal(authRaw, &cfg.Auth); err != nil {
			return models.TestConfiguration{}, fmt.Errorf("decode auth_metadata: %w", err)
		}
	}
	if len(thresholdsRaw) > 0 {
		var th models.PerformanceThresholds
		if err := json.Unmarshal(thresholdsRaw, &th); err != nil {
			return models.TestConfiguration{}, fmt.Errorf("decode thresholds: %w", err)
		}
		if th.HasAny() {
			cfg.Thresholds = &th
		}
	}
	return cfg, nil
}

func marshalConfigMetadata(headers map[string]string, auth models.TestAuthPreview, thresholds *models.PerformanceThresholds) (string, string, string, error) {
	if headers == nil {
		headers = map[string]string{}
	}
	headersBytes, err := json.Marshal(headers)
	if err != nil {
		return "", "", "", fmt.Errorf("encode headers_redacted: %w", err)
	}
	authBytes, err := json.Marshal(auth)
	if err != nil {
		return "", "", "", fmt.Errorf("encode auth_metadata: %w", err)
	}
	thresholdsJSON := "{}"
	if thresholds != nil && thresholds.HasAny() {
		tb, err := json.Marshal(thresholds)
		if err != nil {
			return "", "", "", fmt.Errorf("encode thresholds: %w", err)
		}
		thresholdsJSON = string(tb)
	}
	return string(headersBytes), string(authBytes), thresholdsJSON, nil
}
