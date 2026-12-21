package properties

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/shared/response"
	"github.com/dimzkuy/kostly/internal/storage"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

const maxCreatePropertyBodyBytes = 64 * 1024 * 1024 // 64 MB cap for multipart property + room photos

// Handler handles HTTP requests for the properties module.
type Handler struct {
	service Service
}

// NewHandler creates a properties Handler with the given Service.
func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

// Create handles POST /api/v1/owner/properties (multipart/form-data or application/json).
func (h *Handler) Create(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxCreatePropertyBodyBytes)

	var req CreatePropertyRequest
	files := CreatePropertyFiles{
		RoomImages: make(map[int][]UploadedPhotoFile),
	}

	contentType := strings.ToLower(c.GetHeader("Content-Type"))
	if strings.Contains(contentType, "multipart/form-data") {
		form, err := c.MultipartForm()
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Total upload size exceeds allowed limit.")
				return
			}
			response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid multipart form payload.")
			return
		}

		payloadRaw := c.PostForm("payload")
		if strings.TrimSpace(payloadRaw) == "" && len(form.Value["payload"]) > 0 {
			payloadRaw = form.Value["payload"][0]
		}
		if strings.TrimSpace(payloadRaw) == "" {
			response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Missing payload field.")
			return
		}
		if err := json.Unmarshal([]byte(payloadRaw), &req); err != nil {
			response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON in payload field.")
			return
		}

		propFiles, err := readMultipartImages(form.File["property_images"])
		if err != nil {
			response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", err.Error())
			return
		}
		files.PropertyImages = propFiles

		for i := range req.Rooms {
			field := fmt.Sprintf("room_images_%d", i)
			if fhs := form.File[field]; len(fhs) > 0 {
				roomFiles, readErr := readMultipartImages(fhs)
				if readErr != nil {
					response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", readErr.Error())
					return
				}
				files.RoomImages[i] = roomFiles
			}
		}
	} else {
		if err := c.ShouldBindJSON(&req); err != nil {
			response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON request body.")
			return
		}
	}

	created, err := h.service.Create(c.Request.Context(), authUser, req, files)
	if err != nil {
		var valErr *ValidationError
		if errors.As(err, &valErr) {
			response.ErrorWithDetails(c, http.StatusBadRequest, "VALIDATION_ERROR", "Validation failed.", valErr.Details)
			return
		}
		if errors.Is(err, storage.ErrNotConfigured) {
			response.Error(c, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "Photo storage is not configured on the server.")
			return
		}
		logInternalPropertiesError("create_property", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusCreated, created)
}

// ListOwner handles GET /api/v1/owner/properties and returns only properties owned by the authenticated OWNER.
func (h *Handler) ListOwner(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	limit, offset, err := parsePaginationQuery(c)
	if err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}

	res, err := h.service.ListOwnerProperties(c.Request.Context(), authUser, limit, offset)
	if err != nil {
		logInternalPropertiesError("list_owner_properties", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, res)
}

// ListPublished handles GET /api/v1/properties and returns PUBLISHED properties for discovery.
func (h *Handler) ListPublished(c *gin.Context) {
	if _, ok := middleware.GetAuthUser(c); !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	limit, offset, err := parsePaginationQuery(c)
	if err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		return
	}

	res, err := h.service.ListPublishedProperties(c.Request.Context(), limit, offset)
	if err != nil {
		logInternalPropertiesError("list_published_properties", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, res)
}

// UpdateOwner handles PATCH /api/v1/owner/properties/:id and enforces owner_id == authUser.UserID.
func (h *Handler) UpdateOwner(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	propID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxCreatePropertyBodyBytes)

	var req UpdatePropertyRequest
	var files UpdatePropertyFiles

	contentType := strings.ToLower(c.GetHeader("Content-Type"))
	if strings.Contains(contentType, "multipart/form-data") {
		form, err := c.MultipartForm()
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Total upload size exceeds allowed limit.")
				return
			}
			response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid multipart form payload.")
			return
		}

		payloadRaw := c.PostForm("payload")
		if strings.TrimSpace(payloadRaw) == "" && len(form.Value["payload"]) > 0 {
			payloadRaw = form.Value["payload"][0]
		}
		if strings.TrimSpace(payloadRaw) == "" {
			response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Missing payload field.")
			return
		}
		if err := json.Unmarshal([]byte(payloadRaw), &req); err != nil {
			response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON in payload field.")
			return
		}

		if coverHeaders := form.File["cover_image"]; len(coverHeaders) > 0 {
			if len(coverHeaders) > 1 {
				response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Only one cover_image may be uploaded.")
				return
			}
			coverFiles, readErr := readMultipartImages(coverHeaders)
			if readErr != nil {
				response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", readErr.Error())
				return
			}
			if len(coverFiles) == 1 {
				files.CoverImage = &coverFiles[0]
			}
		}

		if galleryHeaders := form.File["gallery_images"]; len(galleryHeaders) > 0 {
			galleryFiles, readErr := readMultipartImages(galleryHeaders)
			if readErr != nil {
				response.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", readErr.Error())
				return
			}
			files.GalleryImages = galleryFiles
		}
	} else {
		if err := c.ShouldBindJSON(&req); err != nil {
			response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON request body.")
			return
		}
	}

	updated, err := h.service.UpdateOwnerProperty(c.Request.Context(), authUser, propID, req, files)
	if err != nil {
		var valErr *ValidationError
		if errors.As(err, &valErr) {
			response.ErrorWithDetails(c, http.StatusBadRequest, "VALIDATION_ERROR", "Validation failed.", valErr.Details)
			return
		}
		if errors.Is(err, storage.ErrNotConfigured) {
			response.Error(c, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "Photo storage is not configured on the server.")
			return
		}
		if errors.Is(err, ErrPropertyNotFound) {
			response.Error(c, http.StatusNotFound, "PROPERTY_NOT_FOUND", "Property not found.")
			return
		}
		logInternalPropertiesError("update_owner_property", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, updated)
}

