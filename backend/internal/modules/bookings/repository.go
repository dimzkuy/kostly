package bookings

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const dbQueryTimeout = 10 * time.Second

var (
	ErrRoomNotFound            = errors.New("room not found")
	ErrRoomNotBookable         = errors.New("room or property is not available for booking")
	ErrBookingNotFound         = errors.New("booking not found")
	ErrBookingForbidden        = errors.New("forbidden access to booking")
	ErrInvalidStatusTransition = errors.New("invalid booking status transition")
	ErrDuplicateActiveBooking  = errors.New("duplicate active booking for the same room and dates")
	ErrBookingOverlap          = errors.New("selected dates overlap with an approved booking")
)

const (
	StatusPending   = "PENDING"
	StatusApproved  = "APPROVED"
	StatusRejected  = "REJECTED"
	StatusCancelled = "CANCELLED"
	StatusExpired   = "EXPIRED"
)

// CreateBookingParams holds validated parameters for inserting a booking in PostgreSQL.
type CreateBookingParams struct {
	TenantID       uuid.UUID
	RoomID         uuid.UUID
	StartDate      time.Time
	EndDate        time.Time
	DurationMonths int
}

// ListBookingsParams holds pagination and optional status filter for listing bookings.
type ListBookingsParams struct {
	Status string
	Limit  int
	Offset int
}

// BookingRecord represents a booking joined with property, room, cover image, and tenant name.
type BookingRecord struct {
	ID                   uuid.UUID
	TenantID             uuid.UUID
	TenantName           string
	PropertyID           uuid.UUID
	PropertyOwnerID      uuid.UUID
	PropertyName         string
	PropertyCity         string
	PropertyProvince     string
	PropertyCoverPath    *string
	RoomID               uuid.UUID
	RoomName             string
	StartDate            time.Time
	EndDate              time.Time
	DurationMonths       int
	MonthlyPriceSnapshot int64
	TotalPrice           int64
	Status               string
	DecisionNote         *string
	DecidedAt            *time.Time
	CancelledBy          *uuid.UUID
	CancellationReason   *string
	CancelledAt          *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// ListBookingsResult holds a paginated list of BookingRecord items and total count.
type ListBookingsResult struct {
	Items []BookingRecord
	Total int
}

// Repository defines transactional persistence operations for bookings.
type Repository interface {
	CreateBooking(ctx context.Context, params CreateBookingParams) (*BookingRecord, error)
	ListTenantBookings(ctx context.Context, tenantID uuid.UUID, params ListBookingsParams) (*ListBookingsResult, error)
	ListOwnerBookings(ctx context.Context, ownerID uuid.UUID, params ListBookingsParams) (*ListBookingsResult, error)
	ApproveOwnerBooking(ctx context.Context, bookingID, ownerID uuid.UUID, decisionNote *string) (*BookingRecord, error)
	RejectOwnerBooking(ctx context.Context, bookingID, ownerID uuid.UUID, decisionNote *string) (*BookingRecord, error)
	CancelTenantBooking(ctx context.Context, bookingID, tenantID uuid.UUID, reason *string) (*BookingRecord, error)
}

type postgresRepository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a PostgreSQL-backed bookings Repository.
func NewRepository(pool *pgxpool.Pool) Repository {
	return &postgresRepository{pool: pool}
}

func (r *postgresRepository) CreateBooking(ctx context.Context, params CreateBookingParams) (*BookingRecord, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	txCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(txCtx)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tx.Rollback(txCtx)
	}()

	const roomQuery = `
		SELECT r.monthly_price, r.status, p.status
		FROM public.rooms r
		JOIN public.properties p ON p.id = r.property_id
		WHERE r.id = $1
		FOR SHARE
	`
	var monthlyPrice int64
	var roomStatus string
	var propertyStatus string
	err = tx.QueryRow(txCtx, roomQuery, params.RoomID).Scan(&monthlyPrice, &roomStatus, &propertyStatus)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRoomNotFound
		}
		return nil, err
	}
	if propertyStatus != "PUBLISHED" || roomStatus != "ACTIVE" {
		return nil, ErrRoomNotBookable
	}

	startStr := params.StartDate.Format("2006-01-02")
	endStr := params.EndDate.Format("2006-01-02")

	var hasApprovedOverlap bool
	const overlapQuery = `
		SELECT EXISTS (
			SELECT 1
			FROM public.bookings
			WHERE room_id = $1
			  AND status = 'APPROVED'
			  AND daterange(start_date, end_date, '[)') && daterange($2::date, $3::date, '[)')
		)
	`
	if err := tx.QueryRow(txCtx, overlapQuery, params.RoomID, startStr, endStr).Scan(&hasApprovedOverlap); err != nil {
		return nil, err
	}
	if hasApprovedOverlap {
		return nil, ErrBookingOverlap
	}

	var hasDuplicateActive bool
	const dupQuery = `
		SELECT EXISTS (
			SELECT 1
			FROM public.bookings
			WHERE tenant_id = $1
			  AND room_id = $2
			  AND status IN ('PENDING', 'APPROVED')
			  AND daterange(start_date, end_date, '[)') && daterange($3::date, $4::date, '[)')
		)
	`
	if err := tx.QueryRow(txCtx, dupQuery, params.TenantID, params.RoomID, startStr, endStr).Scan(&hasDuplicateActive); err != nil {
		return nil, err
	}
	if hasDuplicateActive {
		return nil, ErrDuplicateActiveBooking
	}

	totalPrice := monthlyPrice * int64(params.DurationMonths)

	const insertQuery = `
		INSERT INTO public.bookings (
			tenant_id, room_id, start_date, end_date, duration_months,
			monthly_price_snapshot, total_price, status
		)
		VALUES ($1, $2, $3::date, $4::date, $5, $6, $7, 'PENDING')
		RETURNING id
	`
	var bookingID uuid.UUID
	err = tx.QueryRow(
		txCtx,
		insertQuery,
		params.TenantID,
		params.RoomID,
		startStr,
		endStr,
		params.DurationMonths,
		monthlyPrice,
		totalPrice,
	).Scan(&bookingID)
	if err != nil {
		if mapped := mapExclusionConstraintErr(err); mapped != nil {
			return nil, mapped
		}
		return nil, err
	}

	if err := tx.Commit(txCtx); err != nil {
		return nil, err
	}

	return r.getBookingByID(ctx, bookingID)
}

