package database

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/migrations"
)

func TestOpenPoolMissingCredentials(t *testing.T) {
	_, err := OpenPool(config.DatabaseConfig{
		Host: "localhost",
		Port: "5432",
		Name: "pertaas",
	})
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
}

func TestOpenPoolAndPingNil(t *testing.T) {
	var nilDB *DB
	if err := nilDB.Ping(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("nilDB.Ping() = %v, want ErrNotConfigured", err)
	}
	if err := nilDB.Close(); err != nil {
		t.Fatalf("nilDB.Close() = %v, want nil", err)
	}
}

func TestSanitizeDBErrorRedactsDSN(t *testing.T) {
	raw := errors.New("connect failed: postgres://user:supersecret@localhost:5432/pertaas")
	sanitized := sanitizeDBError(raw, "localhost:5432/pertaas?sslmode=disable")
	if strings.Contains(sanitized.Error(), "supersecret") || strings.Contains(sanitized.Error(), "postgres://") {
		t.Fatalf("sanitizeDBError leaked DSN or credentials: %v", sanitized)
	}
}

func TestOpenPoolConfiguresPool(t *testing.T) {
	db, err := OpenPool(config.DatabaseConfig{
		Host:            "localhost",
		Port:            "5432",
		Name:            "pertaas",
		User:            "testuser",
		Password:        "testpass",
		SSLMode:         "disable",
		MaxOpenConns:    15,
		MaxIdleConns:    5,
		ConnMaxLifetime: 10 * time.Minute,
		ConnMaxIdleTime: 2 * time.Minute,
		PingTimeout:     2 * time.Second,
	})
	if err != nil {
		t.Fatalf("OpenPool() unexpected error: %v", err)
	}
	defer db.Close()

	if db.SQL() == nil {
		t.Fatal("expected non-nil *sql.DB")
	}
	if got := db.SafeTarget(); got != "localhost:5432/pertaas?sslmode=disable" {
		t.Errorf("SafeTarget() = %q", got)
	}
}

func TestLoadMigrationsFromEmbeddedFS(t *testing.T) {
	migs, err := LoadMigrations(migrations.Files)
	if err != nil {
		t.Fatalf("LoadMigrations(migrations.Files) failed: %v", err)
	}
	if len(migs) != 13 {
		t.Fatalf("len(migs) = %d, want 13", len(migs))
	}
	if migs[0].Version != 1 || migs[0].Name != "init" {
		t.Errorf("unexpected first migration metadata: %+v", migs[0])
	}
	if migs[1].Version != 2 || migs[1].Name != "create_users_and_revoked_tokens" {
		t.Errorf("unexpected second migration metadata: %+v", migs[1])
	}
	if migs[2].Version != 3 || migs[2].Name != "create_applications_and_endpoints" {
		t.Errorf("unexpected third migration metadata: %+v", migs[2])
	}
	if migs[3].Version != 4 || migs[3].Name != "create_test_configurations" {
		t.Errorf("unexpected fourth migration metadata: %+v", migs[3])
	}
	if migs[4].Version != 5 || migs[4].Name != "create_test_jobs" {
		t.Errorf("unexpected fifth migration metadata: %+v", migs[4])
	}
	if migs[5].Version != 6 || migs[5].Name != "add_job_execution_output" {
		t.Errorf("unexpected sixth migration metadata: %+v", migs[5])
	}
	if migs[6].Version != 7 || migs[6].Name != "create_test_results" {
		t.Errorf("unexpected seventh migration metadata: %+v", migs[6])
	}
	if migs[7].Version != 8 || migs[7].Name != "add_k8s_job_tracking" {
		t.Errorf("unexpected eighth migration metadata: %+v", migs[7])
	}
	if migs[8].Version != 9 || migs[8].Name != "add_thresholds_and_evaluations" {
		t.Errorf("unexpected ninth migration metadata: %+v", migs[8])
	}
	if migs[9].Version != 10 || migs[9].Name != "create_api_tokens" {
		t.Errorf("unexpected tenth migration metadata: %+v", migs[9])
	}
	if migs[10].Version != 11 || migs[10].Name != "create_test_schedules" {
		t.Errorf("unexpected eleventh migration metadata: %+v", migs[10])
	}
	if migs[11].Version != 12 || migs[11].Name != "create_test_templates" {
		t.Errorf("unexpected twelfth migration metadata: %+v", migs[11])
	}
	if migs[12].Version != 13 || migs[12].Name != "create_distributed_test_workers" {
		t.Errorf("unexpected thirteenth migration metadata: %+v", migs[12])
	}
	for _, mig := range migs {
		if strings.TrimSpace(mig.UpSQL) == "" || strings.TrimSpace(mig.DownSQL) == "" {
			t.Errorf("expected non-empty up and down SQL in migration %06d_%s", mig.Version, mig.Name)
		}
	}
}

func TestTemplateMigrationSeedsSafeBuiltIns(t *testing.T) {
	sql, err := migrations.Files.ReadFile("000012_create_test_templates.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, name := range []string{"REST API Load", "Login API", "Product Search API", "Checkout API", "Payment API", "Stress Test", "Smoke Performance", "Endurance Test"} {
		if !strings.Contains(content, name) {
			t.Errorf("template migration missing built-in %q", name)
		}
	}
	if strings.Contains(content, "https://") || strings.Contains(content, "Bearer ") {
		t.Fatal("built-in templates must not contain target URLs or credentials")
	}
}

func TestDistributedWorkerMigrationEnforcesParentAndUniqueAllocation(t *testing.T) {
	sql, err := migrations.Files.ReadFile("000013_create_distributed_test_workers.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{"REFERENCES test_jobs(id) ON DELETE CASCADE", "UNIQUE(parent_job_id,worker_index)", "idx_distributed_workers_k8s_job", "CHECK (virtual_users > 0)"} {
		if !strings.Contains(content, required) {
			t.Errorf("distributed worker migration missing %q", required)
		}
	}
}

func TestLoadMigrationsSortsAndValidates(t *testing.T) {
	fsys := fstest.MapFS{
		"000002_second.up.sql":   {Data: []byte("SELECT 2;")},
		"000002_second.down.sql": {Data: []byte("SELECT 2;")},
		"000001_first.up.sql":    {Data: []byte("SELECT 1;")},
		"000001_first.down.sql":  {Data: []byte("SELECT 1;")},
		"README.md":              {Data: []byte("ignored")},
	}

	migs, err := LoadMigrations(fsys)
	if err != nil {
		t.Fatalf("LoadMigrations() unexpected error: %v", err)
	}
	if len(migs) != 2 {
		t.Fatalf("len(migs) = %d, want 2", len(migs))
	}
	if migs[0].Version != 1 || migs[1].Version != 2 {
		t.Errorf("migrations not sorted by version: %+v", migs)
	}
}
