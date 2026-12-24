package bookings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	fbauth "firebase.google.com/go/v4/auth"
	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/modules/notifications"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const testFirebaseProjectID = "kostly-test-project"

type mockFirebaseClient struct {
	tokens map[string]*fbauth.Token
}

func (m *mockFirebaseClient) VerifyIDToken(_ context.Context, idToken string) (*fbauth.Token, error) {
	if tok, ok := m.tokens[idToken]; ok {
		return tok, nil
	}
	return nil, errors.New("invalid firebase token")
}

func (m *mockFirebaseClient) VerifyIDTokenAndCheckRevoked(ctx context.Context, idToken string) (*fbauth.Token, error) {
	return m.VerifyIDToken(ctx, idToken)
}

type mockProfileRepo struct {
	profiles map[string]*middleware.Profile
}

func (m *mockProfileRepo) GetProfileByFirebaseUID(_ context.Context, firebaseUID string) (*middleware.Profile, error) {
	p, ok := m.profiles[firebaseUID]
	if !ok {
		return nil, middleware.ErrProfileNotFound
	}
	return p, nil
}

type mockStorageClient struct{}

func (m *mockStorageClient) UploadObject(_ context.Context, _, _, _ string, _ []byte) error {
	return nil
}

func (m *mockStorageClient) DeleteObject(_ context.Context, _, _ string) error {
	return nil
}

func (m *mockStorageClient) CreateSignedURL(_ context.Context, bucket, objectPath string, expiresIn time.Duration) (string, error) {
	return "https://example.supabase.co/storage/v1/object/sign/" + bucket + "/" + objectPath + "?token=" + expiresIn.String(), nil
}

type mockRoomInfo struct {
	ID             uuid.UUID
	PropertyID     uuid.UUID
	OwnerID        uuid.UUID
	PropertyName   string
	PropertyCity   string
	PropertyProv   string
	CoverPath      *string
	RoomName       string
	MonthlyPrice   int64
	RoomStatus     string
	PropertyStatus string
}

type mockBookingsRepo struct {
	mu            sync.Mutex
	rooms         map[uuid.UUID]mockRoomInfo
	tenants       map[uuid.UUID]string
	bookings      []BookingRecord
	notifications []notifications.InsertParams
	failNotif     bool
}

func datesOverlap(aStart, aEnd, bStart, bEnd time.Time) bool {
	return aStart.Before(bEnd) && bStart.Before(aEnd)
}

