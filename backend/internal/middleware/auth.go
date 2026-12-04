package middleware

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/dimzkuy/kostly/internal/shared/response"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	fbauth "firebase.google.com/go/v4/auth"
)

type authContextKey struct{}
type verifiedClaimsContextKey struct{}

const dbQueryTimeout = 5 * time.Second

// Role represents a server-authoritative Kostly user role from public.profiles.
type Role string

const (
	RoleOwner  Role = "OWNER"
	RoleTenant Role = "TENANT"
)

// AuthUser represents the authenticated and authorized user stored in Gin context.
type AuthUser struct {
	UserID        uuid.UUID
	FirebaseUID   string
	Role          Role
	EmailVerified bool
}

// Profile represents the authoritative user profile record in public.profiles.
type Profile struct {
	ID       uuid.UUID
	Role     Role
	IsActive bool
}

// ErrProfileNotFound is returned when no profile exists for the authenticated Firebase UID.
var ErrProfileNotFound = errors.New("profile not found")

// ProfileRepository retrieves authoritative user profiles from PostgreSQL.
type ProfileRepository interface {
	GetProfileByFirebaseUID(ctx context.Context, firebaseUID string) (*Profile, error)
}

type postgresProfileRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresProfileRepository creates a ProfileRepository backed by pgxpool.
func NewPostgresProfileRepository(pool *pgxpool.Pool) ProfileRepository {
	return &postgresProfileRepository{pool: pool}
}

func (r *postgresProfileRepository) GetProfileByFirebaseUID(ctx context.Context, firebaseUID string) (*Profile, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	queryCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	const query = `
		SELECT id, role, is_active
		FROM public.profiles
		WHERE firebase_uid = $1
	`

	var profile Profile
	var roleStr string
	err := r.pool.QueryRow(queryCtx, query, firebaseUID).Scan(&profile.ID, &roleStr, &profile.IsActive)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProfileNotFound
		}
		return nil, err
	}

	profile.Role = Role(roleStr)
	return &profile, nil
}

// GetAuthUser safely retrieves the authenticated user from the request context.
func GetAuthUser(c *gin.Context) (AuthUser, bool) {
	if c == nil || c.Request == nil {
		return AuthUser{}, false
	}
	user, ok := c.Request.Context().Value(authContextKey{}).(AuthUser)
	return user, ok
}

// GetVerifiedClaims safely retrieves verified Firebase token claims from the request context.
func GetVerifiedClaims(c *gin.Context) (VerifiedClaims, bool) {
	if c == nil || c.Request == nil {
		return VerifiedClaims{}, false
	}
	claims, ok := c.Request.Context().Value(verifiedClaimsContextKey{}).(VerifiedClaims)
	return claims, ok
}

// RequireFirebaseToken returns a Gin middleware that verifies the Bearer Firebase ID Token
// without requiring an existing public.profiles row (used for profile provisioning).
func RequireFirebaseToken(verifier TokenVerifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		if verifier == nil {
			response.InternalError(c)
			c.Abort()
			return
		}

		token, ok := extractBearerToken(c.GetHeader("Authorization"))
		if !ok {
			response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Missing or invalid authorization header.")
			c.Abort()
			return
		}

		claims, err := verifier.Verify(c.Request.Context(), token)
		if err != nil || claims == nil {
			logTokenVerificationFailure(err)
			response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Invalid or expired access token.")
			c.Abort()
			return
		}

		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), verifiedClaimsContextKey{}, *claims))
		c.Next()
	}
}

// RequireVerifiedUser returns a Gin middleware that enforces:
// 1. Bearer token extraction from Authorization header
// 2. Firebase ID Token verification
// 3. Verified email status
// 4. Active profile with valid role (OWNER or TENANT) in public.profiles via firebase_uid
func RequireVerifiedUser(verifier TokenVerifier, profiles ProfileRepository) gin.HandlerFunc {
	return func(c *gin.Context) {
		if verifier == nil || profiles == nil {
			response.InternalError(c)
			c.Abort()
			return
		}

		token, ok := extractBearerToken(c.GetHeader("Authorization"))
		if !ok {
			response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Missing or invalid authorization header.")
			c.Abort()
			return
		}

		claims, err := verifier.Verify(c.Request.Context(), token)
		if err != nil || claims == nil {
			logTokenVerificationFailure(err)
			response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Invalid or expired access token.")
			c.Abort()
			return
		}

		if !claims.EmailVerified {
			response.Error(c, http.StatusForbidden, "EMAIL_VERIFICATION_REQUIRED", "Email verification is required to access this resource.")
			c.Abort()
			return
		}

		profile, err := profiles.GetProfileByFirebaseUID(c.Request.Context(), claims.FirebaseUID)
		if err != nil {
			if errors.Is(err, ErrProfileNotFound) {
				response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authenticated user profile not found.")
				c.Abort()
				return
			}
			response.InternalError(c)
			c.Abort()
			return
		}
		if profile == nil {
			response.InternalError(c)
			c.Abort()
			return
		}

		if !profile.IsActive {
			response.Error(c, http.StatusForbidden, "FORBIDDEN", "Account is inactive.")
			c.Abort()
			return
		}

		if profile.Role != RoleOwner && profile.Role != RoleTenant {
			response.Error(c, http.StatusForbidden, "FORBIDDEN", "Account role is not permitted.")
			c.Abort()
			return
		}

		authUser := AuthUser{
			UserID:        profile.ID,
			FirebaseUID:   claims.FirebaseUID,
			Role:          profile.Role,
			EmailVerified: claims.EmailVerified,
		}
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), authContextKey{}, authUser))
		c.Next()
	}
}

// RequireRole ensures the authenticated user's authoritative profile role matches
// at least one of the allowed roles. Must be used after RequireVerifiedUser.
func RequireRole(allowedRoles ...Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		authUser, ok := GetAuthUser(c)
		if !ok {
			response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
			c.Abort()
			return
		}
		for _, allowed := range allowedRoles {
			if authUser.Role == allowed {
				c.Next()
				return
			}
		}
		response.Error(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to access this resource.")
		c.Abort()
	}
}

func extractBearerToken(header string) (string, bool) {
	if header == "" {
		return "", false
	}

	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}

	token := strings.TrimSpace(parts[1])
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}

	return token, true
}

func logTokenVerificationFailure(err error) {
	if gin.Mode() == gin.ReleaseMode {
		return
	}
	if err == nil {
		log.Printf("auth: token verification failed (reason=nil_claims)")
		return
	}
	log.Printf("auth: token verification failed (reason=%s): %v", classifyTokenError(err), err)
}

func classifyTokenError(err error) string {
	switch {
	case fbauth.IsIDTokenExpired(err):
		return "expired_token"
	case fbauth.IsIDTokenRevoked(err):
		return "revoked_token"
	case errors.Is(err, errProjectMismatch):
		return "project_or_audience_mismatch"
	case errors.Is(err, errMissingFirebaseUID):
		return "missing_firebase_uid"
	case errors.Is(err, errEmptyToken):
		return "empty_token"
	case fbauth.IsIDTokenInvalid(err):
		return "invalid_token"
	case fbauth.IsCertificateFetchFailed(err):
		return "certificate_fetch_failed"
	default:
		return "verification_failed"
	}
}
