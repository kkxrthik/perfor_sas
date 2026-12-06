package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("SERVICE_NAME", "")
	t.Setenv("CORS_ALLOWED_ORIGINS", "")
	t.Setenv("SHUTDOWN_TIMEOUT", "")
	t.Setenv("DB_HOST", "")
	t.Setenv("DB_PORT", "")
	t.Setenv("DB_NAME", "")
	t.Setenv("DB_USER", "")
	t.Setenv("DB_PASSWORD", "")
	t.Setenv("DB_SSLMODE", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Port != "8080" {
		t.Errorf("Port = %q, want %q", cfg.Port, "8080")
	}
	if cfg.AppEnv != "development" {
		t.Errorf("AppEnv = %q, want %q", cfg.AppEnv, "development")
	}
	if cfg.ServiceName != "pertaas-backend" {
		t.Errorf("ServiceName = %q, want %q", cfg.ServiceName, "pertaas-backend")
	}
	if want := []string{"http://localhost:5173"}; !reflect.DeepEqual(cfg.CORSAllowedOrigins, want) {
		t.Errorf("CORSAllowedOrigins = %v, want %v", cfg.CORSAllowedOrigins, want)
	}
	if cfg.ShutdownTimeout != 10*time.Second {
		t.Errorf("ShutdownTimeout = %v, want %v", cfg.ShutdownTimeout, 10*time.Second)
	}
	if cfg.DB.Host != "localhost" || cfg.DB.Port != "5432" || cfg.DB.Name != "pertaas" || cfg.DB.SSLMode != "disable" {
		t.Errorf("unexpected default DB config: %+v", cfg.DB)
	}
	if cfg.DB.User != "" || cfg.DB.Password != "" {
		t.Errorf("expected empty default DB credentials, got non-empty values")
	}
	if cfg.DB.MaxOpenConns != 25 || cfg.DB.MaxIdleConns != 10 {
		t.Errorf("unexpected pool defaults: open=%d idle=%d", cfg.DB.MaxOpenConns, cfg.DB.MaxIdleConns)
	}
}

func TestLoadCustomValues(t *testing.T) {
	t.Setenv("PORT", "9090")
	t.Setenv("APP_ENV", "production")
	t.Setenv("SERVICE_NAME", "pertaas-api")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://app.pertaas.io, http://localhost:3000")
	t.Setenv("SHUTDOWN_TIMEOUT", "25s")
	t.Setenv("DB_HOST", "pg.internal")
	t.Setenv("DB_PORT", "5433")
	t.Setenv("DB_NAME", "pertaas_prod")
	t.Setenv("DB_USER", "svc_user")
	t.Setenv("DB_PASSWORD", "s3cr3t!#")
	t.Setenv("DB_SSLMODE", "require")
	t.Setenv("DB_MAX_OPEN_CONNS", "40")
	t.Setenv("DB_MAX_IDLE_CONNS", "15")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Port != "9090" {
		t.Errorf("Port = %q, want %q", cfg.Port, "9090")
	}
	if cfg.AppEnv != "production" {
		t.Errorf("AppEnv = %q, want %q", cfg.AppEnv, "production")
	}
	if cfg.ServiceName != "pertaas-api" {
		t.Errorf("ServiceName = %q, want %q", cfg.ServiceName, "pertaas-api")
	}
	wantOrigins := []string{"https://app.pertaas.io", "http://localhost:3000"}
	if !reflect.DeepEqual(cfg.CORSAllowedOrigins, wantOrigins) {
		t.Errorf("CORSAllowedOrigins = %v, want %v", cfg.CORSAllowedOrigins, wantOrigins)
	}
	if cfg.ShutdownTimeout != 25*time.Second {
		t.Errorf("ShutdownTimeout = %v, want %v", cfg.ShutdownTimeout, 25*time.Second)
	}
	if cfg.DB.Host != "pg.internal" || cfg.DB.Port != "5433" || cfg.DB.Name != "pertaas_prod" || cfg.DB.SSLMode != "require" {
		t.Errorf("unexpected custom DB config: %+v", cfg.DB)
	}
	if cfg.DB.MaxOpenConns != 40 || cfg.DB.MaxIdleConns != 15 {
		t.Errorf("unexpected pool settings: open=%d idle=%d", cfg.DB.MaxOpenConns, cfg.DB.MaxIdleConns)
	}
}