func (m *mockBookingsRepo) CreateBooking(_ context.Context, params CreateBookingParams) (*BookingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rm, ok := m.rooms[params.RoomID]
	if !ok {
		return nil, ErrRoomNotFound
	}
	if rm.PropertyStatus != "PUBLISHED" || rm.RoomStatus != "ACTIVE" {
		return nil, ErrRoomNotBookable
	}

	for _, b := range m.bookings {
		if b.RoomID == params.RoomID && b.Status == StatusApproved && datesOverlap(b.StartDate, b.EndDate, params.StartDate, params.EndDate) {
			return nil, ErrBookingOverlap
		}
		if b.TenantID == params.TenantID && b.RoomID == params.RoomID &&
			(b.Status == StatusPending || b.Status == StatusApproved) &&
			datesOverlap(b.StartDate, b.EndDate, params.StartDate, params.EndDate) {
			return nil, ErrDuplicateActiveBooking
		}
	}

	now := time.Now().UTC()
	rec := BookingRecord{
		ID:                   uuid.New(),
		TenantID:             params.TenantID,
		TenantName:           m.tenants[params.TenantID],
		PropertyID:           rm.PropertyID,
		PropertyOwnerID:      rm.OwnerID,
		PropertyName:         rm.PropertyName,
		PropertyCity:         rm.PropertyCity,
		PropertyProvince:     rm.PropertyProv,
		PropertyCoverPath:    rm.CoverPath,
		RoomID:               rm.ID,
		RoomName:             rm.RoomName,
		StartDate:            params.StartDate,
		EndDate:              params.EndDate,
		DurationMonths:       params.DurationMonths,
		MonthlyPriceSnapshot: rm.MonthlyPrice,
		TotalPrice:           rm.MonthlyPrice * int64(params.DurationMonths),
		Status:               StatusPending,
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	if m.failNotif {
		return nil, errors.New("simulated notification insert failure")
	}
	m.notifications = append(m.notifications, notifications.InsertParams{
		UserID: rm.OwnerID,
		Type:   notifications.TypeBookingCreated,
		Title:  "Pengajuan Sewa Baru",
		Body:   "Ada pengajuan sewa baru untuk kamar " + rm.RoomName + " di " + rm.PropertyName + ".",
		Data: map[string]any{
			"booking_id":  rec.ID.String(),
			"property_id": rm.PropertyID.String(),
			"room_id":     rm.ID.String(),
			"status":      StatusPending,
		},
	})
	m.bookings = append([]BookingRecord{rec}, m.bookings...)
	cp := rec
	return &cp, nil
}

func (m *mockBookingsRepo) ListTenantBookings(_ context.Context, tenantID uuid.UUID, params ListBookingsParams) (*ListBookingsResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	matched := make([]BookingRecord, 0)
	for _, b := range m.bookings {
		if b.TenantID == tenantID && (params.Status == "" || b.Status == params.Status) {
			matched = append(matched, b)
		}
	}
	return paginateMockBookings(matched, params), nil
}

func (m *mockBookingsRepo) ListOwnerBookings(_ context.Context, ownerID uuid.UUID, params ListBookingsParams) (*ListBookingsResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	matched := make([]BookingRecord, 0)
	for _, b := range m.bookings {
		if b.PropertyOwnerID == ownerID && (params.Status == "" || b.Status == params.Status) {
			matched = append(matched, b)
		}
	}
	return paginateMockBookings(matched, params), nil
}

func (m *mockBookingsRepo) ApproveOwnerBooking(_ context.Context, bookingID, ownerID uuid.UUID, decisionNote *string) (*BookingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	idx := -1
	for i := range m.bookings {
		if m.bookings[i].ID == bookingID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil, ErrBookingNotFound
	}
	target := &m.bookings[idx]
	if target.PropertyOwnerID != ownerID {
		return nil, ErrBookingForbidden
	}
	if target.Status != StatusPending {
		return nil, ErrInvalidStatusTransition
	}
	for i, b := range m.bookings {
		if i != idx && b.RoomID == target.RoomID && b.Status == StatusApproved && datesOverlap(b.StartDate, b.EndDate, target.StartDate, target.EndDate) {
			return nil, ErrBookingOverlap
		}
	}

	if m.failNotif {
		return nil, errors.New("simulated notification insert failure")
	}
	now := time.Now().UTC()
	target.Status = StatusApproved
	target.DecisionNote = decisionNote
	target.DecidedAt = &now
	target.UpdatedAt = now
	m.notifications = append(m.notifications, notifications.InsertParams{
		UserID: target.TenantID,
		Type:   notifications.TypeBookingApproved,
		Title:  "Pengajuan Sewa Disetujui",
		Body:   "Pengajuan sewa Anda untuk kamar " + target.RoomName + " di " + target.PropertyName + " telah disetujui.",
		Data: map[string]any{
			"booking_id":  target.ID.String(),
			"property_id": target.PropertyID.String(),
			"room_id":     target.RoomID.String(),
			"status":      StatusApproved,
		},
	})
	cp := *target
	return &cp, nil
}

func (m *mockBookingsRepo) RejectOwnerBooking(_ context.Context, bookingID, ownerID uuid.UUID, decisionNote *string) (*BookingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	idx := -1
	for i := range m.bookings {
		if m.bookings[i].ID == bookingID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil, ErrBookingNotFound
	}
	target := &m.bookings[idx]
	if target.PropertyOwnerID != ownerID {
		return nil, ErrBookingForbidden
	}
	if target.Status != StatusPending {
		return nil, ErrInvalidStatusTransition
	}

	if m.failNotif {
		return nil, errors.New("simulated notification insert failure")
	}
	now := time.Now().UTC()
	target.Status = StatusRejected
	target.DecisionNote = decisionNote
	target.DecidedAt = &now
	target.UpdatedAt = now
	m.notifications = append(m.notifications, notifications.InsertParams{
		UserID: target.TenantID,
		Type:   notifications.TypeBookingRejected,
		Title:  "Pengajuan Sewa Ditolak",
		Body:   "Pengajuan sewa Anda untuk kamar " + target.RoomName + " di " + target.PropertyName + " ditolak oleh pemilik.",
		Data: map[string]any{
			"booking_id":  target.ID.String(),
			"property_id": target.PropertyID.String(),
			"room_id":     target.RoomID.String(),
			"status":      StatusRejected,
		},
	})
	cp := *target
	return &cp, nil
}

func (m *mockBookingsRepo) CancelTenantBooking(_ context.Context, bookingID, tenantID uuid.UUID, reason *string) (*BookingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	idx := -1
	for i := range m.bookings {
		if m.bookings[i].ID == bookingID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil, ErrBookingNotFound
	}
	target := &m.bookings[idx]
	if target.TenantID != tenantID {
		return nil, ErrBookingForbidden
	}
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	isBeforeStart := target.StartDate.After(today)
	if target.Status != StatusPending && !(target.Status == StatusApproved && isBeforeStart) {
		return nil, ErrInvalidStatusTransition
	}

	if m.failNotif {
		return nil, errors.New("simulated notification insert failure")
	}
	target.Status = StatusCancelled
	target.CancelledBy = &tenantID
	target.CancellationReason = reason
	target.CancelledAt = &now
	target.UpdatedAt = now
	m.notifications = append(m.notifications, notifications.InsertParams{
		UserID: target.PropertyOwnerID,
		Type:   notifications.TypeBookingCancelled,
		Title:  "Pengajuan Sewa Dibatalkan",
		Body:   "Penyewa membatalkan pengajuan sewa untuk kamar " + target.RoomName + " di " + target.PropertyName + ".",
		Data: map[string]any{
			"booking_id":  target.ID.String(),
			"property_id": target.PropertyID.String(),
			"room_id":     target.RoomID.String(),
			"status":      StatusCancelled,
		},
	})
	cp := *target
	return &cp, nil
}

func paginateMockBookings(matched []BookingRecord, params ListBookingsParams) *ListBookingsResult {
	total := len(matched)
	start := params.Offset
	if start > total {
		start = total
	}
	end := start + params.Limit
	if end > total {
		end = total
	}
	return &ListBookingsResult{
		Items: matched[start:end],
		Total: total,
	}
}

type bookingTestEnv struct {
	router     *gin.Engine
	repo       *mockBookingsRepo
	owner1ID   uuid.UUID
	owner2ID   uuid.UUID
	tenant1ID  uuid.UUID
	tenant2ID  uuid.UUID
	room1ID    uuid.UUID
	room2ID    uuid.UUID
	inactiveID uuid.UUID
}

func setupBookingTestEnv() *bookingTestEnv {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	owner1ID := uuid.New()
	owner2ID := uuid.New()
	tenant1ID := uuid.New()
	tenant2ID := uuid.New()
	room1ID := uuid.New()
	room2ID := uuid.New()
	inactiveID := uuid.New()

	fbClient := &mockFirebaseClient{
		tokens: map[string]*fbauth.Token{
			"owner1-token":  {UID: "fb-o1", Audience: testFirebaseProjectID, Issuer: "https://securetoken.google.com/" + testFirebaseProjectID, Claims: map[string]any{"email_verified": true}},
			"owner2-token":  {UID: "fb-o2", Audience: testFirebaseProjectID, Issuer: "https://securetoken.google.com/" + testFirebaseProjectID, Claims: map[string]any{"email_verified": true}},
			"tenant1-token": {UID: "fb-t1", Audience: testFirebaseProjectID, Issuer: "https://securetoken.google.com/" + testFirebaseProjectID, Claims: map[string]any{"email_verified": true}},
			"tenant2-token": {UID: "fb-t2", Audience: testFirebaseProjectID, Issuer: "https://securetoken.google.com/" + testFirebaseProjectID, Claims: map[string]any{"email_verified": true}},
		},
	}

	mwRepo := &mockProfileRepo{
		profiles: map[string]*middleware.Profile{
			"fb-o1": {ID: owner1ID, Role: middleware.RoleOwner, IsActive: true},
			"fb-o2": {ID: owner2ID, Role: middleware.RoleOwner, IsActive: true},
			"fb-t1": {ID: tenant1ID, Role: middleware.RoleTenant, IsActive: true},
			"fb-t2": {ID: tenant2ID, Role: middleware.RoleTenant, IsActive: true},
		},
	}

	cover := "properties/prop-1/cover.jpg"
	repo := &mockBookingsRepo{
		tenants: map[uuid.UUID]string{
			tenant1ID: "Dimas Tenant",
			tenant2ID: "Raka Tenant",
		},
		rooms: map[uuid.UUID]mockRoomInfo{
			room1ID: {
				ID: room1ID, PropertyID: uuid.New(), OwnerID: owner1ID,
				PropertyName: "Kost Melati", PropertyCity: "Jakarta Selatan", PropertyProv: "DKI Jakarta",
				CoverPath: &cover, RoomName: "Deluxe", MonthlyPrice: 2000000, RoomStatus: "ACTIVE", PropertyStatus: "PUBLISHED",
			},
			room2ID: {
				ID: room2ID, PropertyID: uuid.New(), OwnerID: owner2ID,
				PropertyName: "Kost Mawar", PropertyCity: "Bandung", PropertyProv: "Jawa Barat",
				RoomName: "Standard", MonthlyPrice: 1500000, RoomStatus: "ACTIVE", PropertyStatus: "PUBLISHED",
			},
			inactiveID: {
				ID: inactiveID, PropertyID: uuid.New(), OwnerID: owner1ID,
				PropertyName: "Kost Melati", PropertyCity: "Jakarta Selatan", PropertyProv: "DKI Jakarta",
				RoomName: "Maintenance", MonthlyPrice: 1800000, RoomStatus: "MAINTENANCE", PropertyStatus: "PUBLISHED",
			},
		},
	}

	svc := NewService(repo, &mockStorageClient{}, "kost-photos", 15*time.Minute).(*service)
	svc.nowFn = func() time.Time { return time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) }
	h := NewHandler(svc)

	verifier := middleware.NewFirebaseTokenVerifier(fbClient, testFirebaseProjectID, false)
	protected := r.Group("/api/v1")
	protected.Use(middleware.RequireVerifiedUser(verifier, mwRepo))

	tenantRoutes := protected.Group("")
	tenantRoutes.Use(middleware.RequireRole(middleware.RoleTenant))
	tenantRoutes.POST("/bookings", h.Create)
	tenantRoutes.GET("/bookings", h.ListTenant)
	tenantRoutes.PATCH("/bookings/:id/cancel", h.Cancel)

	ownerRoutes := protected.Group("/owner")
	ownerRoutes.Use(middleware.RequireRole(middleware.RoleOwner))
	ownerRoutes.GET("/bookings", h.ListOwner)
	ownerRoutes.PATCH("/bookings/:id/approve", h.Approve)
	ownerRoutes.PATCH("/bookings/:id/reject", h.Reject)

	return &bookingTestEnv{
		router: r, repo: repo,
		owner1ID: owner1ID, owner2ID: owner2ID,
		tenant1ID: tenant1ID, tenant2ID: tenant2ID,
		room1ID: room1ID, room2ID: room2ID, inactiveID: inactiveID,
	}
}

