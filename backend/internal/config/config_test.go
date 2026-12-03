package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigValidate(t *testing.T) {
	t.Run("missing required fields returns combined error", func(t *testing.T) {
		cfg := &Config{}
		err := cfg.validate()
		if err == nil {
			t.Fatal("expected validation error, got nil")
		}
		if !strings.Contains(err.Error(), "DATABASE_URL") || !strings.Contains(err.Error(), "FIREBASE_PROJECT_ID") {
			t.Fatalf("expected error to mention DATABASE_URL and FIREBASE_PROJECT_ID, got %v", err)
		}
	})

	t.Run("valid without credentials file uses ADC", func(t *testing.T) {
		cfg := &Config{
			DatabaseURL:       "postgresql://localhost/kostly",
			FirebaseProjectID: "kostly-dev",
		}
		if err := cfg.validate(); err != nil {
			t.Fatalf("expected valid config, got %v", err)
		}
	})

	t.Run("nonexistent credentials file fails validation", func(t *testing.T) {
		cfg := &Config{
			DatabaseURL:             "postgresql://localhost/kostly",
			FirebaseProjectID:       "kostly-dev",
			FirebaseCredentialsFile: filepath.Join(t.TempDir(), "missing.json"),
		}
		err := cfg.validate()
		if err == nil {
			t.Fatal("expected error for missing credentials file")
		}
	})

	t.Run("directory credentials path fails validation", func(t *testing.T) {
		cfg := &Config{
			DatabaseURL:             "postgresql://localhost/kostly",
			FirebaseProjectID:       "kostly-dev",
			FirebaseCredentialsFile: t.TempDir(),
		}
		err := cfg.validate()
		if err == nil {
			t.Fatal("expected error for directory credentials path")
		}
	})

	t.Run("existing credentials file passes validation", func(t *testing.T) {
		credPath := filepath.Join(t.TempDir(), "service-account.json")
		if err := os.WriteFile(credPath, []byte(`{}`), 0o600); err != nil {
			t.Fatalf("writing temp credentials file: %v", err)
		}
		cfg := &Config{
			DatabaseURL:             "postgresql://localhost/kostly",
			FirebaseProjectID:       "kostly-dev",
			FirebaseCredentialsFile: credPath,
		}
		if err := cfg.validate(); err != nil {
			t.Fatalf("expected valid config with credentials file, got %v", err)
		}
	})
}
