package facilities

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	fbauth "firebase.google.com/go/v4/auth"
	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const testFirebaseProjectID = "kostly-test-project"

type mockFirebaseClient struct {
	tokens map[string]*fbauth.Token
}

func (m *mockFirebaseClient) VerifyIDToken(_ context.Context, idToken string) (*fbauth.Token, error) {
	if tok, ok := m.tokens[idToken]; ok {
		return tok, nil
	}
	return nil, errors.New("invalid firebase token")
}

func (m *mockFirebaseClient) VerifyIDTokenAndCheckRevoked(ctx context.Context, idToken string) (*fbauth.Token, error) {
	return m.VerifyIDToken(ctx, idToken)
}

type mockProfileRepo struct {
	profiles map[string]*middleware.Profile
}

func (m *mockProfileRepo) GetProfileByFirebaseUID(_ context.Context, firebaseUID string) (*middleware.Profile, error) {
	p, ok := m.profiles[firebaseUID]
	if !ok {
		return nil, middleware.ErrProfileNotFound
	}
	return p, nil
}

type mockFacilitiesRepo struct {
	items []Facility
	err   error
}

func (m *mockFacilitiesRepo) List(_ context.Context) ([]Facility, error) {
	if m.err != nil {
		return nil, m.err
	}
	if m.items == nil {
		return []Facility{}, nil
	}
	return m.items, nil
}

func setupTestRouter(repo Repository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	const ownerUID = "fb-facilities-owner"
	fbClient := &mockFirebaseClient{
		tokens: map[string]*fbauth.Token{
			"valid-token": {
				UID:      ownerUID,
				Audience: testFirebaseProjectID,
				Issuer:   "https://securetoken.google.com/" + testFirebaseProjectID,
				Claims:   map[string]any{"email_verified": true},
			},
		},
	}
	mwRepo := &mockProfileRepo{
		profiles: map[string]*middleware.Profile{
			ownerUID: {ID: uuid.New(), Role: middleware.RoleOwner, IsActive: true},
		},
	}

	verifier := middleware.NewFirebaseTokenVerifier(fbClient, testFirebaseProjectID, false)
	protected := r.Group("/api/v1")
	protected.Use(middleware.RequireVerifiedUser(verifier, mwRepo))

	h := NewHandler(NewService(repo))
	protected.GET("/facilities", h.List)
	return r
}

func TestListFacilitiesEndpoint(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	fac1 := uuid.New()
	fac2 := uuid.New()

	t.Run("unauthenticated request returns 401", func(t *testing.T) {
		r := setupTestRouter(&mockFacilitiesRepo{})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/facilities", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("returns facilities list wrapped in data envelope", func(t *testing.T) {
		r := setupTestRouter(&mockFacilitiesRepo{
			items: []Facility{
				{ID: fac1, Name: "AC", CreatedAt: now},
				{ID: fac2, Name: "WiFi", CreatedAt: now},
			},
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/facilities", nil)
		req.Header.Set("Authorization", "Bearer valid-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data []FacilityItem `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(env.Data) != 2 || env.Data[0].ID != fac1 || env.Data[0].Name != "AC" || env.Data[1].Name != "WiFi" {
			t.Fatalf("unexpected facilities payload: %+v", env.Data)
		}
	})

	t.Run("empty facilities table returns empty JSON array not null", func(t *testing.T) {
		r := setupTestRouter(&mockFacilitiesRepo{items: []Facility{}})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/facilities", nil)
		req.Header.Set("Authorization", "Bearer valid-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if rec.Body.String() != `{"data":[]}` {
			t.Fatalf("expected {\"data\":[]}, got %s", rec.Body.String())
		}
	})

	t.Run("repository error returns 500 INTERNAL_ERROR", func(t *testing.T) {
		r := setupTestRouter(&mockFacilitiesRepo{err: errors.New("db query failed")})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/facilities", nil)
		req.Header.Set("Authorization", "Bearer valid-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})
}