func (r *postgresRepository) ListTenantBookings(ctx context.Context, tenantID uuid.UUID, params ListBookingsParams) (*ListBookingsResult, error) {
	return r.listBookings(ctx, "b.tenant_id = $1", tenantID, params)
}

func (r *postgresRepository) ListOwnerBookings(ctx context.Context, ownerID uuid.UUID, params ListBookingsParams) (*ListBookingsResult, error) {
	return r.listBookings(ctx, "p.owner_id = $1", ownerID, params)
}

func (r *postgresRepository) listBookings(ctx context.Context, ownerClause string, actorID uuid.UUID, params ListBookingsParams) (*ListBookingsResult, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	qCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	statusFilter := ""
	countArgs := []any{actorID}
	listArgs := []any{actorID, params.Limit, params.Offset}
	if params.Status != "" {
		statusFilter = " AND b.status = $2"
		countArgs = append(countArgs, params.Status)
		listArgs = []any{actorID, params.Status, params.Limit, params.Offset}
	}

	countQuery := `
		SELECT COUNT(*)
		FROM public.bookings b
		JOIN public.rooms r ON r.id = b.room_id
		JOIN public.properties p ON p.id = r.property_id
		WHERE ` + ownerClause + statusFilter

	var total int
	if err := r.pool.QueryRow(qCtx, countQuery, countArgs...).Scan(&total); err != nil {
		return nil, err
	}

	limitPlaceholder := "$2"
	offsetPlaceholder := "$3"
	if params.Status != "" {
		limitPlaceholder = "$3"
		offsetPlaceholder = "$4"
	}

	listQuery := baseSelectBookingSQL() + `
		WHERE ` + ownerClause + statusFilter + `
		ORDER BY b.created_at DESC
		LIMIT ` + limitPlaceholder + ` OFFSET ` + offsetPlaceholder

	rows, err := r.pool.Query(qCtx, listQuery, listArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]BookingRecord, 0)
	for rows.Next() {
		rec, scanErr := scanBookingRecord(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, rec)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}

	return &ListBookingsResult{
		Items: items,
		Total: total,
	}, nil
}

