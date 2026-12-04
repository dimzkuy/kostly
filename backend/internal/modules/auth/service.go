package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/storage"
	"github.com/google/uuid"
)

const (
	minFullNameLen       = 2
	maxFullNameLen       = 100
	minPhoneDigits       = 8
	maxPhoneDigits       = 15
	maxPhoneRawChars     = 20
	MaxAvatarSizeBytes   = 10 * 1024 * 1024
	defaultAvatarBucket  = "user-avatar"
	defaultSignedURLTTL  = 15 * time.Minute
)

var (
	// ErrProfileInactive is returned when an existing profile has been deactivated.
	ErrProfileInactive = errors.New("profile is inactive")
	// ErrAvatarTooLarge is returned when an uploaded avatar exceeds MaxAvatarSizeBytes.
	ErrAvatarTooLarge = errors.New("avatar exceeds maximum size")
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
	AvatarURL     *string   `json:"avatar_url"`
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
	UploadAvatar(ctx context.Context, authUser middleware.AuthUser, data []byte) (*MeResponse, error)
	DeleteAvatar(ctx context.Context, authUser middleware.AuthUser) (*MeResponse, error)
}

type service struct {
	repo         Repository
	storage      storage.Client
	avatarBucket string
	signedURLTTL time.Duration
}

// NewService creates an auth Service with the given Repository.
func NewService(repo Repository) Service {
	return &service{
		repo:         repo,
		avatarBucket: defaultAvatarBucket,
		signedURLTTL: defaultSignedURLTTL,
	}
}

// NewServiceWithStorage creates an auth Service wired to a Supabase Storage client for private avatars.
func NewServiceWithStorage(repo Repository, storageClient storage.Client, avatarBucket string, signedURLTTL time.Duration) Service {
	bucket := strings.TrimSpace(avatarBucket)
	if bucket == "" {
		bucket = defaultAvatarBucket
	}
	ttl := signedURLTTL
	if ttl <= 0 {
		ttl = defaultSignedURLTTL
	}
	return &service{
		repo:         repo,
		storage:      storageClient,
		avatarBucket: bucket,
		signedURLTTL: ttl,
	}
}

func (s *service) GetMe(ctx context.Context, authUser middleware.AuthUser) (*MeResponse, error) {
	profile, err := s.repo.GetByID(ctx, authUser.UserID)
	if err != nil {
		return nil, err
	}
	if profile == nil {
		return nil, ErrProfileNotFound
	}

	return s.toMeResponseWithAvatar(ctx, profile, authUser.EmailVerified), nil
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

	return s.toMeResponseWithAvatar(ctx, profile, authUser.EmailVerified), nil
}

func (s *service) UploadAvatar(ctx context.Context, authUser middleware.AuthUser, data []byte) (*MeResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("missing authenticated user ID")
	}
	if s.storage == nil {
		return nil, storage.ErrNotConfigured
	}
	if len(data) == 0 {
		return nil, &ValidationError{Details: map[string]string{"avatar": "Avatar file is required."}}
	}
	if len(data) > MaxAvatarSizeBytes {
		return nil, ErrAvatarTooLarge
	}

	detectedMIME, ext, ok := detectSupportedAvatarType(data)
	if !ok {
		return nil, &ValidationError{
			Details: map[string]string{
				"avatar": "Unsupported image format. Only JPEG, PNG, and WebP are allowed.",
			},
		}
	}

	currentProfile, err := s.repo.GetByID(ctx, authUser.UserID)
	if err != nil {
		return nil, err
	}
	if currentProfile == nil {
		return nil, ErrProfileNotFound
	}

	oldPath := currentProfile.AvatarPath
	newPath := fmt.Sprintf("%s/%s%s", authUser.UserID.String(), uuid.NewString(), ext)

	if err := s.storage.UploadObject(ctx, s.avatarBucket, newPath, detectedMIME, data); err != nil {
		return nil, fmt.Errorf("uploading avatar object: %w", err)
	}

	updated, err := s.repo.UpdateAvatarPath(ctx, authUser.UserID, &newPath)
	if err != nil {
		// Database update failed after upload: clean up newly uploaded orphan object
		// and preserve any previous avatar_path.
		if cleanupErr := s.storage.DeleteObject(ctx, s.avatarBucket, newPath); cleanupErr != nil && !errors.Is(cleanupErr, storage.ErrObjectNotFound) {
			log.Printf("auth: failed to clean up orphan avatar object %q: %v", newPath, cleanupErr)
		}
		return nil, err
	}

	if oldPath != nil && *oldPath != "" && *oldPath != newPath {
		if delErr := s.storage.DeleteObject(ctx, s.avatarBucket, *oldPath); delErr != nil && !errors.Is(delErr, storage.ErrObjectNotFound) {
			log.Printf("auth: failed to delete previous avatar object %q: %v", *oldPath, delErr)
		}
	}

	return s.toMeResponseWithAvatar(ctx, updated, authUser.EmailVerified), nil
}

func (s *service) DeleteAvatar(ctx context.Context, authUser middleware.AuthUser) (*MeResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("missing authenticated user ID")
	}

	currentProfile, err := s.repo.GetByID(ctx, authUser.UserID)
	if err != nil {
		return nil, err
	}
	if currentProfile == nil {
		return nil, ErrProfileNotFound
	}

	if currentProfile.AvatarPath == nil || *currentProfile.AvatarPath == "" {
		return toMeResponse(currentProfile, authUser.EmailVerified), nil
	}
	if s.storage == nil {
		return nil, storage.ErrNotConfigured
	}

	oldPath := *currentProfile.AvatarPath
	updated, err := s.repo.UpdateAvatarPath(ctx, authUser.UserID, nil)
	if err != nil {
		return nil, err
	}

	if delErr := s.storage.DeleteObject(ctx, s.avatarBucket, oldPath); delErr != nil && !errors.Is(delErr, storage.ErrObjectNotFound) {
		log.Printf("auth: failed to delete avatar object %q: %v", oldPath, delErr)
	}

	return toMeResponse(updated, authUser.EmailVerified), nil
}

func detectSupportedAvatarType(data []byte) (mimeType string, ext string, ok bool) {
	detected := http.DetectContentType(data)
	switch detected {
	case "image/jpeg":
		return "image/jpeg", ".jpg", true
	case "image/png":
		return "image/png", ".png", true
	case "image/webp":
		return "image/webp", ".webp", true
	default:
		return "", "", false
	}
}

func (s *service) toMeResponseWithAvatar(ctx context.Context, profile *Profile, emailVerified bool) *MeResponse {
	resp := toMeResponse(profile, emailVerified)
	if profile.AvatarPath == nil || *profile.AvatarPath == "" || s.storage == nil {
		return resp
	}

	signedURL, err := s.storage.CreateSignedURL(ctx, s.avatarBucket, *profile.AvatarPath, s.signedURLTTL)
	if err != nil {
		if !errors.Is(err, storage.ErrObjectNotFound) && !errors.Is(err, storage.ErrNotConfigured) {
			log.Printf("auth: failed to sign avatar url for profile=%s: %v", profile.ID.String(), err)
		}
		return resp
	}

	resp.AvatarURL = &signedURL
	return resp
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