func doBookingReq(r *gin.Engine, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestBookingsModuleEndToEnd(t *testing.T) {
	t.Run("successful booking creation computes snapshot price and calendar end_date", func(t *testing.T) {
		env := setupBookingTestEnv()
		rec := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-01-31","duration_months":1}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		var out struct {
			Data BookingResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if out.Data.Status != StatusPending || out.Data.EndDate != "2027-02-28" || out.Data.TotalPrice != 2000000 {
			t.Fatalf("unexpected booking response: %+v", out.Data)
		}
		if out.Data.PropertyImage == nil || *out.Data.PropertyImage == "" {
			t.Fatalf("expected signed property_image URL")
		}
	})

	t.Run("rejects invalid dates, past dates, inactive rooms, and wrong roles", func(t *testing.T) {
		env := setupBookingTestEnv()
		// OWNER cannot create booking
		if rec := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "owner1-token", `{"room_id":"`+env.room1ID.String()+`","start_date":"2027-01-01","duration_months":1}`); rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for OWNER creating booking, got %d", rec.Code)
		}
		// Past date rejected
		if rec := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token", `{"room_id":"`+env.room1ID.String()+`","start_date":"2026-12-01","duration_months":1}`); rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for past start_date, got %d", rec.Code)
		}
		// Maintenance room rejected
		if rec := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token", `{"room_id":"`+env.inactiveID.String()+`","start_date":"2027-01-01","duration_months":1}`); rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for maintenance room, got %d", rec.Code)
		}
	})

	t.Run("tenant isolation and owner authorization", func(t *testing.T) {
		env := setupBookingTestEnv()
		recCreate := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-03-01","duration_months":2}`)
		var created struct {
			Data BookingResponse `json:"data"`
		}
		_ = json.Unmarshal(recCreate.Body.Bytes(), &created)

		// Tenant 2 does not see Tenant 1's booking
		recList2 := doBookingReq(env.router, http.MethodGet, "/api/v1/bookings", "tenant2-token", "")
		var list2 struct {
			Data BookingListResponse `json:"data"`
		}
		_ = json.Unmarshal(recList2.Body.Bytes(), &list2)
		if list2.Data.Total != 0 {
			t.Fatalf("expected tenant2 total=0, got %d", list2.Data.Total)
		}

		// Tenant 2 cannot cancel Tenant 1's booking
		if rec := doBookingReq(env.router, http.MethodPatch, "/api/v1/bookings/"+created.Data.ID.String()+"/cancel", "tenant2-token", `{}`); rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 when tenant2 cancels tenant1 booking, got %d", rec.Code)
		}

		// Owner 2 does not see Owner 1's bookings and cannot approve them
		recOwner2List := doBookingReq(env.router, http.MethodGet, "/api/v1/owner/bookings", "owner2-token", "")
		var owner2List struct {
			Data BookingListResponse `json:"data"`
		}
		_ = json.Unmarshal(recOwner2List.Body.Bytes(), &owner2List)
		if owner2List.Data.Total != 0 {
			t.Fatalf("expected owner2 total=0, got %d", owner2List.Data.Total)
		}
		if rec := doBookingReq(env.router, http.MethodPatch, "/api/v1/owner/bookings/"+created.Data.ID.String()+"/approve", "owner2-token", `{}`); rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 when owner2 approves owner1 booking, got %d", rec.Code)
		}
		// Tenant cannot access owner bookings
		if rec := doBookingReq(env.router, http.MethodGet, "/api/v1/owner/bookings", "tenant1-token", ""); rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for tenant accessing owner bookings, got %d", rec.Code)
		}
	})

	t.Run("duplicate active booking and overlapping approved booking prevention", func(t *testing.T) {
		env := setupBookingTestEnv()
		rec1 := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-04-01","duration_months":2}`)
		if rec1.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d", rec1.Code)
		}
		var b1 struct {
			Data BookingResponse `json:"data"`
		}
		_ = json.Unmarshal(rec1.Body.Bytes(), &b1)

		// Duplicate active booking by same tenant on overlapping dates -> 409
		if recDup := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-05-01","duration_months":1}`); recDup.Code != http.StatusConflict {
			t.Fatalf("expected 409 DUPLICATE_BOOKING, got %d (body=%s)", recDup.Code, recDup.Body.String())
		}

		// Owner approves tenant1's booking
		if recApp := doBookingReq(env.router, http.MethodPatch, "/api/v1/owner/bookings/"+b1.Data.ID.String()+"/approve", "owner1-token", `{"decision_note":"OK"}`); recApp.Code != http.StatusOK {
			t.Fatalf("expected 200 approve, got %d", recApp.Code)
		}

		// Tenant2 attempts to book overlapping dates on approved room -> 409
		if recOv := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant2-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-05-01","duration_months":1}`); recOv.Code != http.StatusConflict {
			t.Fatalf("expected 409 BOOKING_OVERLAP, got %d (body=%s)", recOv.Code, recOv.Body.String())
		}
	})

	t.Run("concurrent approval conflict allows only one approval", func(t *testing.T) {
		env := setupBookingTestEnv()
		rec1 := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-06-01","duration_months":2}`)
		rec2 := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant2-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-06-15","duration_months":1}`)

		var b1, b2 struct {
			Data BookingResponse `json:"data"`
		}
		_ = json.Unmarshal(rec1.Body.Bytes(), &b1)
		_ = json.Unmarshal(rec2.Body.Bytes(), &b2)

		var wg sync.WaitGroup
		codes := make([]int, 2)
		ids := []string{b1.Data.ID.String(), b2.Data.ID.String()}
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				rec := doBookingReq(env.router, http.MethodPatch, "/api/v1/owner/bookings/"+ids[idx]+"/approve", "owner1-token", `{}`)
				codes[idx] = rec.Code
			}(i)
		}
		wg.Wait()

		okCount, conflictCount := 0, 0
		for _, c := range codes {
			if c == http.StatusOK {
				okCount++
			} else if c == http.StatusConflict {
				conflictCount++
			}
		}
		if okCount != 1 || conflictCount != 1 {
			t.Fatalf("expected 1 OK and 1 Conflict on concurrent approval, got %v", codes)
		}
	})

	t.Run("rejection, cancellation, and invalid status transitions", func(t *testing.T) {
		env := setupBookingTestEnv()
		rec := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-07-01","duration_months":1}`)
		var b struct {
			Data BookingResponse `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &b)

		// Reject PENDING -> REJECTED
		if rRej := doBookingReq(env.router, http.MethodPatch, "/api/v1/owner/bookings/"+b.Data.ID.String()+"/reject", "owner1-token", `{"decision_note":"Penuh"}`); rRej.Code != http.StatusOK {
			t.Fatalf("expected 200 reject, got %d", rRej.Code)
		}
		// Approving a REJECTED booking -> 409
		if rApp := doBookingReq(env.router, http.MethodPatch, "/api/v1/owner/bookings/"+b.Data.ID.String()+"/approve", "owner1-token", `{}`); rApp.Code != http.StatusConflict {
			t.Fatalf("expected 409 approving rejected booking, got %d", rApp.Code)
		}
		// Cancelling a REJECTED booking -> 409
		if rCan := doBookingReq(env.router, http.MethodPatch, "/api/v1/bookings/"+b.Data.ID.String()+"/cancel", "tenant1-token", `{}`); rCan.Code != http.StatusConflict {
			t.Fatalf("expected 409 cancelling rejected booking, got %d", rCan.Code)
		}

		// Create & cancel PENDING booking
		rec2 := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-08-01","duration_months":1}`)
		var b2 struct {
			Data BookingResponse `json:"data"`
		}
		_ = json.Unmarshal(rec2.Body.Bytes(), &b2)
		if rCan2 := doBookingReq(env.router, http.MethodPatch, "/api/v1/bookings/"+b2.Data.ID.String()+"/cancel", "tenant1-token", `{"cancellation_reason":"Pindah rencana"}`); rCan2.Code != http.StatusOK {
			t.Fatalf("expected 200 cancel pending, got %d (body=%s)", rCan2.Code, rCan2.Body.String())
		}
	})
}

