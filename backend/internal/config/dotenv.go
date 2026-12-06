package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/joho/godotenv"
)

// DefaultDotEnvPaths returns the candidate .env locations checked during local development.
func DefaultDotEnvPaths() []string {
	return []string{
		".env",
		filepath.Join("backend", ".env"),
	}
}

// LoadDotEnv loads environment variables from the first existing .env file in paths
// (or DefaultDotEnvPaths when no paths are provided) without overriding existing OS variables.
// Missing files are ignored so production environments using native env vars work cleanly.
func LoadDotEnv(paths ...string) error {
	candidates := paths
	if len(candidates) == 0 {
		candidates = DefaultDotEnvPaths()
	}

	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("failed to inspect env file %s: %w", candidate, err)
		}
		if info.IsDir() {
			continue
		}

		if err := godotenv.Load(candidate); err != nil {
			return fmt.Errorf("failed to parse env file %s", candidate)
		}
		return nil
	}

	return nil
}
