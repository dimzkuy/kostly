package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

const (
	defaultAvatarBucket          = "user-avatar"
	defaultKostPhotosBucket      = "kost-photos"
	defaultAvatarSignedURLTTLSec = 900
	maxAvatarSignedURLTTLSec     = 3600
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	AppEnv      string
	AppPort     string
	DatabaseURL string

	FirebaseProjectID       string
	FirebaseCredentialsFile string
	FirebaseCheckRevoked    bool

	SupabaseURL                  string
	SupabaseServiceRoleKey       string
	SupabaseAvatarBucket         string
	SupabaseKostPhotosBucket     string
	SupabaseAvatarSignedURLTTL   time.Duration
	supabaseAvatarSignedTTLInput string

	CORSAllowedOrigins string
}

// Load reads environment variables and returns a validated Config.
// It loads a .env file if present but does not fail if the file is missing.
// A malformed .env file (as opposed to a missing one) is treated as an error.
func Load() (*Config, error) {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		// godotenv returns a plain error message for missing files; only surface
		// actual parse/IO failures, not "file not found".
		if !strings.Contains(err.Error(), "no such file") {
			return nil, fmt.Errorf("loading .env file: %w", err)
		}
	}

	cfg := &Config{
		AppEnv:                       getEnv("APP_ENV", "development"),
		AppPort:                      getEnv("APP_PORT", "8080"),
		DatabaseURL:                  os.Getenv("DATABASE_URL"),
		FirebaseProjectID:            os.Getenv("FIREBASE_PROJECT_ID"),
		FirebaseCredentialsFile:      os.Getenv("FIREBASE_CREDENTIALS_FILE"),
		FirebaseCheckRevoked:         strings.EqualFold(os.Getenv("FIREBASE_CHECK_REVOKED"), "true"),
		SupabaseURL:                  strings.TrimRight(strings.TrimSpace(os.Getenv("SUPABASE_URL")), "/"),
		SupabaseServiceRoleKey:       strings.TrimSpace(os.Getenv("SUPABASE_SERVICE_ROLE_KEY")),
		SupabaseAvatarBucket:         getEnv("SUPABASE_AVATAR_BUCKET", defaultAvatarBucket),
		SupabaseKostPhotosBucket:     getEnv("SUPABASE_KOST_PHOTOS_BUCKET", defaultKostPhotosBucket),
		supabaseAvatarSignedTTLInput: strings.TrimSpace(os.Getenv("SUPABASE_AVATAR_SIGNED_URL_TTL_SECONDS")),
		CORSAllowedOrigins:           getEnv("CORS_ALLOWED_ORIGINS", "http://localhost:8081"),
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// validate collects all missing required variables and returns them in one error.
func (c *Config) validate() error {
	var missing []string

	if c.DatabaseURL == "" {
		missing = append(missing, "DATABASE_URL")
	}
	if c.FirebaseProjectID == "" {
		missing = append(missing, "FIREBASE_PROJECT_ID")
	}

	if len(missing) > 0 {
		return fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}

	if c.FirebaseCredentialsFile != "" {
		info, err := os.Stat(c.FirebaseCredentialsFile)
		if err != nil {
			return fmt.Errorf("invalid FIREBASE_CREDENTIALS_FILE: %w", err)
		}
		if info.IsDir() {
			return fmt.Errorf("invalid FIREBASE_CREDENTIALS_FILE: path points to a directory")
		}
	}

	if c.SupabaseURL != "" {
		parsed, err := url.ParseRequestURI(c.SupabaseURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("invalid SUPABASE_URL: must be a valid http or https URL")
		}
	}

	ttlSec := defaultAvatarSignedURLTTLSec
	if c.supabaseAvatarSignedTTLInput != "" {
		parsedTTL, err := strconv.Atoi(c.supabaseAvatarSignedTTLInput)
		if err != nil || parsedTTL <= 0 || parsedTTL > maxAvatarSignedURLTTLSec {
			return fmt.Errorf("invalid SUPABASE_AVATAR_SIGNED_URL_TTL_SECONDS: must be between 1 and %d", maxAvatarSignedURLTTLSec)
		}
		ttlSec = parsedTTL
	}
	c.SupabaseAvatarSignedURLTTL = time.Duration(ttlSec) * time.Second

	return nil
}

// StorageConfigured reports whether Supabase Storage credentials are configured.
func (c *Config) StorageConfigured() bool {
	return c != nil && c.SupabaseURL != "" && c.SupabaseServiceRoleKey != "" && c.SupabaseAvatarBucket != ""
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}
