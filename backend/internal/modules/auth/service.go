package auth

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/google/uuid"
)

const (
	minFullNameLen = 2
	maxFullNameLen = 100
)

var (
	// ErrProfileInactive is returned when an existing profile has been deactivated.
	ErrProfileInactive = errors.New("profile is inactive")
)

// ValidationError captures field-level validation failures for provisioning.
type ValidationError struct {
	Details map[string]string
}

func (e *ValidationError) Error() string {
	return "validation failed"
}

// ProvisionRequest is the client payload for POST /api/v1/auth/provision.
// Identity (Firebase UID and email verification) is always derived from the verified
// Firebase ID Token, never from the request body.
type ProvisionRequest struct {
	Role     string `json:"role"`
	FullName string `json:"full_name"`
}

// ProvisionResult contains the resolved profile and whether it was newly created.
type ProvisionResult struct {
	Profile *MeResponse
	Created bool
}

// MeResponse represents the authenticated user profile payload returned by GET /api/v1/me.
type MeResponse struct {
	ID            uuid.UUID `json:"id"`
	Role          string    `json:"role"`
	FullName      string    `json:"full_name"`
	Phone         *string   `json:"phone"`
	AvatarPath    *string   `json:"avatar_path"`
	EmailVerified bool      `json:"email_verified"`
	IsActive      bool      `json:"is_active"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Service defines business operations for the auth module.
type Service interface {
	GetMe(ctx context.Context, authUser middleware.AuthUser) (*MeResponse, error)
	Provision(ctx context.Context, claims middleware.VerifiedClaims, req ProvisionRequest) (*ProvisionResult, error)
}

type service struct {
	repo Repository
}

// NewService creates an auth Service with the given Repository.
func NewService(repo Repository) Service {
	return &service{repo: repo}
}

func (s *service) GetMe(ctx context.Context, authUser middleware.AuthUser) (*MeResponse, error) {
	profile, err := s.repo.GetByID(ctx, authUser.UserID)
	if err != nil {
		return nil, err
	}
	if profile == nil {
		return nil, ErrProfileNotFound
	}

	return toMeResponse(profile, authUser.EmailVerified), nil
}

func (s *service) Provision(ctx context.Context, claims middleware.VerifiedClaims, req ProvisionRequest) (*ProvisionResult, error) {
	if strings.TrimSpace(claims.FirebaseUID) == "" {
		return nil, errors.New("missing firebase uid")
	}

	role, fullName, valErr := validateProvisionInput(req)
	if valErr != nil {
		return nil, valErr
	}

	existing, err := s.repo.GetByFirebaseUID(ctx, claims.FirebaseUID)
	if err == nil && existing != nil {
		if !existing.IsActive {
			return nil, ErrProfileInactive
		}
		return &ProvisionResult{
			Profile: toMeResponse(existing, claims.EmailVerified),
			Created: false,
		}, nil
	}
	if err != nil && !errors.Is(err, ErrProfileNotFound) {
		return nil, err
	}

	profile, created, err := s.repo.Provision(ctx, uuid.New(), claims.FirebaseUID, role, fullName)
	if err != nil {
		return nil, err
	}
	if profile == nil {
		return nil, ErrProfileNotFound
	}
	if !profile.IsActive {
		return nil, ErrProfileInactive
	}

	return &ProvisionResult{
		Profile: toMeResponse(profile, claims.EmailVerified),
		Created: created,
	}, nil
}

func validateProvisionInput(req ProvisionRequest) (string, string, error) {
	details := make(map[string]string)

	role := strings.TrimSpace(req.Role)
	if role != string(middleware.RoleOwner) && role != string(middleware.RoleTenant) {
		details["role"] = "Role must be OWNER or TENANT."
	}

	fullName := strings.TrimSpace(req.FullName)
	nameLen := utf8.RuneCountInString(fullName)
	if fullName == "" {
		details["full_name"] = "Full name is required."
	} else if nameLen < minFullNameLen || nameLen > maxFullNameLen {
		details["full_name"] = "Full name must be between 2 and 100 characters."
	}

	if len(details) > 0 {
		return "", "", &ValidationError{Details: details}
	}

	return role, fullName, nil
}

func toMeResponse(profile *Profile, emailVerified bool) *MeResponse {
	return &MeResponse{
		ID:            profile.ID,
		Role:          profile.Role,
		FullName:      profile.FullName,
		Phone:         profile.Phone,
		AvatarPath:    profile.AvatarPath,
		EmailVerified: emailVerified,
		IsActive:      profile.IsActive,
		CreatedAt:     profile.CreatedAt,
		UpdatedAt:     profile.UpdatedAt,
	}
}