func (r *postgresRepository) ApproveOwnerBooking(ctx context.Context, bookingID, ownerID uuid.UUID, decisionNote *string) (*BookingRecord, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	txCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(txCtx)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tx.Rollback(txCtx)
	}()

	const lockQuery = `
		SELECT b.status, p.owner_id
		FROM public.bookings b
		JOIN public.rooms r ON r.id = b.room_id
		JOIN public.properties p ON p.id = r.property_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`
	var currentStatus string
	var propOwnerID uuid.UUID
	err = tx.QueryRow(txCtx, lockQuery, bookingID).Scan(&currentStatus, &propOwnerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBookingNotFound
		}
		return nil, err
	}
	if propOwnerID != ownerID {
		return nil, ErrBookingForbidden
	}
	if currentStatus != StatusPending {
		return nil, ErrInvalidStatusTransition
	}

	const approveQuery = `
		UPDATE public.bookings
		SET status = 'APPROVED',
			decision_note = $2,
			decided_at = now(),
			updated_at = now()
		WHERE id = $1
	`
	if _, err := tx.Exec(txCtx, approveQuery, bookingID, decisionNote); err != nil {
		if mapped := mapExclusionConstraintErr(err); mapped != nil {
			return nil, mapped
		}
		return nil, err
	}

	if err := tx.Commit(txCtx); err != nil {
		if mapped := mapExclusionConstraintErr(err); mapped != nil {
			return nil, mapped
		}
		return nil, err
	}

	return r.getBookingByID(ctx, bookingID)
}

func (r *postgresRepository) RejectOwnerBooking(ctx context.Context, bookingID, ownerID uuid.UUID, decisionNote *string) (*BookingRecord, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	txCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(txCtx)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tx.Rollback(txCtx)
	}()

	const lockQuery = `
		SELECT b.status, p.owner_id
		FROM public.bookings b
		JOIN public.rooms r ON r.id = b.room_id
		JOIN public.properties p ON p.id = r.property_id
		WHERE b.id = $1
		FOR UPDATE OF b
	`
	var currentStatus string
	var propOwnerID uuid.UUID
	err = tx.QueryRow(txCtx, lockQuery, bookingID).Scan(&currentStatus, &propOwnerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBookingNotFound
		}
		return nil, err
	}
	if propOwnerID != ownerID {
		return nil, ErrBookingForbidden
	}
	if currentStatus != StatusPending {
		return nil, ErrInvalidStatusTransition
	}

	const rejectQuery = `
		UPDATE public.bookings
		SET status = 'REJECTED',
			decision_note = $2,
			decided_at = now(),
			updated_at = now()
		WHERE id = $1
	`
	if _, err := tx.Exec(txCtx, rejectQuery, bookingID, decisionNote); err != nil {
		return nil, err
	}

	if err := tx.Commit(txCtx); err != nil {
		return nil, err
	}

	return r.getBookingByID(ctx, bookingID)
}

