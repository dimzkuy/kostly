package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dimzkuy/kostly/internal/config"
	"github.com/dimzkuy/kostly/internal/middleware"
)

type stubTokenVerifier struct{}

func (s *stubTokenVerifier) Verify(_ context.Context, _ string) (*middleware.VerifiedClaims, error) {
	return nil, errors.New("invalid token")
}

func TestHealthEndpointRemainsPublic(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected /health to return 200, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestMeEndpointRequiresAuthentication(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected /api/v1/me without token to return 401, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestProvisionEndpointRequiresAuthentication(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/provision", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected /api/v1/auth/provision without token to return 401, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}
