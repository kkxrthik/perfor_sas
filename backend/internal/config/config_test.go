package config

import (
	"reflect"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("SERVICE_NAME", "")
	t.Setenv("CORS_ALLOWED_ORIGINS", "")
	t.Setenv("SHUTDOWN_TIMEOUT", "")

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
}

func TestLoadCustomValues(t *testing.T) {
	t.Setenv("PORT", "9090")
	t.Setenv("APP_ENV", "production")
	t.Setenv("SERVICE_NAME", "pertaas-api")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://app.pertaas.io, http://localhost:3000")
	t.Setenv("SHUTDOWN_TIMEOUT", "25s")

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
}
