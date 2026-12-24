package notifications

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/shared/response"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Handler handles HTTP requests for the notifications module.
type Handler struct {
	service Service
}

// NewHandler creates a notifications Handler with the given Service.
func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

// List handles GET /api/v1/notifications.
func (h *Handler) List(c *gin.Context) {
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

	res, err := h.service.List(c.Request.Context(), authUser, limit, offset)
	if err != nil {
		logInternalNotificationsError("list_notifications", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, res)
}

// MarkAsRead handles PATCH /api/v1/notifications/:id/read.
func (h *Handler) MarkAsRead(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	notifID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	updated, err := h.service.MarkAsRead(c.Request.Context(), authUser, notifID)
	if err != nil {
		if errors.Is(err, ErrNotificationNotFound) {
			response.Error(c, http.StatusNotFound, "NOTIFICATION_NOT_FOUND", "Notification not found.")
			return
		}
		logInternalNotificationsError("mark_notification_read", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, updated)
}

// MarkAllAsRead handles PATCH /api/v1/notifications/read-all.
func (h *Handler) MarkAllAsRead(c *gin.Context) {
	authUser, ok := middleware.GetAuthUser(c)
	if !ok {
		response.Error(c, http.StatusUnauthorized, "AUTH_REQUIRED", "Authentication required.")
		return
	}

	res, err := h.service.MarkAllAsRead(c.Request.Context(), authUser)
	if err != nil {
		logInternalNotificationsError("mark_all_notifications_read", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, res)
}

func parsePaginationQuery(c *gin.Context) (int, int, error) {
	limit := defaultListLimit
	offset := 0

	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 {
			return 0, 0, errors.New("limit must be a positive integer.")
		}
		limit = parsed
	}
	if rawOffset := strings.TrimSpace(c.Query("offset")); rawOffset != "" {
		parsed, err := strconv.Atoi(rawOffset)
		if err != nil || parsed < 0 {
			return 0, 0, errors.New("offset must be a non-negative integer.")
		}
		offset = parsed
	}

	return limit, offset, nil
}

func parseUUIDParam(c *gin.Context, name string) (uuid.UUID, bool) {
	raw := strings.TrimSpace(c.Param(name))
	parsed, err := uuid.Parse(raw)
	if err != nil || parsed == uuid.Nil {
		response.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid notification ID.")
		return uuid.Nil, false
	}
	return parsed, true
}

func logInternalNotificationsError(action string, err error) {
	log.Printf("notifications %s error: %v", action, err)
}
