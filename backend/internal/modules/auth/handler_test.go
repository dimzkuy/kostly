package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fbauth "firebase.google.com/go/v4/auth"
	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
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
	profiles       map[uuid.UUID]*Profile
	byFirebaseUID  map[string]*Profile
	err            error
	lastID         uuid.UUID
	provisionCalls int
	simulateRace   bool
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

func (m *mockAuthRepo) GetByFirebaseUID(_ context.Context, firebaseUID string) (*Profile, error) {
	if m.err != nil {
		return nil, m.err
	}
	if m.byFirebaseUID != nil {
		if p, ok := m.byFirebaseUID[firebaseUID]; ok {
			return p, nil
		}
	}
	return nil, ErrProfileNotFound
}

func (m *mockAuthRepo) Provision(_ context.Context, id uuid.UUID, firebaseUID, role, fullName string) (*Profile, bool, error) {
	m.provisionCalls++
	if m.err != nil {
		return nil, false, m.err
	}
	if m.byFirebaseUID == nil {
		m.byFirebaseUID = make(map[string]*Profile)
	}
	if m.profiles == nil {
		m.profiles = make(map[uuid.UUID]*Profile)
	}
	if existing, ok := m.byFirebaseUID[firebaseUID]; ok {
		return existing, false, nil
	}
	now := time.Now().UTC().Truncate(time.Second)
	uidCopy := firebaseUID
	p := &Profile{
		ID:          id,
		FirebaseUID: &uidCopy,
		Role:        role,
		FullName:    fullName,
		IsActive:    true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	m.profiles[id] = p
	m.byFirebaseUID[firebaseUID] = p
	if m.simulateRace {
		return p, false, nil
	}
	return p, true, nil
}

func (m *mockAuthRepo) UpdateProfile(
	_ context.Context,
	userID uuid.UUID,
	updateFullName bool,
	fullName string,
	updatePhone bool,
	phone *string,
) (*Profile, error) {
	if m.err != nil {
		return nil, m.err
	}
	p, ok := m.profiles[userID]
	if !ok {
		return nil, ErrProfileNotFound
	}
	updated := *p
	if updateFullName {
		updated.FullName = fullName
	}
	if updatePhone {
		updated.Phone = phone
	}
	updated.UpdatedAt = time.Now().UTC().Truncate(time.Second)
	m.profiles[userID] = &updated
	return &updated, nil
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
	api := r.Group("/api/v1")

	svc := NewService(authRepo)
	h := NewHandler(svc)
	api.POST("/auth/provision", middleware.RequireFirebaseToken(verifier), h.Provision)

	protected := api.Group("")
	protected.Use(middleware.RequireVerifiedUser(verifier, mwRepo))
	protected.GET("/me", h.GetMe)
	protected.PATCH("/me", h.UpdateMe)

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

func TestProvisionEndpoint(t *testing.T) {
	const (
		newOwnerUID  = "fb-new-owner-uid"
		newTenantUID = "fb-new-tenant-uid"
		inactiveUID  = "fb-inactive-uid"
	)

	fbClient := &mockFirebaseClient{
		tokens: map[string]*fbauth.Token{
			"new-owner-token":  firebaseToken(newOwnerUID, false),
			"new-tenant-token": firebaseToken(newTenantUID, true),
			"inactive-token":   firebaseToken(inactiveUID, true),
		},
	}

	authRepo := &mockAuthRepo{
		profiles:      make(map[uuid.UUID]*Profile),
		byFirebaseUID: make(map[string]*Profile),
	}

	// Dynamic middleware repo backed by the same authRepo so GET /api/v1/me works right after provisioning.
	mwRepo := &dynamicMiddlewareRepo{repo: authRepo}

	inactiveID := uuid.New()
	inactiveUIDCopy := inactiveUID
	authRepo.profiles[inactiveID] = &Profile{
		ID:          inactiveID,
		FirebaseUID: &inactiveUIDCopy,
		Role:        "TENANT",
		FullName:    "Inactive User",
		IsActive:    false,
	}
	authRepo.byFirebaseUID[inactiveUID] = authRepo.profiles[inactiveID]

	r := setupTestEngine(fbClient, mwRepo, authRepo)

	t.Run("invalid or missing token returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/provision", strings.NewReader(`{"role":"OWNER","full_name":"Budi"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer bad-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid role returns 400 VALIDATION_ERROR", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/provision", strings.NewReader(`{"role":"ADMIN","full_name":"Budi Santoso"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer new-owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid full_name returns 400 VALIDATION_ERROR", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/provision", strings.NewReader(`{"role":"TENANT","full_name":"A"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer new-tenant-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("new OWNER profile creates UUID and ignores spoofed body UID", func(t *testing.T) {
		body := bytes.NewBufferString(`{"role":"OWNER","full_name":"  Siti Aminah  ","firebase_uid":"spoofed-uid","id":"00000000-0000-0000-0000-000000000000"}`)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/provision", body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer new-owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201 Created, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if env.Data.ID == uuid.Nil || env.Data.ID.String() == "00000000-0000-0000-0000-000000000000" {
			t.Fatalf("expected generated non-nil UUID, got %s", env.Data.ID)
		}
		if env.Data.Role != "OWNER" || env.Data.FullName != "Siti Aminah" {
			t.Fatalf("unexpected provisioned profile: %+v", env.Data)
		}
		if _, ok := authRepo.byFirebaseUID["spoofed-uid"]; ok {
			t.Fatal("spoofed firebase_uid from body must never be stored")
		}
		if _, ok := authRepo.byFirebaseUID[newOwnerUID]; !ok {
			t.Fatal("expected profile to be mapped to verified token firebase_uid")
		}
	})

	t.Run("duplicate UID is idempotent and cannot change role", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/provision", strings.NewReader(`{"role":"TENANT","full_name":"Different Name"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer new-owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK on idempotent replay, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if env.Data.Role != "OWNER" || env.Data.FullName != "Siti Aminah" {
			t.Fatalf("existing role/name must remain unchanged, got %+v", env.Data)
		}
		if authRepo.provisionCalls != 1 {
			t.Fatalf("expected Provision insert to be called once, got %d", authRepo.provisionCalls)
		}
	})

	t.Run("new TENANT profile works with GET /api/v1/me immediately after provisioning", func(t *testing.T) {
		provReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/provision", strings.NewReader(`{"role":"TENANT","full_name":"Andi Pratama"}`))
		provReq.Header.Set("Content-Type", "application/json")
		provReq.Header.Set("Authorization", "Bearer new-tenant-token")
		provRec := httptest.NewRecorder()
		r.ServeHTTP(provRec, provReq)

		if provRec.Code != http.StatusCreated {
			t.Fatalf("expected 201 Created, got %d (body=%s)", provRec.Code, provRec.Body.String())
		}

		var provEnv struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(provRec.Body.Bytes(), &provEnv); err != nil {
			t.Fatalf("decoding provision response: %v", err)
		}

		meReq := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		meReq.Header.Set("Authorization", "Bearer new-tenant-token")
		meRec := httptest.NewRecorder()
		r.ServeHTTP(meRec, meReq)

		if meRec.Code != http.StatusOK {
			t.Fatalf("expected GET /api/v1/me to return 200, got %d (body=%s)", meRec.Code, meRec.Body.String())
		}

		var meEnv struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(meRec.Body.Bytes(), &meEnv); err != nil {
			t.Fatalf("decoding me response: %v", err)
		}
		if meEnv.Data.ID != provEnv.Data.ID || meEnv.Data.Role != "TENANT" || !meEnv.Data.EmailVerified {
			t.Fatalf("expected /api/v1/me to match provisioned profile, got %+v", meEnv.Data)
		}
	})

	t.Run("inactive existing profile returns 403 FORBIDDEN", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/provision", strings.NewReader(`{"role":"TENANT","full_name":"Inactive User"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer inactive-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 Forbidden, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("database foreign key violation returns 500 and logs safe diagnostics without token", func(t *testing.T) {
		const fkUID = "fb-fk-error-uid"
		fkClient := &mockFirebaseClient{
			tokens: map[string]*fbauth.Token{
				"secret-bearer-token-do-not-log": firebaseToken(fkUID, false),
			},
		}
		fkRepo := &mockAuthRepo{
			err: &pgconn.PgError{
				Code:           "23503",
				ConstraintName: "profiles_id_fkey",
				Message:        `insert or update on table "profiles" violates foreign key constraint "profiles_id_fkey"`,
			},
		}
		fkRouter := setupTestEngine(fkClient, &dynamicMiddlewareRepo{repo: fkRepo}, fkRepo)

		var logBuf bytes.Buffer
		prevOut := log.Writer()
		log.SetOutput(&logBuf)
		defer log.SetOutput(prevOut)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/provision", strings.NewReader(`{"role":"TENANT","full_name":"Test User"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer secret-bearer-token-do-not-log")
		rec := httptest.NewRecorder()
		fkRouter.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		logged := logBuf.String()
		if !strings.Contains(logged, "sqlstate=23503") || !strings.Contains(logged, "profiles_id_fkey") {
			t.Fatalf("expected SQLSTATE 23503 and constraint name in log, got %q", logged)
		}
		if strings.Contains(logged, "secret-bearer-token-do-not-log") {
			t.Fatal("backend log must never contain raw bearer token")
		}
	})
}

func TestUpdateMeEndpoint(t *testing.T) {
	ownerID := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	const ownerUID = "fb-update-owner-uid"

	fbClient := &mockFirebaseClient{
		tokens: map[string]*fbauth.Token{
			"owner-token": firebaseToken(ownerUID, true),
		},
	}

	mwRepo := &mockMiddlewareProfileRepo{
		profiles: map[string]*middleware.Profile{
			ownerUID: {ID: ownerID, Role: middleware.RoleOwner, IsActive: true},
		},
	}

	uidCopy := ownerUID
	authRepo := &mockAuthRepo{
		profiles: map[uuid.UUID]*Profile{
			ownerID: {
				ID:          ownerID,
				FirebaseUID: &uidCopy,
				Role:        "OWNER",
				FullName:    "Owner Awal",
				IsActive:    true,
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
		byFirebaseUID: map[string]*Profile{},
	}

	r := setupTestEngine(fbClient, mwRepo, authRepo)

	t.Run("missing bearer token returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/me", strings.NewReader(`{"phone":"+628123456789"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("empty update body returns 400 VALIDATION_ERROR", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/me", strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid phone returns 400 VALIDATION_ERROR", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/me", strings.NewReader(`{"phone":"123"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid full_name returns 400 VALIDATION_ERROR", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/me", strings.NewReader(`{"full_name":""}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("partial phone update preserves full_name and persists phone", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/me", strings.NewReader(`{"phone":" +62 812-3456-7890 "}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if env.Data.FullName != "Owner Awal" {
			t.Fatalf("expected omitted full_name to be preserved, got %q", env.Data.FullName)
		}
		if env.Data.Phone == nil || *env.Data.Phone != "+62 812-3456-7890" {
			t.Fatalf("expected trimmed phone, got %v", env.Data.Phone)
		}
	})

	t.Run("update full_name and ignore spoofed role or id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/me", strings.NewReader(`{"full_name":"  Owner Baru  ","role":"TENANT","id":"00000000-0000-0000-0000-000000000000"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if env.Data.ID != ownerID || env.Data.Role != "OWNER" || env.Data.FullName != "Owner Baru" {
			t.Fatalf("unexpected MeResponse: %+v", env.Data)
		}
		if env.Data.Phone == nil || *env.Data.Phone != "+62 812-3456-7890" {
			t.Fatalf("expected omitted phone to remain preserved, got %v", env.Data.Phone)
		}
	})

	t.Run("explicit empty phone clears phone to null", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/me", strings.NewReader(`{"phone":""}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if env.Data.Phone != nil {
			t.Fatalf("expected cleared phone to be nil, got %q", *env.Data.Phone)
		}
	})
}

type dynamicMiddlewareRepo struct {
	repo *mockAuthRepo
}

func (d *dynamicMiddlewareRepo) GetProfileByFirebaseUID(_ context.Context, firebaseUID string) (*middleware.Profile, error) {
	p, ok := d.repo.byFirebaseUID[firebaseUID]
	if !ok {
		return nil, middleware.ErrProfileNotFound
	}
	return &middleware.Profile{
		ID:       p.ID,
		Role:     middleware.Role(p.Role),
		IsActive: p.IsActive,
	}, nil
}
