package middleware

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

	fbauth "firebase.google.com/go/v4/auth"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const testFirebaseProjectID = "kostly-test-project"

type mockFirebaseTokenClient struct {
	tokens             map[string]*fbauth.Token
	errs               map[string]error
	verifyCalls        int
	verifyRevokedCalls int
}

func (m *mockFirebaseTokenClient) VerifyIDToken(_ context.Context, idToken string) (*fbauth.Token, error) {
	m.verifyCalls++
	if err, ok := m.errs[idToken]; ok {
		return nil, err
	}
	if tok, ok := m.tokens[idToken]; ok {
		return tok, nil
	}
	return nil, errors.New("ID token has invalid signature")
}

func (m *mockFirebaseTokenClient) VerifyIDTokenAndCheckRevoked(_ context.Context, idToken string) (*fbauth.Token, error) {
	m.verifyRevokedCalls++
	if err, ok := m.errs[idToken]; ok {
		return nil, err
	}
	if tok, ok := m.tokens[idToken]; ok {
		return tok, nil
	}
	return nil, errors.New("ID token has invalid signature")
}

type mockProfileRepo struct {
	profiles map[string]*Profile
	err      error
}

func (m *mockProfileRepo) GetProfileByFirebaseUID(_ context.Context, firebaseUID string) (*Profile, error) {
	if m.err != nil {
		return nil, m.err
	}
	p, ok := m.profiles[firebaseUID]
	if !ok {
		return nil, ErrProfileNotFound
	}
	return p, nil
}

type testErrorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func setupAuthTestRouter(verifier TokenVerifier, repo ProfileRepository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/protected", RequireVerifiedUser(verifier, repo), func(c *gin.Context) {
		user, ok := GetAuthUser(c)
		if !ok {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"user_id":        user.UserID.String(),
			"firebase_uid":   user.FirebaseUID,
			"role":           user.Role,
			"email_verified": user.EmailVerified,
		})
	})
	return r
}

func assertErrorResponse(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("expected status %d, got %d (body=%s)", wantStatus, rec.Code, rec.Body.String())
	}
	var env testErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decoding error response: %v (body=%s)", err, rec.Body.String())
	}
	if env.Error.Code != wantCode {
		t.Fatalf("expected error code %q, got %q", wantCode, env.Error.Code)
	}
	if env.Error.Message == "" {
		t.Fatal("expected non-empty error message")
	}
}

func validFirebaseToken(uid string, emailVerified bool) *fbauth.Token {
	return &fbauth.Token{
		UID:      uid,
		Audience: testFirebaseProjectID,
		Issuer:   "https://securetoken.google.com/" + testFirebaseProjectID,
		Claims: map[string]any{
			"email_verified": emailVerified,
		},
	}
}

