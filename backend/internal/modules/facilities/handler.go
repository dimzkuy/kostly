package facilities

import (
	"log"
	"net/http"

	"github.com/dimzkuy/kostly/internal/shared/response"
	"github.com/gin-gonic/gin"
)

// Handler handles HTTP requests for the facilities module.
type Handler struct {
	service Service
}

// NewHandler creates a facilities Handler with the given Service.
func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

// List handles GET /api/v1/facilities and returns all available facilities.
func (h *Handler) List(c *gin.Context) {
	items, err := h.service.List(c.Request.Context())
	if err != nil {
		log.Printf("facilities: list internal error: %v", err)
		response.InternalError(c)
		return
	}

	response.Success(c, http.StatusOK, items)
}
