package bookings

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/shared/response"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// Handler handles HTTP requests for the bookings module.
type Handler struct {
	service Service
}

// NewHandler creates a bookings Handler with the given Service.
func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

// Create handles POST /api/v1/bookings (TENANT).
func (h *Handler) Create(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	var req CreateBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON request body.")
		return
	}

	created, err := h.service.CreateBooking(c.Request.Context(), authUser, req)
	if err != nil {
		handleBookingError(c, "create_booking", err)
		return
	}

	response.Success(c, http.StatusCreated, created)
}

// ListTenant handles GET /api/v1/bookings (TENANT).
func (h *Handler) ListTenant(c *gin.Context) {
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

	res, err := h.service.ListTenantBookings(c.Request.Context(), authUser, c.Query("status"), limit, offset)
	if err != nil {
		handleBookingError(c, "list_tenant_bookings", err)
		return
	}

	response.Success(c, http.StatusOK, res)
}

// ListOwner handles GET /api/v1/owner/bookings (OWNER).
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

	res, err := h.service.ListOwnerBookings(c.Request.Context(), authUser, c.Query("status"), limit, offset)
	if err != nil {
		handleBookingError(c, "list_owner_bookings", err)
		return
	}

	response.Success(c, http.StatusOK, res)
}

// Approve handles PATCH /api/v1/owner/bookings/:id/approve (OWNER).
func (h *Handler) Approve(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	bookingID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	var req DecisionRequest
	if err := bindOptionalJSON(c, &req); err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON request body.")
		return
	}

	updated, err := h.service.ApproveOwnerBooking(c.Request.Context(), authUser, bookingID, req)
	if err != nil {
		handleBookingError(c, "approve_booking", err)
		return
	}

	response.Success(c, http.StatusOK, updated)
}

// Reject handles PATCH /api/v1/owner/bookings/:id/reject (OWNER).
func (h *Handler) Reject(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	bookingID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	var req DecisionRequest
	if err := bindOptionalJSON(c, &req); err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON request body.")
		return
	}

	updated, err := h.service.RejectOwnerBooking(c.Request.Context(), authUser, bookingID, req)
	if err != nil {
		handleBookingError(c, "reject_booking", err)
		return
	}

	response.Success(c, http.StatusOK, updated)
}

// Cancel handles PATCH /api/v1/bookings/:id/cancel (TENANT).
func (h *Handler) Cancel(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	bookingID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	var req CancelRequest
	if err := bindOptionalJSON(c, &req); err != nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid JSON request body.")
		return
	}

	updated, err := h.service.CancelTenantBooking(c.Request.Context(), authUser, bookingID, req)
	if err != nil {
		handleBookingError(c, "cancel_booking", err)
		return
	}

	response.Success(c, http.StatusOK, updated)
}

func bindOptionalJSON(c *gin.Context, dst any) error {
	if c.Request.Body == nil || c.Request.ContentLength == 0 {
		return nil
	}
	err := c.ShouldBindJSON(dst)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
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
	if err != nil || id == uuid.Nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid booking ID.")
		return uuid.Nil, false
	}
	return id, true
}

func handleBookingError(c *gin.Context, operation string, err error) {
	var valErr *ValidationError
	if errors.As(err, &valErr) {
		response.ErrorWithDetails(c, http.StatusBadRequest, "VALIDATION_ERROR", "Validation failed.", valErr.Details)
		return
	}
	switch {
	case errors.Is(err, ErrRoomNotFound):
		response.Error(c, http.StatusNotFound, "ROOM_NOT_FOUND", "Room not found.")
	case errors.Is(err, ErrRoomNotBookable):
		response.Error(c, http.StatusBadRequest, "ROOM_NOT_BOOKABLE", "This room is not available for booking.")
	case errors.Is(err, ErrBookingNotFound):
		response.Error(c, http.StatusNotFound, "BOOKING_NOT_FOUND", "Booking not found.")
	case errors.Is(err, ErrBookingForbidden):
		response.Error(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to access this booking.")
	case errors.Is(err, ErrDuplicateActiveBooking):
		response.Error(c, http.StatusConflict, "DUPLICATE_BOOKING", "You already have an active booking for this room and date range.")
	case errors.Is(err, ErrBookingOverlap):
		response.Error(c, http.StatusConflict, "BOOKING_OVERLAP", "Selected dates overlap with an approved booking.")
	case errors.Is(err, ErrInvalidStatusTransition):
		response.Error(c, http.StatusConflict, "INVALID_STATUS_TRANSITION", "Booking cannot transition from its current status.")
	default:
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			log.Printf("bookings: %s internal database error (sqlstate=%s constraint=%s): %s", operation, pgErr.Code, pgErr.ConstraintName, pgErr.Message)
		} else {
			log.Printf("bookings: %s internal error: %v", operation, err)
		}
		response.InternalError(c)
	}
}
