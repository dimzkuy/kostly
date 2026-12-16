package bookings

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/storage"
	"github.com/google/uuid"
)

const (
	defaultListLimit  = 20
	maxListLimit      = 100
	maxDurationMonths = 24
	defaultPhotoTTL   = 15 * time.Minute
)

// ValidationError captures field-level validation failures.
type ValidationError struct {
	Details map[string]string
}

func (e *ValidationError) Error() string {
	return "validation failed"
}

// CreateBookingRequest is the JSON payload for POST /api/v1/bookings.
type CreateBookingRequest struct {
	RoomID         string `json:"room_id"`
	StartDate      string `json:"start_date"`
	DurationMonths int    `json:"duration_months"`
}

// DecisionRequest is the optional JSON payload for owner approve/reject actions.
type DecisionRequest struct {
	DecisionNote string `json:"decision_note"`
}

// CancelRequest is the optional JSON payload for tenant cancellation.
type CancelRequest struct {
	CancellationReason string `json:"cancellation_reason"`
}

// BookingResponse is the API representation of a booking record.
type BookingResponse struct {
	ID                   uuid.UUID  `json:"id"`
	TenantID             uuid.UUID  `json:"tenant_id"`
	TenantName           string     `json:"tenant_name"`
	PropertyID           uuid.UUID  `json:"property_id"`
	PropertyName         string     `json:"property_name"`
	PropertyCity         string     `json:"property_city"`
	PropertyProvince     string     `json:"property_province"`
	PropertyImage        *string    `json:"property_image,omitempty"`
	RoomID               uuid.UUID  `json:"room_id"`
	RoomName             string     `json:"room_name"`
	StartDate            string     `json:"start_date"`
	EndDate              string     `json:"end_date"`
	DurationMonths       int        `json:"duration_months"`
	MonthlyPriceSnapshot int64      `json:"monthly_price_snapshot"`
	TotalPrice           int64      `json:"total_price"`
	Status               string     `json:"status"`
	DecisionNote         *string    `json:"decision_note,omitempty"`
	DecidedAt            *time.Time `json:"decided_at,omitempty"`
	CancelledBy          *uuid.UUID `json:"cancelled_by,omitempty"`
	CancellationReason   *string    `json:"cancellation_reason,omitempty"`
	CancelledAt          *time.Time `json:"cancelled_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// BookingListResponse is a paginated list of bookings.
type BookingListResponse struct {
	Items  []BookingResponse `json:"items"`
	Total  int               `json:"total"`
	Limit  int               `json:"limit"`
	Offset int               `json:"offset"`
}

// Service defines business operations for the bookings module.
type Service interface {
	CreateBooking(ctx context.Context, authUser middleware.AuthUser, req CreateBookingRequest) (*BookingResponse, error)
	ListTenantBookings(ctx context.Context, authUser middleware.AuthUser, status string, limit, offset int) (*BookingListResponse, error)
	ListOwnerBookings(ctx context.Context, authUser middleware.AuthUser, status string, limit, offset int) (*BookingListResponse, error)
	ApproveOwnerBooking(ctx context.Context, authUser middleware.AuthUser, bookingID uuid.UUID, req DecisionRequest) (*BookingResponse, error)
	RejectOwnerBooking(ctx context.Context, authUser middleware.AuthUser, bookingID uuid.UUID, req DecisionRequest) (*BookingResponse, error)
	CancelTenantBooking(ctx context.Context, authUser middleware.AuthUser, bookingID uuid.UUID, req CancelRequest) (*BookingResponse, error)
}

type service struct {
	repo      Repository
	storage   storage.Client
	bucket    string
	signedTTL time.Duration
	nowFn     func() time.Time
}

// NewService creates a bookings Service backed by Repository and optional Storage client.
func NewService(repo Repository, storageClient storage.Client, bucket string, signedTTL time.Duration) Service {
	b := strings.TrimSpace(bucket)
	if b == "" {
		b = "kost-photos"
	}
	ttl := signedTTL
	if ttl <= 0 {
		ttl = defaultPhotoTTL
	}
	return &service{
		repo:      repo,
		storage:   storageClient,
		bucket:    b,
		signedTTL: ttl,
		nowFn:     time.Now,
	}
}

func (s *service) CreateBooking(ctx context.Context, authUser middleware.AuthUser, req CreateBookingRequest) (*BookingResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}

	details := make(map[string]string)

	roomID, err := uuid.Parse(strings.TrimSpace(req.RoomID))
	if err != nil || roomID == uuid.Nil {
		details["room_id"] = "Valid room_id is required."
	}

	startStr := strings.TrimSpace(req.StartDate)
	startDate, parseErr := time.Parse("2006-01-02", startStr)
	if parseErr != nil {
		details["start_date"] = "start_date must use YYYY-MM-DD format."
	} else {
		now := s.nowFn().UTC()
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		if startDate.Before(today) {
			details["start_date"] = "start_date cannot be in the past."
		}
	}

	if req.DurationMonths < 1 || req.DurationMonths > maxDurationMonths {
		details["duration_months"] = "duration_months must be between 1 and 24."
	}

	if len(details) > 0 {
		return nil, &ValidationError{Details: details}
	}

	endDate := computeCalendarEndDate(startDate, req.DurationMonths)
	if !endDate.After(startDate) {
		return nil, &ValidationError{
			Details: map[string]string{
				"duration_months": "end_date must be after start_date.",
			},
		}
	}

	rec, err := s.repo.CreateBooking(ctx, CreateBookingParams{
		TenantID:       authUser.UserID,
		RoomID:         roomID,
		StartDate:      startDate,
		EndDate:        endDate,
		DurationMonths: req.DurationMonths,
	})
	if err != nil {
		return nil, err
	}

	return s.toBookingResponse(ctx, rec), nil
}

func (s *service) ListTenantBookings(ctx context.Context, authUser middleware.AuthUser, status string, limit, offset int) (*BookingListResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}
	normStatus, err := normalizeBookingStatusFilter(status)
	if err != nil {
		return nil, err
	}
	limit, offset = normalizePagination(limit, offset)

	res, err := s.repo.ListTenantBookings(ctx, authUser.UserID, ListBookingsParams{
		Status: normStatus,
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, err
	}
	return s.toBookingListResponse(ctx, res, limit, offset), nil
}

func (s *service) ListOwnerBookings(ctx context.Context, authUser middleware.AuthUser, status string, limit, offset int) (*BookingListResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}
	normStatus, err := normalizeBookingStatusFilter(status)
	if err != nil {
		return nil, err
	}
	limit, offset = normalizePagination(limit, offset)

	res, err := s.repo.ListOwnerBookings(ctx, authUser.UserID, ListBookingsParams{
		Status: normStatus,
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, err
	}
	return s.toBookingListResponse(ctx, res, limit, offset), nil
}

func (s *service) ApproveOwnerBooking(ctx context.Context, authUser middleware.AuthUser, bookingID uuid.UUID, req DecisionRequest) (*BookingResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}
	note, valErr := validateOptionalText("decision_note", req.DecisionNote, 500)
	if valErr != nil {
		return nil, valErr
	}
	rec, err := s.repo.ApproveOwnerBooking(ctx, bookingID, authUser.UserID, note)
	if err != nil {
		return nil, err
	}
	return s.toBookingResponse(ctx, rec), nil
}

func (s *service) RejectOwnerBooking(ctx context.Context, authUser middleware.AuthUser, bookingID uuid.UUID, req DecisionRequest) (*BookingResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}
	note, valErr := validateOptionalText("decision_note", req.DecisionNote, 500)
	if valErr != nil {
		return nil, valErr
	}
	rec, err := s.repo.RejectOwnerBooking(ctx, bookingID, authUser.UserID, note)
	if err != nil {
		return nil, err
	}
	return s.toBookingResponse(ctx, rec), nil
}

func (s *service) CancelTenantBooking(ctx context.Context, authUser middleware.AuthUser, bookingID uuid.UUID, req CancelRequest) (*BookingResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}
	reason, valErr := validateOptionalText("cancellation_reason", req.CancellationReason, 500)
	if valErr != nil {
		return nil, valErr
	}
	rec, err := s.repo.CancelTenantBooking(ctx, bookingID, authUser.UserID, reason)
	if err != nil {
		return nil, err
	}
	return s.toBookingResponse(ctx, rec), nil
}

func (s *service) toBookingResponse(ctx context.Context, rec *BookingRecord) *BookingResponse {
	resp := &BookingResponse{
		ID:                   rec.ID,
		TenantID:             rec.TenantID,
		TenantName:           rec.TenantName,
		PropertyID:           rec.PropertyID,
		PropertyName:         rec.PropertyName,
		PropertyCity:         rec.PropertyCity,
		PropertyProvince:     rec.PropertyProvince,
		RoomID:               rec.RoomID,
		RoomName:             rec.RoomName,
		StartDate:            rec.StartDate.Format("2006-01-02"),
		EndDate:              rec.EndDate.Format("2006-01-02"),
		DurationMonths:       rec.DurationMonths,
		MonthlyPriceSnapshot: rec.MonthlyPriceSnapshot,
		TotalPrice:           rec.TotalPrice,
		Status:               rec.Status,
		DecisionNote:         rec.DecisionNote,
		DecidedAt:            rec.DecidedAt,
		CancelledBy:          rec.CancelledBy,
		CancellationReason:   rec.CancellationReason,
		CancelledAt:          rec.CancelledAt,
		CreatedAt:            rec.CreatedAt,
		UpdatedAt:            rec.UpdatedAt,
	}
	if rec.PropertyCoverPath != nil && *rec.PropertyCoverPath != "" && s.storage != nil {
		if signed, err := s.storage.CreateSignedURL(ctx, s.bucket, *rec.PropertyCoverPath, s.signedTTL); err == nil {
			resp.PropertyImage = &signed
		}
	}
	return resp
}

func (s *service) toBookingListResponse(ctx context.Context, res *ListBookingsResult, limit, offset int) *BookingListResponse {
	items := make([]BookingResponse, 0, len(res.Items))
	for i := range res.Items {
		items = append(items, *s.toBookingResponse(ctx, &res.Items[i]))
	}
	return &BookingListResponse{
		Items:  items,
		Total:  res.Total,
		Limit:  limit,
		Offset: offset,
	}
}

func normalizeBookingStatusFilter(raw string) (string, error) {
	st := strings.ToUpper(strings.TrimSpace(raw))
	if st == "" || st == "ALL" {
		return "", nil
	}
	switch st {
	case StatusPending, StatusApproved, StatusRejected, StatusCancelled, StatusExpired:
		return st, nil
	default:
		return "", &ValidationError{
			Details: map[string]string{
				"status": "Invalid booking status filter.",
			},
		}
	}
}

func validateOptionalText(field, raw string, maxLen int) (*string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > maxLen {
		return nil, &ValidationError{
			Details: map[string]string{
				field: "Text exceeds maximum allowed length.",
			},
		}
	}
	return &trimmed, nil
}

func normalizePagination(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultListLimit
	} else if limit > maxListLimit {
		limit = maxListLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// computeCalendarEndDate adds durationMonths to startDate while clamping the day
// to the last day of the target month (e.g., Jan 31 + 1 month -> Feb 28/29).
func computeCalendarEndDate(start time.Time, durationMonths int) time.Time {
	totalMonths := int(start.Month()) - 1 + durationMonths
	year := start.Year() + totalMonths/12
	month := time.Month(totalMonths%12 + 1)

	lastDayOfTargetMonth := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	day := start.Day()
	if day > lastDayOfTargetMonth {
		day = lastDayOfTargetMonth
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
