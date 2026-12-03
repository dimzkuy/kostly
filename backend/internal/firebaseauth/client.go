package firebaseauth

import (
	"context"
	"errors"
	"fmt"
	"os"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/auth"
	"github.com/dimzkuy/kostly/internal/config"
	"google.golang.org/api/option"
)

// NewAuthClient initializes a Firebase App and returns a reusable Firebase Auth client.
// It prefers Application Default Credentials (ADC) when FIREBASE_CREDENTIALS_FILE is empty,
// and supports a local service account JSON path when configured.
func NewAuthClient(ctx context.Context, cfg *config.Config) (*auth.Client, error) {
	if cfg == nil {
		return nil, errors.New("config is required")
	}
	if cfg.FirebaseProjectID == "" {
		return nil, errors.New("FIREBASE_PROJECT_ID is required")
	}

	fbCfg := &firebase.Config{
		ProjectID: cfg.FirebaseProjectID,
	}

	var opts []option.ClientOption
	if cfg.FirebaseCredentialsFile != "" {
		info, err := os.Stat(cfg.FirebaseCredentialsFile)
		if err != nil {
			return nil, fmt.Errorf("checking firebase credentials file: %w", err)
		}
		if info.IsDir() {
			return nil, errors.New("firebase credentials path points to a directory")
		}
		opts = append(opts, option.WithCredentialsFile(cfg.FirebaseCredentialsFile))
	}

	app, err := firebase.NewApp(ctx, fbCfg, opts...)
	if err != nil {
		return nil, fmt.Errorf("initializing firebase app: %w", err)
	}

	client, err := app.Auth(ctx)
	if err != nil {
		return nil, fmt.Errorf("initializing firebase auth client: %w", err)
	}

	return client, nil
}
