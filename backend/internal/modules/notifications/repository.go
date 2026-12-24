package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const dbQueryTimeout = 10 * time.Second

// Notification event type constants stored in public.notifications.type.
const (
	TypeBookingCreated   = "BOOKING_CREATED"
	TypeBookingApproved  = "BOOKING_APPROVED"
	TypeBookingRejected  = "BOOKING_REJECTED"
	TypeBookingCancelled = "BOOKING_CANCELLED"
)

// ErrNotificationNotFound indicates the notification does not exist or does not belong to the caller.
var ErrNotificationNotFound = errors.New("notification not found")

// InsertParams holds validated fields to insert a notification within an existing transaction.
type InsertParams struct {
	UserID uuid.UUID
	Type   string
	Title  string
	Body   string
	Data   map[string]any
}

// NotificationRecord represents a row in public.notifications.
type NotificationRecord struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	Type      string
	Title     string
	Body      string
	Data      map[string]any
	ReadAt    *time.Time
	CreatedAt time.Time
}

// ListNotificationsResult holds paginated notifications plus total and unread counts.
type ListNotificationsResult struct {
	Items       []NotificationRecord
	Total       int
	UnreadCount int
}

// Repository defines persistence operations for notifications.
type Repository interface {
	ListByUser(ctx context.Context, userID uuid.UUID, limit, offset int) (*ListNotificationsResult, error)
	MarkAsRead(ctx context.Context, notificationID, userID uuid.UUID) (*NotificationRecord, error)
	MarkAllAsRead(ctx context.Context, userID uuid.UUID) (int64, error)
}

type postgresRepository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a PostgreSQL-backed notifications Repository.
func NewRepository(pool *pgxpool.Pool) Repository {
	return &postgresRepository{pool: pool}
}

// InsertTx inserts a notification record using an existing caller-managed pgx transaction.
// It never commits or rolls back tx, allowing atomic persistence with the triggering mutation.
func InsertTx(ctx context.Context, tx pgx.Tx, params InsertParams) error {
	if tx == nil {
		return errors.New("transaction is nil")
	}
	if params.UserID == uuid.Nil {
		return errors.New("notification recipient user_id is required")
	}
	typ := strings.TrimSpace(params.Type)
	title := strings.TrimSpace(params.Title)
	body := strings.TrimSpace(params.Body)
	if typ == "" || title == "" || body == "" {
		return errors.New("notification type, title, and body are required")
	}

	var dataJSON *string
	if len(params.Data) > 0 {
		raw, err := json.Marshal(params.Data)
		if err != nil {
			return err
		}
		s := string(raw)
		dataJSON = &s
	}

	const insertQuery = `
		INSERT INTO public.notifications (user_id, type, title, body, data)
		VALUES ($1, $2, $3, $4, $5::jsonb)
	`
	_, err := tx.Exec(ctx, insertQuery, params.UserID, typ, title, body, dataJSON)
	return err
}

func (r *postgresRepository) ListByUser(ctx context.Context, userID uuid.UUID, limit, offset int) (*ListNotificationsResult, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	qCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	var total int
	var unreadCount int
	const countQuery = `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE read_at IS NULL)
		FROM public.notifications
		WHERE user_id = $1
	`
	if err := r.pool.QueryRow(qCtx, countQuery, userID).Scan(&total, &unreadCount); err != nil {
		return nil, err
	}

	const listQuery = `
		SELECT id, user_id, type, title, body, data, read_at, created_at
		FROM public.notifications
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2 OFFSET $3
	`
	rows, err := r.pool.Query(qCtx, listQuery, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]NotificationRecord, 0)
	for rows.Next() {
		rec, scanErr := scanNotificationRecord(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, rec)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}

	return &ListNotificationsResult{
		Items:       items,
		Total:       total,
		UnreadCount: unreadCount,
	}, nil
}

func (r *postgresRepository) MarkAsRead(ctx context.Context, notificationID, userID uuid.UUID) (*NotificationRecord, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	qCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	const updateQuery = `
		UPDATE public.notifications
		SET read_at = COALESCE(read_at, now())
		WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, type, title, body, data, read_at, created_at
	`
	rec, err := scanNotificationRecord(r.pool.QueryRow(qCtx, updateQuery, notificationID, userID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotificationNotFound
		}
		return nil, err
	}
	return &rec, nil
}

func (r *postgresRepository) MarkAllAsRead(ctx context.Context, userID uuid.UUID) (int64, error) {
	if r.pool == nil {
		return 0, errors.New("database pool is not initialized")
	}

	qCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	const updateAllQuery = `
		UPDATE public.notifications
		SET read_at = now()
		WHERE user_id = $1 AND read_at IS NULL
	`
	tag, err := r.pool.Exec(qCtx, updateAllQuery, userID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanNotificationRecord(s rowScanner) (NotificationRecord, error) {
	var rec NotificationRecord
	var rawData []byte
	err := s.Scan(
		&rec.ID,
		&rec.UserID,
		&rec.Type,
		&rec.Title,
		&rec.Body,
		&rawData,
		&rec.ReadAt,
		&rec.CreatedAt,
	)
	if err != nil {
		return NotificationRecord{}, err
	}
	if len(rawData) > 0 {
		var parsed map[string]any
		if unmarshalErr := json.Unmarshal(rawData, &parsed); unmarshalErr != nil {
			return NotificationRecord{}, unmarshalErr
		}
		rec.Data = parsed
	}
	return rec, nil
}
