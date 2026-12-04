package facilities

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const dbQueryTimeout = 5 * time.Second

// Facility represents a row in public.facilities.
type Facility struct {
	ID        uuid.UUID
	Name      string
	CreatedAt time.Time
}

// Repository defines persistence operations for the facilities module.
type Repository interface {
	List(ctx context.Context) ([]Facility, error)
}

type postgresRepository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a PostgreSQL-backed facilities Repository.
func NewRepository(pool *pgxpool.Pool) Repository {
	return &postgresRepository{pool: pool}
}

func (r *postgresRepository) List(ctx context.Context) ([]Facility, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	queryCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	const query = `
		SELECT id, name, created_at
		FROM public.facilities
		ORDER BY name ASC
	`

	rows, err := r.pool.Query(queryCtx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	facilities := make([]Facility, 0)
	for rows.Next() {
		var f Facility
		if err := rows.Scan(&f.ID, &f.Name, &f.CreatedAt); err != nil {
			return nil, err
		}
		facilities = append(facilities, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return facilities, nil
}
