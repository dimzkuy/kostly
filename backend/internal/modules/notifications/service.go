package notifications

import (
	"context"
	"errors"
	"time"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/google/uuid"
)

const (
	defaultListLimit = 20
	maxListLimit     = 100
)

// NotificationDTO is the API representation of a notification item.
type NotificationDTO struct {
	ID        uuid.UUID      `json:"id"`
	Type      string         `json:"type"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	Data      map[string]any `json:"data,omitempty"`
	IsRead    bool           `json:"is_read"`
	ReadAt    *time.Time     `json:"read_at,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// NotificationListResponse is the paginated list response for GET /api/v1/notifications.
type NotificationListResponse struct {
	Items       []NotificationDTO `json:"items"`
	UnreadCount int               `json:"unread_count"`
	Total       int               `json:"total"`
	Limit       int               `json:"limit"`
	Offset      int               `json:"offset"`
}

// MarkAllReadResponse is returned by PATCH /api/v1/notifications/read-all.
type MarkAllReadResponse struct {
	UpdatedCount int64 `json:"updated_count"`
}

// Service defines business operations for notifications.
type Service interface {
	List(ctx context.Context, authUser middleware.AuthUser, limit, offset int) (*NotificationListResponse, error)
	MarkAsRead(ctx context.Context, authUser middleware.AuthUser, notificationID uuid.UUID) (*NotificationDTO, error)
	MarkAllAsRead(ctx context.Context, authUser middleware.AuthUser) (*MarkAllReadResponse, error)
}

type service struct {
	repo Repository
}

// NewService creates a notifications Service backed by Repository.
func NewService(repo Repository) Service {
	return &service{repo: repo}
}

func (s *service) List(ctx context.Context, authUser middleware.AuthUser, limit, offset int) (*NotificationListResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}

	limit, offset = normalizePagination(limit, offset)
	res, err := s.repo.ListByUser(ctx, authUser.UserID, limit, offset)
	if err != nil {
		return nil, err
	}

	items := make([]NotificationDTO, 0, len(res.Items))
	for i := range res.Items {
		items = append(items, toNotificationDTO(res.Items[i]))
	}

	return &NotificationListResponse{
		Items:       items,
		UnreadCount: res.UnreadCount,
		Total:       res.Total,
		Limit:       limit,
		Offset:      offset,
	}, nil
}

func (s *service) MarkAsRead(ctx context.Context, authUser middleware.AuthUser, notificationID uuid.UUID) (*NotificationDTO, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}
	if notificationID == uuid.Nil {
		return nil, ErrNotificationNotFound
	}

	rec, err := s.repo.MarkAsRead(ctx, notificationID, authUser.UserID)
	if err != nil {
		return nil, err
	}
	dto := toNotificationDTO(*rec)
	return &dto, nil
}

func (s *service) MarkAllAsRead(ctx context.Context, authUser middleware.AuthUser) (*MarkAllReadResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}

	updated, err := s.repo.MarkAllAsRead(ctx, authUser.UserID)
	if err != nil {
		return nil, err
	}
	return &MarkAllReadResponse{UpdatedCount: updated}, nil
}

func toNotificationDTO(rec NotificationRecord) NotificationDTO {
	return NotificationDTO{
		ID:        rec.ID,
		Type:      rec.Type,
		Title:     rec.Title,
		Body:      rec.Body,
		Data:      rec.Data,
		IsRead:    rec.ReadAt != nil,
		ReadAt:    rec.ReadAt,
		CreatedAt: rec.CreatedAt,
	}
}

func normalizePagination(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}
