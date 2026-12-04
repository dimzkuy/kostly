package auth

import (
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/shared/response"
	"github.com/dimzkuy/kostly/internal/storage"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
)

const maxAvatarMultipartBodyBytes = MaxAvatarSizeBytes + (64 * 1024)

// Handler handles HTTP requests for the auth module.
type Handler struct {
	service Service
}

// NewHandler creates an auth Handler with the given Service.
func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

// GetMe handles GET /api/v1/me and returns the authenticated caller's profile.
func (h *Handler) GetMe(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	me, err := h.service.GetMe(c.Request.Context(), authUser)
	if err != nil {
		if errors.Is(err, ErrProfileNotFound) {
			response.Error(c, http.StatusNotFound, "RESOURCE_NOT_FOUND", "User profile not found.")
			return
		}
		logInternalAuthError("get_me", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, me)
}

// Provision handles POST /api/v1/auth/provision and idempotently creates or returns
// the caller's profile mapped to their verified Firebase UID.
func (h *Handler) Provision(c *gin.Context) {
	claims, ok := middleware.GetVerifiedClaims(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	var req ProvisionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON request body.")
		return
	}

	result, err := h.service.Provision(c.Request.Context(), claims, req)
	if err != nil {
		var valErr *ValidationError
		if errors.As(err, &valErr) {
			response.ErrorWithDetails(c, http.StatusBadRequest, "VALIDATION_ERROR", "Validation failed.", valErr.Details)
			return
		}
		if errors.Is(err, ErrProfileInactive) {
			response.Error(c, http.StatusForbidden, "FORBIDDEN", "Account is inactive.")
			return
		}
		logInternalAuthError("provision", err)
		response.InternalError(c)
		return
	}

	statusCode := http.StatusOK
	if result.Created {
		statusCode = http.StatusCreated
	}
	response.Success(c, statusCode, result.Profile)
}

// UpdateMe handles PATCH /api/v1/me and updates the authenticated caller's permitted
// profile fields (full_name and/or phone) in public.profiles.
func (h *Handler) UpdateMe(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	var req UpdateMeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON request body.")
		return
	}

	updated, err := h.service.UpdateMe(c.Request.Context(), authUser, req)
	if err != nil {
		var valErr *ValidationError
		if errors.As(err, &valErr) {
			response.ErrorWithDetails(c, http.StatusBadRequest, "VALIDATION_ERROR", "Validation failed.", valErr.Details)
			return
		}
		if errors.Is(err, ErrProfileNotFound) {
			response.Error(c, http.StatusNotFound, "RESOURCE_NOT_FOUND", "User profile not found.")
			return
		}
		logInternalAuthError("update_me", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, updated)
}

// UploadAvatar handles POST /api/v1/me/avatar using multipart/form-data.
func (h *Handler) UploadAvatar(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAvatarMultipartBodyBytes)

	fileHeader, err := c.FormFile("avatar")
	if err != nil {
		if errors.Is(err, http.ErrMissingFile) {
			fileHeader, err = c.FormFile("file")
		}
	}
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Avatar file size must not exceed 10 MB.")
			return
		}
		if errors.Is(err, http.ErrMissingFile) {
			response.ErrorWithDetails(c, http.StatusBadRequest, "VALIDATION_ERROR", "Validation failed.", map[string]string{
				"avatar": "Avatar file is required.",
			})
			return
		}
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid multipart upload request.")
		return
	}

	if fileHeader.Size > MaxAvatarSizeBytes {
		response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Avatar file size must not exceed 10 MB.")
		return
	}

	file, err := fileHeader.Open()
	if err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Unable to read uploaded file.")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, MaxAvatarSizeBytes+1))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Avatar file size must not exceed 10 MB.")
			return
		}
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Failed to read uploaded file.")
		return
	}

	updated, err := h.service.UploadAvatar(c.Request.Context(), authUser, data)
	if err != nil {
		var valErr *ValidationError
		if errors.As(err, &valErr) {
			response.ErrorWithDetails(c, http.StatusBadRequest, "VALIDATION_ERROR", "Validation failed.", valErr.Details)
			return
		}
		if errors.Is(err, ErrAvatarTooLarge) {
			response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Avatar file size must not exceed 10 MB.")
			return
		}
		if errors.Is(err, storage.ErrNotConfigured) {
			response.Error(c, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "Avatar storage is not configured on the server.")
			return
		}
		if errors.Is(err, ErrProfileNotFound) {
			response.Error(c, http.StatusNotFound, "RESOURCE_NOT_FOUND", "User profile not found.")
			return
		}
		logInternalAuthError("upload_avatar", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, updated)
}

// DeleteAvatar handles DELETE /api/v1/me/avatar and clears public.profiles.avatar_path.
func (h *Handler) DeleteAvatar(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	updated, err := h.service.DeleteAvatar(c.Request.Context(), authUser)
	if err != nil {
		if errors.Is(err, storage.ErrNotConfigured) {
			response.Error(c, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "Avatar storage is not configured on the server.")
			return
		}
		if errors.Is(err, ErrProfileNotFound) {
			response.Error(c, http.StatusNotFound, "RESOURCE_NOT_FOUND", "User profile not found.")
			return
		}
		logInternalAuthError("delete_avatar", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, updated)
}

func logInternalAuthError(operation string, err error) {
	if err == nil {
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		log.Printf("auth: %s internal database error (sqlstate=%s constraint=%s): %s", operation, pgErr.Code, pgErr.ConstraintName, pgErr.Message)
		return
	}
	log.Printf("auth: %s internal error: %v", operation, err)
}
