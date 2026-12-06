package database

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

const createSchemaMigrationsTableSQL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version BIGINT PRIMARY KEY,
	name TEXT NOT NULL,
	applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);`

// Migration represents a versioned SQL migration pair.
type Migration struct {
	Version int64
	Name    string
	UpSQL   string
	DownSQL string
}

// MigrationStatus reports whether a migration version is currently applied.
type MigrationStatus struct {
	Version   int64
	Name      string
	Applied   bool
	AppliedAt *time.Time
}

// LoadMigrations reads and pairs *.up.sql and *.down.sql files from an fs.FS, sorted by version ascending.
func LoadMigrations(migrationsFS fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(migrationsFS, ".")
	if err != nil {
		return nil, fmt.Errorf("failed to read migrations directory: %w", err)
	}

	byVersion := make(map[int64]*Migration)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		fileName := entry.Name()
		version, name, direction, ok := parseMigrationFilename(fileName)
		if !ok {
			continue
		}

		content, err := fs.ReadFile(migrationsFS, path.Join(".", fileName))
		if err != nil {
			return nil, fmt.Errorf("failed to read migration %s: %w", fileName, err)
		}

		mig, exists := byVersion[version]
		if !exists {
			mig = &Migration{Version: version, Name: name}
			byVersion[version] = mig
		} else if mig.Name != name {
			return nil, fmt.Errorf("migration version %d has mismatched names %q and %q", version, mig.Name, name)
		}

		switch direction {
		case "up":
			mig.UpSQL = string(content)
		case "down":
			mig.DownSQL = string(content)
		}
	}

	migrations := make([]Migration, 0, len(byVersion))
	for _, mig := range byVersion {
		if strings.TrimSpace(mig.UpSQL) == "" {
			return nil, fmt.Errorf("migration %d (%s) is missing .up.sql content", mig.Version, mig.Name)
		}
		migrations = append(migrations, *mig)
	}

	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].Version < migrations[j].Version
	})
	return migrations, nil
}

func parseMigrationFilename(filename string) (version int64, name, direction string, ok bool) {
	var rest string
	switch {
	case strings.HasSuffix(filename, ".up.sql"):
		direction = "up"
		rest = strings.TrimSuffix(filename, ".up.sql")
	case strings.HasSuffix(filename, ".down.sql"):
		direction = "down"
		rest = strings.TrimSuffix(filename, ".down.sql")
	default:
		return 0, "", "", false
	}

	parts := strings.SplitN(rest, "_", 2)
	if len(parts) != 2 || parts[1] == "" {
		return 0, "", "", false
	}

	v, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || v <= 0 {
		return 0, "", "", false
	}

	return v, parts[1], direction, true
}

// MigrateUp applies all pending up migrations in ascending version order.
func MigrateUp(ctx context.Context, db *sql.DB, migrationsFS fs.FS) (int, error) {
	if db == nil {
		return 0, ErrNotConfigured
	}

	migrations, err := LoadMigrations(migrationsFS)
	if err != nil {
		return 0, err
	}

	if _, err := db.ExecContext(ctx, createSchemaMigrationsTableSQL); err != nil {
		return 0, fmt.Errorf("failed to ensure schema_migrations table: %w", err)
	}

	applied, err := getAppliedVersions(ctx, db)
	if err != nil {
		return 0, err
	}

	count := 0
	for _, mig := range migrations {
		if _, exists := applied[mig.Version]; exists {
			continue
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return count, fmt.Errorf("failed to begin transaction for migration %d: %w", mig.Version, err)
		}

		if _, err := tx.ExecContext(ctx, mig.UpSQL); err != nil {
			_ = tx.Rollback()
			return count, fmt.Errorf("failed to apply migration %06d_%s: %w", mig.Version, mig.Name, err)
		}

		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`,
			mig.Version,
			mig.Name,
		); err != nil {
			_ = tx.Rollback()
			return count, fmt.Errorf("failed to record migration %06d_%s: %w", mig.Version, mig.Name, err)
		}

		if err := tx.Commit(); err != nil {
			return count, fmt.Errorf("failed to commit migration %06d_%s: %w", mig.Version, mig.Name, err)
		}
		count++
	}

	return count, nil
}