func TestRequireVerifiedUser(t *testing.T) {
	ownerProfileID := uuid.New()
	tenantProfileID := uuid.New()
	inactiveProfileID := uuid.New()
	invalidRoleProfileID := uuid.New()

	const (
		ownerUID       = "fb-uid-owner-1"
		tenantUID      = "fb-uid-tenant-1"
		unverifiedUID  = "fb-uid-unverified-1"
		noProfileUID   = "fb-uid-no-profile-1"
		inactiveUID    = "fb-uid-inactive-1"
		invalidRoleUID = "fb-uid-bad-role-1"
	)

	fbClient := &mockFirebaseTokenClient{
		tokens: map[string]*fbauth.Token{
			"valid-owner-token":      validFirebaseToken(ownerUID, true),
			"valid-tenant-token":     validFirebaseToken(tenantUID, true),
			"unverified-email-token": validFirebaseToken(unverifiedUID, false),
			"no-profile-token":       validFirebaseToken(noProfileUID, true),
			"inactive-profile-token": validFirebaseToken(inactiveUID, true),
			"bad-role-token":         validFirebaseToken(invalidRoleUID, true),
			"wrong-project-token": {
				UID:      ownerUID,
				Audience: "other-firebase-project",
				Issuer:   "https://securetoken.google.com/other-firebase-project",
				Claims:   map[string]any{"email_verified": true},
			},
			"missing-uid-token": {
				UID:      "",
				Audience: testFirebaseProjectID,
				Issuer:   "https://securetoken.google.com/" + testFirebaseProjectID,
				Claims:   map[string]any{"email_verified": true},
			},
			"missing-email-verified-claim": {
				UID:      ownerUID,
				Audience: testFirebaseProjectID,
				Issuer:   "https://securetoken.google.com/" + testFirebaseProjectID,
				Claims:   map[string]any{},
			},
		},
		errs: map[string]error{
			"expired-token": errors.New("ID token has expired"),
			"invalid-token": errors.New("malformed ID token"),
		},
	}

	repo := &mockProfileRepo{
		profiles: map[string]*Profile{
			ownerUID:       {ID: ownerProfileID, Role: RoleOwner, IsActive: true},
			tenantUID:      {ID: tenantProfileID, Role: RoleTenant, IsActive: true},
			inactiveUID:    {ID: inactiveProfileID, Role: RoleTenant, IsActive: false},
			invalidRoleUID: {ID: invalidRoleProfileID, Role: Role("ADMIN"), IsActive: true},
		},
	}

	verifier := NewFirebaseTokenVerifier(fbClient, testFirebaseProjectID, false)
	r := setupAuthTestRouter(verifier, repo)

	t.Run("missing bearer token returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusUnauthorized, "AUTH_REQUIRED")
	})

	t.Run("non-bearer authorization header returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusUnauthorized, "AUTH_REQUIRED")
	})

	t.Run("invalid token returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer invalid-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusUnauthorized, "AUTH_REQUIRED")
	})

	t.Run("expired token returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer expired-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusUnauthorized, "AUTH_REQUIRED")
	})

	t.Run("wrong firebase project or audience returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer wrong-project-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusUnauthorized, "AUTH_REQUIRED")
	})

	t.Run("missing firebase uid in token returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer missing-uid-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusUnauthorized, "AUTH_REQUIRED")
	})

	t.Run("unverified email returns 403 EMAIL_VERIFICATION_REQUIRED", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer unverified-email-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusForbidden, "EMAIL_VERIFICATION_REQUIRED")
	})

	t.Run("absent email_verified claim fails closed with 403", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer missing-email-verified-claim")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusForbidden, "EMAIL_VERIFICATION_REQUIRED")
	})

	t.Run("firebase uid without profile returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer no-profile-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusUnauthorized, "AUTH_REQUIRED")
	})

	t.Run("inactive profile returns 403 FORBIDDEN", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer inactive-profile-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusForbidden, "FORBIDDEN")
	})

	t.Run("unsupported role returns 403 FORBIDDEN", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer bad-role-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assertErrorResponse(t, rec, http.StatusForbidden, "FORBIDDEN")
	})

	t.Run("valid OWNER profile passes and sets AuthUser context", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer valid-owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		var payload struct {
			UserID        string `json:"user_id"`
			FirebaseUID   string `json:"firebase_uid"`
			Role          Role   `json:"role"`
			EmailVerified bool   `json:"email_verified"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if payload.UserID != ownerProfileID.String() || payload.FirebaseUID != ownerUID || payload.Role != RoleOwner || !payload.EmailVerified {
			t.Fatalf("unexpected AuthUser payload: %+v", payload)
		}
	})

	t.Run("valid TENANT profile passes and sets AuthUser context", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer valid-tenant-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		var payload struct {
			UserID        string `json:"user_id"`
			FirebaseUID   string `json:"firebase_uid"`
			Role          Role   `json:"role"`
			EmailVerified bool   `json:"email_verified"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if payload.UserID != tenantProfileID.String() || payload.FirebaseUID != tenantUID || payload.Role != RoleTenant || !payload.EmailVerified {
			t.Fatalf("unexpected AuthUser payload: %+v", payload)
		}
	})
}

func TestFirebaseTokenVerifierRevocationModeAndLogging(t *testing.T) {
	fbClient := &mockFirebaseTokenClient{
		tokens: map[string]*fbauth.Token{
			"valid-token": validFirebaseToken("uid-1", true),
		},
		errs: map[string]error{
			"secret-raw-token-value": errors.New("signature verification failed"),
		},
	}

	revokedVerifier := NewFirebaseTokenVerifier(fbClient, testFirebaseProjectID, true)
	claims, err := revokedVerifier.Verify(context.Background(), "valid-token")
	if err != nil {
		t.Fatalf("expected VerifyIDTokenAndCheckRevoked to succeed, got %v", err)
	}
	if claims.FirebaseUID != "uid-1" || !claims.EmailVerified {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if fbClient.verifyRevokedCalls != 1 || fbClient.verifyCalls != 0 {
		t.Fatalf("expected VerifyIDTokenAndCheckRevoked to be called once, got revoked=%d standard=%d", fbClient.verifyRevokedCalls, fbClient.verifyCalls)
	}

	var logBuf bytes.Buffer
	prevOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(prevOut)

	repo := &mockProfileRepo{profiles: map[string]*Profile{}}
	r := setupAuthTestRouter(revokedVerifier, repo)

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer secret-raw-token-value")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	assertErrorResponse(t, rec, http.StatusUnauthorized, "AUTH_REQUIRED")
	if strings.Contains(logBuf.String(), "secret-raw-token-value") {
		t.Fatal("diagnostic log must never include raw bearer token")
	}
}
