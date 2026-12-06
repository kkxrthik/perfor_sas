package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDotEnvLoadsUnsetVariablesAndPreservesOSEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")

	content := "PERTAAS_TEST_FROM_FILE=file_value\nPERTAAS_TEST_EXISTING=from_file\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatalf("failed to write temp .env: %v", err)
	}

	// Ensure PERTAAS_TEST_FROM_FILE is not set in OS env.
	origUnset, hadUnset := os.LookupEnv("PERTAAS_TEST_FROM_FILE")
	_ = os.Unsetenv("PERTAAS_TEST_FROM_FILE")
	t.Cleanup(func() {
		if hadUnset {
			_ = os.Setenv("PERTAAS_TEST_FROM_FILE", origUnset)
		} else {
			_ = os.Unsetenv("PERTAAS_TEST_FROM_FILE")
		}
	})

	// Set PERTAAS_TEST_EXISTING in OS env so LoadDotEnv must not override it.
	t.Setenv("PERTAAS_TEST_EXISTING", "os_value")

	if err := LoadDotEnv(envPath); err != nil {
		t.Fatalf("LoadDotEnv() unexpected error: %v", err)
	}

	if got := os.Getenv("PERTAAS_TEST_FROM_FILE"); got != "file_value" {
		t.Errorf("PERTAAS_TEST_FROM_FILE = %q, want %q", got, "file_value")
	}
	if got := os.Getenv("PERTAAS_TEST_EXISTING"); got != "os_value" {
		t.Errorf("PERTAAS_TEST_EXISTING = %q, want %q (OS env must not be overridden)", got, "os_value")
	}
}

func TestLoadDotEnvIgnoresMissingFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.env")
	if err := LoadDotEnv(missing); err != nil {
		t.Fatalf("LoadDotEnv() on missing file returned error: %v", err)
	}
}

func TestLoadDotEnvParseErrorDoesNotLeakSecrets(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	// Unclosed quote triggers godotenv parse error.
	if err := os.WriteFile(envPath, []byte("DB_PASSWORD=\"super_secret_value\n"), 0o600); err != nil {
		t.Fatalf("failed to write temp .env: %v", err)
	}

	err := LoadDotEnv(envPath)
	if err == nil {
		t.Fatal("expected parse error for malformed .env, got nil")
	}
	if strings.Contains(err.Error(), "super_secret_value") {
		t.Fatalf("LoadDotEnv error leaked secret value: %v", err)
	}
}