func TestBookingEventsCreateNotificationsAndRollback(t *testing.T) {
	env := setupBookingTestEnv()

	t.Run("all four booking events create expected notifications and failed mutations create none", func(t *testing.T) {
		// 1. Create booking -> notifies OWNER
		r1 := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-09-01","duration_months":1}`)
		if r1.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d", r1.Code)
		}
		var b1 struct {
			Data BookingResponse `json:"data"`
		}
		_ = json.Unmarshal(r1.Body.Bytes(), &b1)

		// Failed mutation (unauthorized tenant approve) -> no extra notification
		rFail := doBookingReq(env.router, http.MethodPatch, "/api/v1/owner/bookings/"+b1.Data.ID.String()+"/approve", "tenant1-token", `{}`)
		if rFail.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", rFail.Code)
		}

		// 2. Approve booking -> notifies TENANT
		rApp := doBookingReq(env.router, http.MethodPatch, "/api/v1/owner/bookings/"+b1.Data.ID.String()+"/approve", "owner1-token", `{}`)
		if rApp.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rApp.Code)
		}

		// 3. Cancel approved booking -> notifies OWNER
		rCan := doBookingReq(env.router, http.MethodPatch, "/api/v1/bookings/"+b1.Data.ID.String()+"/cancel", "tenant1-token", `{}`)
		if rCan.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rCan.Code)
		}

		// 4. Create second booking and Reject -> notifies OWNER then TENANT
		r2 := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-10-01","duration_months":1}`)
		if r2.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d", r2.Code)
		}
		var b2 struct {
			Data BookingResponse `json:"data"`
		}
		_ = json.Unmarshal(r2.Body.Bytes(), &b2)

		rRej := doBookingReq(env.router, http.MethodPatch, "/api/v1/owner/bookings/"+b2.Data.ID.String()+"/reject", "owner1-token", `{}`)
		if rRej.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rRej.Code)
		}

		if len(env.repo.notifications) != 5 {
			t.Fatalf("expected 5 notifications total, got %d", len(env.repo.notifications))
		}
		expected := []struct {
			typ    string
			userID uuid.UUID
		}{
			{notifications.TypeBookingCreated, env.owner1ID},
			{notifications.TypeBookingApproved, env.tenant1ID},
			{notifications.TypeBookingCancelled, env.owner1ID},
			{notifications.TypeBookingCreated, env.owner1ID},
			{notifications.TypeBookingRejected, env.tenant1ID},
		}
		for i, exp := range expected {
			got := env.repo.notifications[i]
			if got.Type != exp.typ || got.UserID != exp.userID {
				t.Fatalf("notif[%d]: expected (%s, %s), got (%s, %s)", i, exp.typ, exp.userID, got.Type, got.UserID)
			}
		}
	})

	t.Run("notification insertion failure rolls back booking mutation", func(t *testing.T) {
		beforeBookings := len(env.repo.bookings)
		beforeNotifs := len(env.repo.notifications)
		env.repo.failNotif = true
		defer func() { env.repo.failNotif = false }()

		rFail := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-11-01","duration_months":1}`)
		if rFail.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 when notification insert fails, got %d", rFail.Code)
		}
		if len(env.repo.bookings) != beforeBookings || len(env.repo.notifications) != beforeNotifs {
			t.Fatalf("expected rollback with no persisted booking or notification")
		}
	})

	t.Run("concurrent approvals do not create duplicate notifications", func(t *testing.T) {
		rCreate := doBookingReq(env.router, http.MethodPost, "/api/v1/bookings", "tenant1-token",
			`{"room_id":"`+env.room1ID.String()+`","start_date":"2027-12-01","duration_months":1}`)
		if rCreate.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d", rCreate.Code)
		}
		var created struct {
			Data BookingResponse `json:"data"`
		}
		_ = json.Unmarshal(rCreate.Body.Bytes(), &created)

		beforeNotifs := len(env.repo.notifications)
		var wg sync.WaitGroup
		codes := make(chan int, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rec := doBookingReq(env.router, http.MethodPatch, "/api/v1/owner/bookings/"+created.Data.ID.String()+"/approve", "owner1-token", `{}`)
				codes <- rec.Code
			}()
		}
		wg.Wait()
		close(codes)

		okCount := 0
		conflictCount := 0
		for c := range codes {
			if c == http.StatusOK {
				okCount++
			} else if c == http.StatusConflict {
				conflictCount++
			}
		}
		if okCount != 1 || conflictCount != 1 {
			t.Fatalf("expected 1 OK and 1 Conflict, got ok=%d conflict=%d", okCount, conflictCount)
		}
		if len(env.repo.notifications)-beforeNotifs != 1 {
			t.Fatalf("expected exactly 1 approval notification, got %d", len(env.repo.notifications)-beforeNotifs)
		}
	})
}
