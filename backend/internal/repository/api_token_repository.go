package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

var (
	// ErrAPITokenNotFound indicates no API token matched the lookup criteria.
	ErrAPITokenNotFound = errors.New("api token not found")
	// ErrAPITokenLimitExceeded indicates the user reached the maximum active API tokens quota.
	ErrAPITokenLimitExceeded = errors.New("active api token quota exceeded")
)

const apiTokenColumns = `id, user_id, name, token_prefix, token_hash, scopes, expires_at, last_used_at, revoked_at, created_at`

// APITokenRepository persists revocable CI/CD API tokens in PostgreSQL.
type APITokenRepository interface {
	Create(ctx context.Context, token models.APIToken, maxActivePerUser int) (models.APIToken, error)
	ListByUser(ctx context.Context, userID string) ([]models.APIToken, error)
	GetByHash(ctx context.Context, tokenHash string) (models.APIToken, error)
	RevokeByOwner(ctx context.Context, tokenID, userID string) (models.APIToken, error)
	TouchLastUsed(ctx context.Context, tokenID string, usedAt time.Time) error
}

// PostgresAPITokenRepository implements APITokenRepository using PostgreSQL.
type PostgresAPITokenRepository struct {
	db *sql.DB
}

// NewPostgresAPITokenRepository constructs a PostgreSQL-backed APITokenRepository.
func NewPostgresAPITokenRepository(db *sql.DB) *PostgresAPITokenRepository {
	return &PostgresAPITokenRepository{db: db}
}

// Create enforces the per-user active token quota inside a transaction and inserts the new token hash.
func (r *PostgresAPITokenRepository) Create(ctx context.Context, token models.APIToken, maxActivePerUser int) (models.APIToken, error) {
	scopesJSON, err := json.Marshal(token.Scopes)
	if err != nil {
		return models.APIToken{}, fmt.Errorf("encode api token scopes: %w", err)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return models.APIToken{}, fmt.Errorf("begin create api token tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if maxActivePerUser > 0 {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, token.UserID); err != nil {
			return models.APIToken{}, fmt.Errorf("acquire token quota lock: %w", err)
		}
		var activeCount int
		if err := tx.QueryRowContext(
			ctx,
			`SELECT COUNT(*) FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > NOW())`,
			token.UserID,
		).Scan(&activeCount); err != nil {
			return models.APIToken{}, fmt.Errorf("count active api tokens: %w", err)
		}
		if activeCount >= maxActivePerUser {
			return models.APIToken{}, ErrAPITokenLimitExceeded
		}
	}

	var expiresVal sql.NullTime
	if token.ExpiresAt != nil {
		expiresVal = sql.NullTime{Time: token.ExpiresAt.UTC(), Valid: true}
	}

	query := `
		INSERT INTO api_tokens (id, user_id, name, token_prefix, token_hash, scopes, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7)
		RETURNING ` + apiTokenColumns

	created, err := scanAPITokenRow(tx.QueryRowContext(
		ctx,
		query,
		token.ID,
		token.UserID,
		token.Name,
		token.TokenPrefix,
		token.TokenHash,
		string(scopesJSON),
		expiresVal,
	))
	if err != nil {
		return models.APIToken{}, fmt.Errorf("insert api token: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return models.APIToken{}, fmt.Errorf("commit create api token tx: %w", err)
	}
	return created, nil
}

// ListByUser returns all API tokens created by userID ordered newest first.
func (r *PostgresAPITokenRepository) ListByUser(ctx context.Context, userID string) ([]models.APIToken, error) {
	query := `
		SELECT ` + apiTokenColumns + `
		FROM api_tokens
		WHERE user_id = $1
		ORDER BY created_at DESC`

	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("list api tokens: %w", err)
	}
	defer rows.Close()

	tokens := make([]models.APIToken, 0)
	for rows.Next() {
		tok, err := scanAPITokenRow(rows)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, tok)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate api tokens: %w", err)
	}
	return tokens, nil
}

// GetByHash looks up a token by its SHA-256 hex digest.
func (r *PostgresAPITokenRepository) GetByHash(ctx context.Context, tokenHash string) (models.APIToken, error) {
	query := `
		SELECT ` + apiTokenColumns + `
		FROM api_tokens
		WHERE token_hash = $1`

	tok, err := scanAPITokenRow(r.db.QueryRowContext(ctx, query, tokenHash))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.APIToken{}, ErrAPITokenNotFound
		}
		return models.APIToken{}, fmt.Errorf("lookup api token: %w", err)
	}
	return tok, nil
}

// RevokeByOwner marks a token owned by userID as revoked.
func (r *PostgresAPITokenRepository) RevokeByOwner(ctx context.Context, tokenID, userID string) (models.APIToken, error) {
	query := `
		UPDATE api_tokens
		SET revoked_at = COALESCE(revoked_at, NOW())
		WHERE id = $1 AND user_id = $2
		RETURNING ` + apiTokenColumns

	tok, err := scanAPITokenRow(r.db.QueryRowContext(ctx, query, tokenID, userID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.APIToken{}, ErrAPITokenNotFound
		}
		return models.APIToken{}, fmt.Errorf("revoke api token: %w", err)
	}
	return tok, nil
}

// TouchLastUsed records the most recent successful authentication timestamp for tokenID.
func (r *PostgresAPITokenRepository) TouchLastUsed(ctx context.Context, tokenID string, usedAt time.Time) error {
	const query = `UPDATE api_tokens SET last_used_at = $2 WHERE id = $1`
	if _, err := r.db.ExecContext(ctx, query, tokenID, usedAt.UTC()); err != nil {
		return fmt.Errorf("touch api token last_used_at: %w", err)
	}
	return nil
}

func scanAPITokenRow(row rowScanner) (models.APIToken, error) {
	var tok models.APIToken
	var scopesRaw []byte
	var expiresAt sql.NullTime
	var lastUsedAt sql.NullTime
	var revokedAt sql.NullTime

	err := row.Scan(
		&tok.ID,
		&tok.UserID,
		&tok.Name,
		&tok.TokenPrefix,
		&tok.TokenHash,
		&scopesRaw,
		&expiresAt,
		&lastUsedAt,
		&revokedAt,
		&tok.CreatedAt,
	)
	if err != nil {
		return models.APIToken{}, err
	}

	if expiresAt.Valid {
		t := expiresAt.Time
		tok.ExpiresAt = &t
	}
	if lastUsedAt.Valid {
		t := lastUsedAt.Time
		tok.LastUsedAt = &t
	}
	if revokedAt.Valid {
		t := revokedAt.Time
		tok.RevokedAt = &t
	}
	if len(scopesRaw) > 0 {
		if err := json.Unmarshal(scopesRaw, &tok.Scopes); err != nil {
			return models.APIToken{}, fmt.Errorf("decode api token scopes: %w", err)
		}
	}
	if tok.Scopes == nil {
		tok.Scopes = []string{}
	}
	return tok, nil
}
