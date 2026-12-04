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

func TestPatchMeEndpointRequiresAuthentication(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/me", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected PATCH /api/v1/me without token to return 401, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestUnknownRouteReturnsJSON404(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/does-not-exist", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d (body=%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct == "" || ct[:16] != "application/json" {
		t.Fatalf("expected JSON content-type, got %q (body=%s)", ct, rec.Body.String())
	}
}

func TestDisallowedMethodReturnsJSON405(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/me", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d (body=%s)", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct == "" || ct[:16] != "application/json" {
		t.Fatalf("expected JSON content-type, got %q (body=%s)", ct, rec.Body.String())
	}
}

func TestAvatarEndpointsRequireAuthentication(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})

	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		req := httptest.NewRequest(method, "/api/v1/me/avatar", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected %s /api/v1/me/avatar without token to return 401, got %d (body=%s)", method, rec.Code, rec.Body.String())
		}
	}
}

func TestFacilitiesEndpointRequiresAuthentication(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/facilities", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected GET /api/v1/facilities without token to return 401, got %d (body=%s)", rec.Code, rec.Body.String())
	}
}
