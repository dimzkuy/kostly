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

func TestOwnerPropertiesEndpointRequiresAuthentication(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})

	cases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/owner/properties?limit=20&offset=0"},
		{http.MethodGet, "/api/v1/owner/properties/11111111-1111-1111-1111-111111111111"},
		{http.MethodPost, "/api/v1/owner/properties"},
		{http.MethodPatch, "/api/v1/owner/properties/11111111-1111-1111-1111-111111111111"},
		{http.MethodGet, "/api/v1/properties?limit=20&offset=0"},
		{http.MethodGet, "/api/v1/properties/11111111-1111-1111-1111-111111111111"},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code == http.StatusMethodNotAllowed {
			t.Fatalf("%s %s returned 405 METHOD_NOT_ALLOWED (body=%s)", tc.method, tc.path, rec.Body.String())
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected %s %s without token to return 401, got %d (body=%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestPropertiesRoutesRegisteredWithExpectedMethods(t *testing.T) {
	cfg := &config.Config{
		AppEnv:             "test",
		CORSAllowedOrigins: "http://localhost:8081",
		FirebaseProjectID:  "kostly-test",
	}

	r := New(cfg, nil, &stubTokenVerifier{})
	registered := make(map[string]bool)
	for _, rt := range r.Routes() {
		registered[rt.Method+" "+rt.Path] = true
	}

	expected := []string{
		"GET /api/v1/owner/properties",
		"GET /api/v1/owner/properties/:id",
		"POST /api/v1/owner/properties",
		"PATCH /api/v1/owner/properties/:id",
		"DELETE /api/v1/owner/properties/:id",
		"GET /api/v1/properties",
		"GET /api/v1/properties/:id",
		"POST /api/v1/bookings",
		"GET /api/v1/bookings",
		"PATCH /api/v1/bookings/:id/cancel",
		"GET /api/v1/owner/bookings",
		"PATCH /api/v1/owner/bookings/:id/approve",
		"PATCH /api/v1/owner/bookings/:id/reject",
		"GET /api/v1/notifications",
		"PATCH /api/v1/notifications/read-all",
		"PATCH /api/v1/notifications/:id/read",
	}
	for _, key := range expected {
		if !registered[key] {
			t.Fatalf("expected route %q to be registered in router", key)
		}
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/owner/properties", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected DELETE /api/v1/owner/properties to return 405, got %d", rec.Code)
	}
}