// GetOwner handles GET /api/v1/owner/properties/:id and enforces owner_id == authUser.UserID.
func (h *Handler) GetOwner(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	propID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	prop, err := h.service.GetOwnerProperty(c.Request.Context(), authUser, propID)
	if err != nil {
		if errors.Is(err, ErrPropertyNotFound) {
			response.Error(c, http.StatusNotFound, "PROPERTY_NOT_FOUND", "Property not found.")
			return
		}
		logInternalPropertiesError("get_owner_property", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, prop)
}

// GetByID handles GET /api/v1/properties/:id, enforcing ownership for OWNER and PUBLISHED status for TENANT.
func (h *Handler) GetByID(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	propID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	prop, err := h.service.GetPropertyByID(c.Request.Context(), authUser, propID)
	if err != nil {
		if errors.Is(err, ErrPropertyNotFound) {
			response.Error(c, http.StatusNotFound, "PROPERTY_NOT_FOUND", "Property not found.")
			return
		}
		logInternalPropertiesError("get_property", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, prop)
}

// DeleteOwner handles DELETE /api/v1/owner/properties/:id and enforces ownership & booking history rules.
func (h *Handler) DeleteOwner(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	propID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	if err := h.service.DeleteOwnerProperty(c.Request.Context(), authUser, propID); err != nil {
		if errors.Is(err, ErrPropertyNotFound) {
			response.Error(c, http.StatusNotFound, "PROPERTY_NOT_FOUND", "Property not found.")
			return
		}
		if errors.Is(err, ErrPropertyHasBookingHistory) {
			response.Error(c, http.StatusConflict, "PROPERTY_HAS_BOOKING_HISTORY", "Properti tidak dapat dihapus karena memiliki booking aktif atau riwayat booking.")
			return
		}
		if errors.Is(err, ErrPropertyHasReports) {
			response.Error(c, http.StatusConflict, "PROPERTY_HAS_REPORTS", "Properti tidak dapat dihapus karena memiliki riwayat laporan.")
			return
		}
		logInternalPropertiesError("delete_owner_property", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, gin.H{
		"deleted": true,
		"id":      propID.String(),
	})
}

func parsePaginationQuery(c *gin.Context) (int, int, error) {
	limit := defaultListLimit
	offset := 0

	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			return 0, 0, errors.New("limit must be a positive integer")
		}
		limit = v
	}
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			return 0, 0, errors.New("offset must be a non-negative integer")
		}
		offset = v
	}

	return limit, offset, nil
}

func parseUUIDParam(c *gin.Context, param string) (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param(param)))
	if err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid property ID.")
		return uuid.Nil, false
	}
	return id, true
}

func readMultipartImages(headers []*multipart.FileHeader) ([]UploadedPhotoFile, error) {
	out := make([]UploadedPhotoFile, 0, len(headers))
	for _, fh := range headers {
		if fh.Size > MaxPhotoSizeBytes {
			return nil, errors.New("each photo must be at most 5 MB")
		}
		f, err := fh.Open()
		if err != nil {
			return nil, errors.New("failed to read uploaded photo")
		}
		data, readErr := io.ReadAll(io.LimitReader(f, MaxPhotoSizeBytes+1))
		_ = f.Close()
		if readErr != nil {
			return nil, errors.New("failed to read uploaded photo")
		}
		if len(data) > MaxPhotoSizeBytes {
			return nil, errors.New("each photo must be at most 5 MB")
		}
		out = append(out, UploadedPhotoFile{Data: data})
	}
	return out, nil
}

func logInternalPropertiesError(operation string, err error) {
	if err == nil {
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		log.Printf("properties: %s internal database error (sqlstate=%s constraint=%s): %s", operation, pgErr.Code, pgErr.ConstraintName, pgErr.Message)
		return
	}
	log.Printf("properties: %s internal error: %v", operation, err)
}