func TestDatabaseConfigRedactionAndValidation(t *testing.T) {
	dbCfg := DatabaseConfig{
		Host:     "localhost",
		Port:     "5432",
		Name:     "pertaas",
		User:     "secret_user",
		Password: "super_secret_password",
		SSLMode:  "disable",
	}

	if err := dbCfg.ValidateCredentials(); err != nil {
		t.Fatalf("ValidateCredentials() unexpected error: %v", err)
	}

	formatted := fmt.Sprintf("%v %#v", dbCfg, dbCfg)
	if strings.Contains(formatted, "secret_user") || strings.Contains(formatted, "super_secret_password") {
		t.Fatalf("DatabaseConfig formatting leaked credentials: %s", formatted)
	}

	if safe := dbCfg.SafeTarget(); safe != "localhost:5432/pertaas?sslmode=disable" {
		t.Errorf("SafeTarget() = %q", safe)
	}

	missingCreds := DatabaseConfig{Host: "localhost", Port: "5432", Name: "pertaas"}
	if err := missingCreds.ValidateCredentials(); err == nil {
		t.Fatal("expected error for missing DB_USER and DB_PASSWORD")
	}
}

func TestLoadValidationErrors(t *testing.T) {
	t.Run("invalid port", func(t *testing.T) {
		t.Setenv("PORT", "not-a-port")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for invalid PORT, got nil")
		}
	})

	t.Run("out of range port", func(t *testing.T) {
		t.Setenv("PORT", "70000")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for out-of-range PORT, got nil")
		}
	})

	t.Run("invalid shutdown timeout", func(t *testing.T) {
		t.Setenv("PORT", "8080")
		t.Setenv("SHUTDOWN_TIMEOUT", "-5s")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for non-positive SHUTDOWN_TIMEOUT, got nil")
		}
	})

	t.Run("invalid db port", func(t *testing.T) {
		t.Setenv("PORT", "8080")
		t.Setenv("SHUTDOWN_TIMEOUT", "10s")
		t.Setenv("DB_PORT", "invalid")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for invalid DB_PORT, got nil")
		}
	})

	t.Run("invalid db sslmode", func(t *testing.T) {
		t.Setenv("PORT", "8080")
		t.Setenv("SHUTDOWN_TIMEOUT", "10s")
		t.Setenv("DB_PORT", "5432")
		t.Setenv("DB_SSLMODE", "invalid-mode")
		if _, err := Load(); err == nil {
			t.Fatal("expected error for invalid DB_SSLMODE, got nil")
		}
	})
}

func TestAuthConfigValidationAndRedaction(t *testing.T) {
	authCfg := AuthConfig{
		JWTSecret:  "super-secret-jwt-signing-key-32-chars",
		JWTExpiry:  12 * time.Hour,
		JWTIssuer:  "pertaas",
		BcryptCost: 12,
	}

	if err := authCfg.Validate(); err != nil {
		t.Fatalf("AuthConfig.Validate() unexpected error: %v", err)
	}

	formatted := fmt.Sprintf("%v %#v", authCfg, authCfg)
	if strings.Contains(formatted, "super-secret-jwt-signing-key-32-chars") {
		t.Fatalf("AuthConfig formatting leaked JWT secret: %s", formatted)
	}

	if err := (AuthConfig{JWTSecret: "too-short", JWTExpiry: time.Hour}).Validate(); err == nil {
		t.Fatal("expected error for short JWT_SECRET")
	}
}

func TestTestLimitsConfigDefaultsAndRedaction(t *testing.T) {
	t.Setenv("MAX_VIRTUAL_USERS", "")
	t.Setenv("MAX_TEST_DURATION_SECONDS", "")
	t.Setenv("MAX_REQUEST_TIMEOUT_SECONDS", "")
	t.Setenv("MAX_REQUEST_SIZE_BYTES", "")
	t.Setenv("TEST_AUTH_ENCRYPTION_KEY", "my-super-secret-aes-key-32-chars!!")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.TestLimits.MaxVirtualUsers != 100 || cfg.TestLimits.MaxTestDurationSeconds != 300 || cfg.TestLimits.MaxRequestTimeoutSeconds != 60 || cfg.TestLimits.MaxRequestSizeBytes != 1048576 {
		t.Errorf("unexpected default limits: %+v", cfg.TestLimits)
	}

	formatted := fmt.Sprintf("%v %#v", cfg.TestLimits, cfg.TestLimits)
	if strings.Contains(formatted, "my-super-secret-aes-key-32-chars!!") {
		t.Fatalf("TestLimitsConfig formatting leaked encryption key: %s", formatted)
	}

	t.Setenv("MAX_VIRTUAL_USERS", "0")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for MAX_VIRTUAL_USERS=0")
	}
}
