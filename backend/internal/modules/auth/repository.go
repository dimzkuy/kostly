package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const dbQueryTimeout = 5 * time.Second

// ErrProfileNotFound is returned when no profile record exists for the given user ID.
var ErrProfileNotFound = errors.New("profile not found")

// Profile represents a user profile row from public.profiles.
type Profile struct {
	ID          uuid.UUID
	FirebaseUID *string
	Role        string
	FullName    string
	Phone       *string
	AvatarPath  *string
	IsActive    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Repository defines persistence operations for the auth module.
type Repository interface {
	GetByID(ctx context.Context, userID uuid.UUID) (*Profile, error)
	GetByFirebaseUID(ctx context.Context, firebaseUID string) (*Profile, error)
	Provision(ctx context.Context, id uuid.UUID, firebaseUID, role, fullName string) (*Profile, bool, error)
	UpdateProfile(ctx context.Context, userID uuid.UUID, updateFullName bool, fullName string, updatePhone bool, phone *string) (*Profile, error)
	UpdateAvatarPath(ctx context.Context, userID uuid.UUID, avatarPath *string) (*Profile, error)
}

type postgresRepository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a PostgreSQL-backed auth Repository using the injected pool.
func NewRepository(pool *pgxpool.Pool) Repository {
	return &postgresRepository{pool: pool}
}

func (r *postgresRepository) GetByID(ctx context.Context, userID uuid.UUID) (*Profile, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	queryCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	const query = `
		SELECT id, firebase_uid, role, full_name, phone, avatar_path, is_active, created_at, updated_at
		FROM public.profiles
		WHERE id = $1
	`

	var p Profile
	err := r.pool.QueryRow(queryCtx, query, userID).Scan(
		&p.ID,
		&p.FirebaseUID,
		&p.Role,
		&p.FullName,
		&p.Phone,
		&p.AvatarPath,
		&p.IsActive,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProfileNotFound
		}
		return nil, err
	}

	return &p, nil
}

func (r *postgresRepository) GetByFirebaseUID(ctx context.Context, firebaseUID string) (*Profile, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	queryCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	const query = `
		SELECT id, firebase_uid, role, full_name, phone, avatar_path, is_active, created_at, updated_at
		FROM public.profiles
		WHERE firebase_uid = $1
	`

	var p Profile
	err := r.pool.QueryRow(queryCtx, query, firebaseUID).Scan(
		&p.ID,
		&p.FirebaseUID,
		&p.Role,
		&p.FullName,
		&p.Phone,
		&p.AvatarPath,
		&p.IsActive,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProfileNotFound
		}
		return nil, err
	}

	return &p, nil
}

func (r *postgresRepository) Provision(ctx context.Context, id uuid.UUID, firebaseUID, role, fullName string) (*Profile, bool, error) {
	if r.pool == nil {
		return nil, false, errors.New("database pool is not initialized")
	}

	queryCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	const insertQuery = `
		INSERT INTO public.profiles (id, firebase_uid, role, full_name)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (firebase_uid) WHERE firebase_uid IS NOT NULL DO NOTHING
		RETURNING id, firebase_uid, role, full_name, phone, avatar_path, is_active, created_at, updated_at
	`

	var p Profile
	err := r.pool.QueryRow(queryCtx, insertQuery, id, firebaseUID, role, fullName).Scan(
		&p.ID,
		&p.FirebaseUID,
		&p.Role,
		&p.FullName,
		&p.Phone,
		&p.AvatarPath,
		&p.IsActive,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if err == nil {
		return &p, true, nil
	}

	if errors.Is(err, pgx.ErrNoRows) {
		existing, fetchErr := r.GetByFirebaseUID(ctx, firebaseUID)
		if fetchErr != nil {
			return nil, false, fetchErr
		}
		return existing, false, nil
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		existing, fetchErr := r.GetByFirebaseUID(ctx, firebaseUID)
		if fetchErr == nil {
			return existing, false, nil
		}
	}

	return nil, false, err
}

func (r *postgresRepository) UpdateProfile(
	ctx context.Context,
	userID uuid.UUID,
	updateFullName bool,
	fullName string,
	updatePhone bool,
	phone *string,
) (*Profile, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	queryCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	const query = `
		UPDATE public.profiles
		SET
			full_name = CASE WHEN $2::boolean THEN $3 ELSE full_name END,
			phone = CASE WHEN $4::boolean THEN $5 ELSE phone END,
			updated_at = now()
		WHERE id = $1 AND is_active = true
		RETURNING id, firebase_uid, role, full_name, phone, avatar_path, is_active, created_at, updated_at
	`

	var p Profile
	err := r.pool.QueryRow(queryCtx, query, userID, updateFullName, fullName, updatePhone, phone).Scan(
		&p.ID,
		&p.FirebaseUID,
		&p.Role,
		&p.FullName,
		&p.Phone,
		&p.AvatarPath,
		&p.IsActive,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProfileNotFound
		}
		return nil, err
	}

	return &p, nil
}

func (r *postgresRepository) UpdateAvatarPath(ctx context.Context, userID uuid.UUID, avatarPath *string) (*Profile, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	queryCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	const query = `
		UPDATE public.profiles
		SET avatar_path = $2, updated_at = now()
		WHERE id = $1 AND is_active = true
		RETURNING id, firebase_uid, role, full_name, phone, avatar_path, is_active, created_at, updated_at
	`

	var p Profile
	err := r.pool.QueryRow(queryCtx, query, userID, avatarPath).Scan(
		&p.ID,
		&p.FirebaseUID,
		&p.Role,
		&p.FullName,
		&p.Phone,
		&p.AvatarPath,
		&p.IsActive,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrProfileNotFound
		}
		return nil, err
	}

	return &p, nil
}
