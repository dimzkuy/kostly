package auth

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/google/uuid"
)

const (
	minFullNameLen   = 2
	maxFullNameLen   = 100
	minPhoneDigits   = 8
	maxPhoneDigits   = 15
	maxPhoneRawChars = 20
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

// OptionalString distinguishes between an omitted JSON field, an explicit null,
// and a string value.
type OptionalString struct {
	Set   bool
	Value *string
}

// UnmarshalJSON records whether the field was present in JSON and decodes null or string.
func (o *OptionalString) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	o.Value = &s
	return nil
}

// UpdateMeRequest is the client payload for PATCH /api/v1/me.
// Only full_name and phone are updatable; id, firebase_uid, role, and email are never accepted.
type UpdateMeRequest struct {
	FullName OptionalString `json:"full_name"`
	Phone    OptionalString `json:"phone"`
}

// Service defines business operations for the auth module.
type Service interface {
	GetMe(ctx context.Context, authUser middleware.AuthUser) (*MeResponse, error)
	Provision(ctx context.Context, claims middleware.VerifiedClaims, req ProvisionRequest) (*ProvisionResult, error)
	UpdateMe(ctx context.Context, authUser middleware.AuthUser, req UpdateMeRequest) (*MeResponse, error)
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

func (s *service) UpdateMe(ctx context.Context, authUser middleware.AuthUser, req UpdateMeRequest) (*MeResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("missing authenticated user ID")
	}

	updateFullName, fullName, updatePhone, phone, err := validateUpdateMeInput(req)
	if err != nil {
		return nil, err
	}

	profile, err := s.repo.UpdateProfile(ctx, authUser.UserID, updateFullName, fullName, updatePhone, phone)
	if err != nil {
		return nil, err
	}
	if profile == nil {
		return nil, ErrProfileNotFound
	}

	return toMeResponse(profile, authUser.EmailVerified), nil
}

func validateUpdateMeInput(req UpdateMeRequest) (bool, string, bool, *string, error) {
	details := make(map[string]string)

	if !req.FullName.Set && !req.Phone.Set {
		details["request"] = "At least one updatable field (full_name or phone) is required."
		return false, "", false, nil, &ValidationError{Details: details}
	}

	var updateFullName bool
	var fullName string
	if req.FullName.Set {
		updateFullName = true
		if req.FullName.Value == nil {
			details["full_name"] = "Full name cannot be null."
		} else {
			trimmed := strings.TrimSpace(*req.FullName.Value)
			nameLen := utf8.RuneCountInString(trimmed)
			if trimmed == "" {
				details["full_name"] = "Full name is required."
			} else if nameLen < minFullNameLen || nameLen > maxFullNameLen {
				details["full_name"] = "Full name must be between 2 and 100 characters."
			} else {
				fullName = trimmed
			}
		}
	}

	var updatePhone bool
	var phone *string
	if req.Phone.Set {
		updatePhone = true
		if req.Phone.Value != nil {
			trimmed := strings.TrimSpace(*req.Phone.Value)
			if trimmed != "" {
				if errMsg := validatePhone(trimmed); errMsg != "" {
					details["phone"] = errMsg
				} else {
					phone = &trimmed
				}
			}
		}
	}

	if len(details) > 0 {
		return false, "", false, nil, &ValidationError{Details: details}
	}

	return updateFullName, fullName, updatePhone, phone, nil
}

func validatePhone(value string) string {
	if utf8.RuneCountInString(value) > maxPhoneRawChars {
		return "Phone number must be at most 20 characters."
	}
	digits := 0
	for i, r := range value {
		switch {
		case unicode.IsDigit(r):
			digits++
		case r == '+' && i == 0:
		case r == ' ' || r == '-' || r == '(' || r == ')':
		default:
			return "Phone number contains invalid characters."
		}
	}
	if digits < minPhoneDigits || digits > maxPhoneDigits {
		return "Phone number must contain between 8 and 15 digits."
	}
	return ""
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
