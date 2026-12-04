package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fbauth "firebase.google.com/go/v4/auth"
	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/storage"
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
	updateErr      error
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

func (m *mockAuthRepo) UpdateAvatarPath(_ context.Context, userID uuid.UUID, avatarPath *string) (*Profile, error) {
	if m.updateErr != nil {
		return nil, m.updateErr
	}
	if m.err != nil {
		return nil, m.err
	}
	p, ok := m.profiles[userID]
	if !ok {
		return nil, ErrProfileNotFound
	}
	updated := *p
	updated.AvatarPath = avatarPath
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

type mockStorageClient struct {
	objects     map[string]string
	uploadErr   error
	deleteErr   error
	signErr     error
	uploadCalls []string
	deleteCalls []string
}

func (m *mockStorageClient) UploadObject(_ context.Context, bucket, objectPath, contentType string, _ []byte) error {
	m.uploadCalls = append(m.uploadCalls, bucket+"/"+objectPath)
	if m.uploadErr != nil {
		return m.uploadErr
	}
	if m.objects == nil {
		m.objects = make(map[string]string)
	}
	m.objects[objectPath] = contentType
	return nil
}

func (m *mockStorageClient) DeleteObject(_ context.Context, bucket, objectPath string) error {
	m.deleteCalls = append(m.deleteCalls, bucket+"/"+objectPath)
	if m.deleteErr != nil {
		return m.deleteErr
	}
	if m.objects == nil {
		return storage.ErrObjectNotFound
	}
	if _, ok := m.objects[objectPath]; !ok {
		return storage.ErrObjectNotFound
	}
	delete(m.objects, objectPath)
	return nil
}

func (m *mockStorageClient) CreateSignedURL(_ context.Context, bucket, objectPath string, expiresIn time.Duration) (string, error) {
	if m.signErr != nil {
		return "", m.signErr
	}
	if m.objects == nil {
		return "", storage.ErrObjectNotFound
	}
	if _, ok := m.objects[objectPath]; !ok {
		return "", storage.ErrObjectNotFound
	}
	return "https://example.supabase.co/storage/v1/object/sign/" + bucket + "/" + objectPath + "?token=signed-" + expiresIn.String(), nil
}

func buildMultipartAvatarRequest(t *testing.T, urlPath, fieldName, filename string, content []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(fieldName, filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("Write part: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, urlPath, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func TestAvatarEndpoints(t *testing.T) {
	ownerID := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	const ownerUID = "fb-avatar-owner-uid"

	jpegBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 32)...)
	pngBytes := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, make([]byte, 32)...)
	webpBytes := append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), make([]byte, 32)...)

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
				FullName:    "Owner Avatar",
				IsActive:    true,
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
		byFirebaseUID: map[string]*Profile{},
	}

	store := &mockStorageClient{objects: make(map[string]string)}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	verifier := middleware.NewFirebaseTokenVerifier(fbClient, testFirebaseProjectID, false)
	protected := r.Group("/api/v1")
	protected.Use(middleware.RequireVerifiedUser(verifier, mwRepo))
	svc := NewServiceWithStorage(authRepo, store, "user-avatar", 15*time.Minute)
	h := NewHandler(svc)
	protected.GET("/me", h.GetMe)
	protected.POST("/me/avatar", h.UploadAvatar)
	protected.DELETE("/me/avatar", h.DeleteAvatar)

	t.Run("unauthenticated upload returns 401", func(t *testing.T) {
		req := buildMultipartAvatarRequest(t, "/api/v1/me/avatar", "avatar", "photo.jpg", jpegBytes)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})

	t.Run("unsupported MIME disguised as .jpg is rejected with 400", func(t *testing.T) {
		req := buildMultipartAvatarRequest(t, "/api/v1/me/avatar", "avatar", "fake.jpg", []byte("plain text not an image"))
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("file larger than 10 MB is rejected with 413", func(t *testing.T) {
		oversized := make([]byte, MaxAvatarSizeBytes+10)
		copy(oversized, jpegBytes)
		req := buildMultipartAvatarRequest(t, "/api/v1/me/avatar", "avatar", "big.jpg", oversized)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected 413, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	var firstPath string
	t.Run("upload JPEG succeeds and isolates path under profile ID", func(t *testing.T) {
		req := buildMultipartAvatarRequest(t, "/api/v1/me/avatar", "avatar", "../../evil.jpg", jpegBytes)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data MeResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.AvatarPath == nil || !strings.HasPrefix(*env.Data.AvatarPath, ownerID.String()+"/") || !strings.HasSuffix(*env.Data.AvatarPath, ".jpg") {
			t.Fatalf("unexpected avatar_path: %v", env.Data.AvatarPath)
		}
		if env.Data.AvatarURL == nil || !strings.Contains(*env.Data.AvatarURL, "token=signed-") {
			t.Fatalf("expected signed avatar_url, got %v", env.Data.AvatarURL)
		}
		firstPath = *env.Data.AvatarPath
	})

	t.Run("upload PNG replaces JPEG and deletes old object", func(t *testing.T) {
		req := buildMultipartAvatarRequest(t, "/api/v1/me/avatar", "avatar", "avatar.png", pngBytes)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		if _, exists := store.objects[firstPath]; exists {
			t.Fatalf("expected old avatar %q to be deleted after replacement", firstPath)
		}
		var env struct {
			Data MeResponse `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if env.Data.AvatarPath == nil || !strings.HasSuffix(*env.Data.AvatarPath, ".png") {
			t.Fatalf("expected .png avatar_path, got %v", env.Data.AvatarPath)
		}
	})

	t.Run("upload WebP succeeds", func(t *testing.T) {
		req := buildMultipartAvatarRequest(t, "/api/v1/me/avatar", "avatar", "avatar.webp", webpBytes)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		var env struct {
			Data MeResponse `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if env.Data.AvatarPath == nil || !strings.HasSuffix(*env.Data.AvatarPath, ".webp") {
			t.Fatalf("expected .webp avatar_path, got %v", env.Data.AvatarPath)
		}
	})

	t.Run("DB failure after upload cleans up newly uploaded object and preserves old avatar", func(t *testing.T) {
		prevPath := *authRepo.profiles[ownerID].AvatarPath
		objectsBefore := len(store.objects)
		authRepo.updateErr = errors.New("db connection lost")
		defer func() { authRepo.updateErr = nil }()

		req := buildMultipartAvatarRequest(t, "/api/v1/me/avatar", "avatar", "retry.jpg", jpegBytes)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", rec.Code)
		}
		if len(store.objects) != objectsBefore {
			t.Fatalf("expected no orphan objects left in storage, got %d objects (was %d)", len(store.objects), objectsBefore)
		}
		if _, exists := store.objects[prevPath]; !exists {
			t.Fatalf("previous avatar %q must be preserved when DB update fails", prevPath)
		}
	})

	t.Run("GET /me returns null avatar_url gracefully when storage object is missing", func(t *testing.T) {
		currentPath := *authRepo.profiles[ownerID].AvatarPath
		savedType := store.objects[currentPath]
		delete(store.objects, currentPath)

		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var env struct {
			Data MeResponse `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if env.Data.AvatarURL != nil {
			t.Fatalf("expected nil avatar_url when object missing, got %v", *env.Data.AvatarURL)
		}
		store.objects[currentPath] = savedType
	})

	t.Run("DELETE /me/avatar clears DB avatar_path and deletes storage object", func(t *testing.T) {
		currentPath := *authRepo.profiles[ownerID].AvatarPath
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/me/avatar", nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		var env struct {
			Data MeResponse `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if env.Data.AvatarPath != nil || env.Data.AvatarURL != nil {
			t.Fatalf("expected nil avatar_path and avatar_url, got path=%v url=%v", env.Data.AvatarPath, env.Data.AvatarURL)
		}
		if _, exists := store.objects[currentPath]; exists {
			t.Fatalf("expected storage object %q to be deleted", currentPath)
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
