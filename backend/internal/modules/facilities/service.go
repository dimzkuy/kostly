package facilities

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// FacilityItem represents a facility returned by GET /api/v1/facilities.
type FacilityItem struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// Service defines business operations for the facilities module.
type Service interface {
	List(ctx context.Context) ([]FacilityItem, error)
}

type service struct {
	repo Repository
}

// NewService creates a facilities Service with the given Repository.
func NewService(repo Repository) Service {
	return &service{repo: repo}
}

func (s *service) List(ctx context.Context) ([]FacilityItem, error) {
	rows, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}

	items := make([]FacilityItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, FacilityItem{
			ID:        row.ID,
			Name:      row.Name,
			CreatedAt: row.CreatedAt,
		})
	}
	return items, nil
}