// MigrateDown rolls back up to `steps` applied migrations in descending version order.
func MigrateDown(ctx context.Context, db *sql.DB, migrationsFS fs.FS, steps int) (int, error) {
	if db == nil {
		return 0, ErrNotConfigured
	}
	if steps <= 0 {
		steps = 1
	}

	migrations, err := LoadMigrations(migrationsFS)
	if err != nil {
		return 0, err
	}

	if _, err := db.ExecContext(ctx, createSchemaMigrationsTableSQL); err != nil {
		return 0, fmt.Errorf("failed to ensure schema_migrations table: %w", err)
	}

	applied, err := getAppliedVersions(ctx, db)
	if err != nil {
		return 0, err
	}

	count := 0
	for i := len(migrations) - 1; i >= 0 && count < steps; i-- {
		mig := migrations[i]
		if _, exists := applied[mig.Version]; !exists {
			continue
		}
		if strings.TrimSpace(mig.DownSQL) == "" {
			return count, fmt.Errorf("migration %06d_%s is missing .down.sql", mig.Version, mig.Name)
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return count, fmt.Errorf("failed to begin rollback for migration %d: %w", mig.Version, err)
		}

		if _, err := tx.ExecContext(ctx, mig.DownSQL); err != nil {
			_ = tx.Rollback()
			return count, fmt.Errorf("failed to rollback migration %06d_%s: %w", mig.Version, mig.Name, err)
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = $1`, mig.Version); err != nil {
			_ = tx.Rollback()
			return count, fmt.Errorf("failed to delete migration record %06d_%s: %w", mig.Version, mig.Name, err)
		}

		if err := tx.Commit(); err != nil {
			return count, fmt.Errorf("failed to commit rollback %06d_%s: %w", mig.Version, mig.Name, err)
		}
		count++
	}

	return count, nil
}

// MigrationStatuses lists all discovered migrations and their applied state.
func MigrationStatuses(ctx context.Context, db *sql.DB, migrationsFS fs.FS) ([]MigrationStatus, error) {
	if db == nil {
		return nil, ErrNotConfigured
	}

	migrations, err := LoadMigrations(migrationsFS)
	if err != nil {
		return nil, err
	}

	if _, err := db.ExecContext(ctx, createSchemaMigrationsTableSQL); err != nil {
		return nil, fmt.Errorf("failed to ensure schema_migrations table: %w", err)
	}

	applied, err := getAppliedVersions(ctx, db)
	if err != nil {
		return nil, err
	}

	statuses := make([]MigrationStatus, 0, len(migrations))
	for _, mig := range migrations {
		status := MigrationStatus{
			Version: mig.Version,
			Name:    mig.Name,
		}
		if appliedAt, ok := applied[mig.Version]; ok {
			t := appliedAt
			status.Applied = true
			status.AppliedAt = &t
		}
		statuses = append(statuses, status)
	}

	return statuses, nil
}

func getAppliedVersions(ctx context.Context, db *sql.DB) (map[int64]time.Time, error) {
	rows, err := db.QueryContext(ctx, `SELECT version, applied_at FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("failed to query schema_migrations: %w", err)
	}
	defer rows.Close()

	applied := make(map[int64]time.Time)
	for rows.Next() {
		var version int64
		var appliedAt time.Time
		if err := rows.Scan(&version, &appliedAt); err != nil {
			return nil, fmt.Errorf("failed to scan schema_migrations row: %w", err)
		}
		applied[version] = appliedAt
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating schema_migrations: %w", err)
	}
	return applied, nil
}
