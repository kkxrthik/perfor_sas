package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
)

// ErrNotConfigured indicates database credentials were not supplied.
var ErrNotConfigured = errors.New("database is not configured")

// DB wraps *sql.DB with configured ping timeout and credential-safe health checks.
type DB struct {
	sqlDB       *sql.DB
	pingTimeout time.Duration
	safeTarget  string
}

// OpenPool validates database configuration, opens a pgx-backed *sql.DB pool, and configures pool limits.
func OpenPool(cfg config.DatabaseConfig) (*DB, error) {
	if err := cfg.ValidateCredentials(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotConfigured, err)
	}

	sqlDB, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("failed to initialize database driver for %s", cfg.SafeTarget())
	}

	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)

	timeout := cfg.PingTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	return &DB{
		sqlDB:       sqlDB,
		pingTimeout: timeout,
		safeTarget:  cfg.SafeTarget(),
	}, nil
}

// SQL returns the underlying *sql.DB connection pool.
func (d *DB) SQL() *sql.DB {
	if d == nil {
		return nil
	}
	return d.sqlDB
}

// SafeTarget returns a redacted host:port/db string safe for logging.
func (d *DB) SafeTarget() string {
	if d == nil {
		return ""
	}
	return d.safeTarget
}

// Ping verifies database connectivity within the configured timeout.
func (d *DB) Ping(ctx context.Context) error {
	if d == nil || d.sqlDB == nil {
		return ErrNotConfigured
	}

	pingCtx, cancel := context.WithTimeout(ctx, d.pingTimeout)
	defer cancel()

	if err := d.sqlDB.PingContext(pingCtx); err != nil {
		return sanitizeDBError(err, d.safeTarget)
	}
	return nil
}

// Close closes the underlying database connection pool.
func (d *DB) Close() error {
	if d == nil || d.sqlDB == nil {
		return nil
	}
	return d.sqlDB.Close()
}

// sanitizeDBError ensures connection strings or credentials never appear in returned errors.
func sanitizeDBError(err error, safeTarget string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "postgres://") || strings.Contains(msg, "postgresql://") || strings.Contains(msg, "password=") {
		return fmt.Errorf("database ping failed for %s", safeTarget)
	}
	return fmt.Errorf("database ping failed for %s: %w", safeTarget, err)
}
