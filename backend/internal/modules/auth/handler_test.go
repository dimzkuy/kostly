package auth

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

type mockAuthRepo struct {
	profiles map[uuid.UUID]*Profile
	err      error
	lastID   uuid.UUID
}

func (m *mockAuthRepo) GetByID(_ context.Context, userID uuid.UUID) (*Profile, error) {
	m.lastID = userID
	if m.err != nil {
		return nil, m.err
	}
	p, ok := m.profiles[userID]
	if !ok {
		return nil, ErrProfileNotFound
	}
	return p, nil
}

type mockMiddlewareProfileRepo struct {
	profiles map[string]*middleware.Profile
}

func (m *mockMiddlewareProfileRepo) GetProfileByFirebaseUID(_ context.Context, firebaseUID string) (*middleware.Profile, error) {
	p, ok := m.profiles[firebaseUID]
	if !ok {
		return nil, middleware.ErrProfileNotFound
	}
	return p, nil
}

func setupTestEngine(fbClient middleware.FirebaseTokenClient, mwRepo middleware.ProfileRepository, authRepo Repository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	verifier := middleware.NewFirebaseTokenVerifier(fbClient, testFirebaseProjectID, false)
	protected := r.Group("/api/v1")
	protected.Use(middleware.RequireVerifiedUser(verifier, mwRepo))

	svc := NewService(authRepo)
	h := NewHandler(svc)
	protected.GET("/me", h.GetMe)

	return r
}

func strPtr(s string) *string {
	return &s
}

func firebaseToken(uid string, emailVerified bool) *fbauth.Token {
	return &fbauth.Token{
		UID:      uid,
		Audience: testFirebaseProjectID,
		Issuer:   "https://securetoken.google.com/" + testFirebaseProjectID,
		Claims: map[string]any{
			"email_verified": emailVerified,
		},
	}
}

func TestGetMeEndpoint(t *testing.T) {
	ownerID := uuid.New()
	tenantID := uuid.New()
	missingProfileID := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)

	const (
		ownerUID   = "fb-owner-uid"
		tenantUID  = "fb-tenant-uid"
		missingUID = "fb-missing-uid"
	)

	fbClient := &mockFirebaseClient{
		tokens: map[string]*fbauth.Token{
			"owner-token":   firebaseToken(ownerUID, true),
			"tenant-token":  firebaseToken(tenantUID, true),
			"missing-token": firebaseToken(missingUID, true),
		},
	}

	mwRepo := &mockMiddlewareProfileRepo{
		profiles: map[string]*middleware.Profile{
			ownerUID:   {ID: ownerID, Role: middleware.RoleOwner, IsActive: true},
			tenantUID:  {ID: tenantID, Role: middleware.RoleTenant, IsActive: true},
			missingUID: {ID: missingProfileID, Role: middleware.RoleTenant, IsActive: true},
		},
	}

	authRepo := &mockAuthRepo{
		profiles: map[uuid.UUID]*Profile{
			ownerID: {
				ID:         ownerID,
				Role:       "OWNER",
				FullName:   "Owner Kost",
				Phone:      strPtr("+628111111111"),
				AvatarPath: strPtr("avatars/owner.jpg"),
				IsActive:   true,
				CreatedAt:  now,
				UpdatedAt:  now,
			},
			tenantID: {
				ID:        tenantID,
				Role:      "TENANT",
				FullName:  "Tenant Kost",
				IsActive:  true,
				CreatedAt: now,
				UpdatedAt: now,
			},
		},
	}

	r := setupTestEngine(fbClient, mwRepo, authRepo)

	t.Run("valid OWNER token returns 200 with full profile contract", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var envelope struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decoding response: %v", err)
		}

		if envelope.Data.ID != ownerID {
			t.Fatalf("expected profile UUID %s, got %s", ownerID, envelope.Data.ID)
		}
		if envelope.Data.Role != "OWNER" || envelope.Data.FullName != "Owner Kost" || !envelope.Data.EmailVerified || !envelope.Data.IsActive {
			t.Fatalf("unexpected MeResponse: %+v", envelope.Data)
		}
		if envelope.Data.Phone == nil || *envelope.Data.Phone != "+628111111111" {
			t.Fatalf("expected phone, got %v", envelope.Data.Phone)
		}
	})

	t.Run("valid TENANT token returns 200 with tenant profile", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		req.Header.Set("Authorization", "Bearer tenant-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var envelope struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decoding response: %v", err)
		}

		if envelope.Data.ID != tenantID || envelope.Data.Role != "TENANT" {
			t.Fatalf("unexpected MeResponse: %+v", envelope.Data)
		}
	})

	t.Run("missing auth header returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})

	t.Run("missing profile in auth repository returns 404", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		req.Header.Set("Authorization", "Bearer missing-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})
}