func (r *postgresRepository) CancelTenantBooking(ctx context.Context, bookingID, tenantID uuid.UUID, reason *string) (*BookingRecord, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	txCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	tx, err := r.pool.Begin(txCtx)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tx.Rollback(txCtx)
	}()

	const lockQuery = `
		SELECT tenant_id, status, start_date > CURRENT_DATE
		FROM public.bookings
		WHERE id = $1
		FOR UPDATE
	`
	var rowTenantID uuid.UUID
	var currentStatus string
	var isBeforeStart bool
	err = tx.QueryRow(txCtx, lockQuery, bookingID).Scan(&rowTenantID, &currentStatus, &isBeforeStart)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBookingNotFound
		}
		return nil, err
	}
	if rowTenantID != tenantID {
		return nil, ErrBookingForbidden
	}
	if currentStatus != StatusPending && !(currentStatus == StatusApproved && isBeforeStart) {
		return nil, ErrInvalidStatusTransition
	}

	const cancelQuery = `
		UPDATE public.bookings
		SET status = 'CANCELLED',
			cancelled_by = $2,
			cancellation_reason = $3,
			cancelled_at = now(),
			updated_at = now()
		WHERE id = $1
	`
	if _, err := tx.Exec(txCtx, cancelQuery, bookingID, tenantID, reason); err != nil {
		return nil, err
	}

	if err := tx.Commit(txCtx); err != nil {
		return nil, err
	}

	return r.getBookingByID(ctx, bookingID)
}

func (r *postgresRepository) getBookingByID(ctx context.Context, bookingID uuid.UUID) (*BookingRecord, error) {
	qCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	query := baseSelectBookingSQL() + ` WHERE b.id = $1`
	row := r.pool.QueryRow(qCtx, query, bookingID)
	rec, err := scanBookingRecord(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrBookingNotFound
		}
		return nil, err
	}
	return &rec, nil
}

func baseSelectBookingSQL() string {
	return `
		SELECT
			b.id,
			b.tenant_id,
			tp.full_name,
			p.id,
			p.owner_id,
			p.name,
			p.city,
			p.province,
			(
				SELECT pi.storage_path
				FROM public.property_images pi
				WHERE pi.property_id = p.id
				ORDER BY pi.sort_order ASC, pi.created_at ASC
				LIMIT 1
			) AS property_cover_path,
			r.id,
			r.name,
			b.start_date,
			b.end_date,
			b.duration_months,
			b.monthly_price_snapshot,
			b.total_price,
			b.status,
			b.decision_note,
			b.decided_at,
			b.cancelled_by,
			b.cancellation_reason,
			b.cancelled_at,
			b.created_at,
			b.updated_at
		FROM public.bookings b
		JOIN public.profiles tp ON tp.id = b.tenant_id
		JOIN public.rooms r ON r.id = b.room_id
		JOIN public.properties p ON p.id = r.property_id
	`
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanBookingRecord(s rowScanner) (BookingRecord, error) {
	var rec BookingRecord
	err := s.Scan(
		&rec.ID,
		&rec.TenantID,
		&rec.TenantName,
		&rec.PropertyID,
		&rec.PropertyOwnerID,
		&rec.PropertyName,
		&rec.PropertyCity,
		&rec.PropertyProvince,
		&rec.PropertyCoverPath,
		&rec.RoomID,
		&rec.RoomName,
		&rec.StartDate,
		&rec.EndDate,
		&rec.DurationMonths,
		&rec.MonthlyPriceSnapshot,
		&rec.TotalPrice,
		&rec.Status,
		&rec.DecisionNote,
		&rec.DecidedAt,
		&rec.CancelledBy,
		&rec.CancellationReason,
		&rec.CancelledAt,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	return rec, err
}

func mapExclusionConstraintErr(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return nil
	}
	if pgErr.Code == "23P01" {
		switch pgErr.ConstraintName {
		case "bookings_no_duplicate_tenant_active":
			return ErrDuplicateActiveBooking
		case "bookings_no_overlapping_approved":
			return ErrBookingOverlap
		}
	}
	return nil
}
