package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	fbauth "firebase.google.com/go/v4/auth"
	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

type mockNotificationsRepo struct {
	records []NotificationRecord
}

func (m *mockNotificationsRepo) ListByUser(_ context.Context, userID uuid.UUID, limit, offset int) (*ListNotificationsResult, error) {
	filtered := make([]NotificationRecord, 0)
	unread := 0
	for _, r := range m.records {
		if r.UserID == userID {
			filtered = append(filtered, r)
			if r.ReadAt == nil {
				unread++
			}
		}
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].CreatedAt.Equal(filtered[j].CreatedAt) {
			return filtered[i].ID.String() > filtered[j].ID.String()
		}
		return filtered[i].CreatedAt.After(filtered[j].CreatedAt)
	})
	total := len(filtered)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return &ListNotificationsResult{
		Items:       filtered[offset:end],
		Total:       total,
		UnreadCount: unread,
	}, nil
}

func (m *mockNotificationsRepo) MarkAsRead(_ context.Context, notificationID, userID uuid.UUID) (*NotificationRecord, error) {
	for i := range m.records {
		if m.records[i].ID == notificationID && m.records[i].UserID == userID {
			if m.records[i].ReadAt == nil {
				now := time.Now().UTC()
				m.records[i].ReadAt = &now
			}
			cp := m.records[i]
			return &cp, nil
		}
	}
	return nil, ErrNotificationNotFound
}

func (m *mockNotificationsRepo) MarkAllAsRead(_ context.Context, userID uuid.UUID) (int64, error) {
	var count int64
	now := time.Now().UTC()
	for i := range m.records {
		if m.records[i].UserID == userID && m.records[i].ReadAt == nil {
			m.records[i].ReadAt = &now
			count++
		}
	}
	return count, nil
}

func setupNotificationsRouter(repo Repository) (*gin.Engine, uuid.UUID, uuid.UUID) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	userAID := uuid.New()
	userBID := uuid.New()

	fbClient := &mockFirebaseClient{
		tokens: map[string]*fbauth.Token{
			"user-a-token": {
				UID:      "uid-a",
				Audience: testFirebaseProjectID,
				Issuer:   "https://securetoken.google.com/" + testFirebaseProjectID,
				Claims:   map[string]any{"email_verified": true},
			},
			"user-b-token": {
				UID:      "uid-b",
				Audience: testFirebaseProjectID,
				Issuer:   "https://securetoken.google.com/" + testFirebaseProjectID,
				Claims:   map[string]any{"email_verified": true},
			},
		},
	}

	mwRepo := &mockProfileRepo{
		profiles: map[string]*middleware.Profile{
			"uid-a": {ID: userAID, Role: middleware.RoleOwner, IsActive: true},
			"uid-b": {ID: userBID, Role: middleware.RoleTenant, IsActive: true},
		},
	}

	verifier := middleware.NewFirebaseTokenVerifier(fbClient, testFirebaseProjectID, false)
	protected := r.Group("/api/v1")
	protected.Use(middleware.RequireVerifiedUser(verifier, mwRepo))

	h := NewHandler(NewService(repo))
	protected.GET("/notifications", h.List)
	protected.PATCH("/notifications/read-all", h.MarkAllAsRead)
	protected.PATCH("/notifications/:id/read", h.MarkAsRead)

	return r, userAID, userBID
}

func TestNotificationsEndpoints(t *testing.T) {
	repo := &mockNotificationsRepo{}
	r, userAID, userBID := setupNotificationsRouter(repo)

	now := time.Now().UTC()
	n1 := NotificationRecord{
		ID:        uuid.New(),
		UserID:    userAID,
		Type:      TypeBookingCreated,
		Title:     "Pengajuan Sewa Baru",
		Body:      "Ada pengajuan sewa baru.",
		Data:      map[string]any{"booking_id": uuid.NewString()},
		CreatedAt: now.Add(-2 * time.Minute),
	}
	n2 := NotificationRecord{
		ID:        uuid.New(),
		UserID:    userAID,
		Type:      TypeBookingCancelled,
		Title:     "Pengajuan Sewa Dibatalkan",
		Body:      "Penyewa membatalkan pengajuan sewa.",
		CreatedAt: now.Add(-1 * time.Minute),
	}
	nOther := NotificationRecord{
		ID:        uuid.New(),
		UserID:    userBID,
		Type:      TypeBookingApproved,
		Title:     "Pengajuan Sewa Disetujui",
		Body:      "Pengajuan Anda disetujui.",
		CreatedAt: now,
	}

	t.Run("empty notification list returns empty array and zero unread", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications", nil)
		req.Header.Set("Authorization", "Bearer user-a-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		var env struct {
			Data NotificationListResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if env.Data.Items == nil || len(env.Data.Items) != 0 || env.Data.UnreadCount != 0 || env.Data.Total != 0 {
			t.Fatalf("unexpected empty response: %+v", env.Data)
		}
	})

	repo.records = []NotificationRecord{n1, n2, nOther}

	t.Run("list returns only user A records newest first with accurate unread count", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications", nil)
		req.Header.Set("Authorization", "Bearer user-a-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var env struct {
			Data NotificationListResponse `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if env.Data.Total != 2 || env.Data.UnreadCount != 2 || len(env.Data.Items) != 2 {
			t.Fatalf("expected 2 items & 2 unread, got %+v", env.Data)
		}
		if env.Data.Items[0].ID != n2.ID || env.Data.Items[1].ID != n1.ID {
			t.Fatalf("expected newest first (%s then %s), got %s then %s", n2.ID, n1.ID, env.Data.Items[0].ID, env.Data.Items[1].ID)
		}
	})

	t.Run("pagination and maximum limit enforced", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications?limit=500&offset=1", nil)
		req.Header.Set("Authorization", "Bearer user-a-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var env struct {
			Data NotificationListResponse `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if env.Data.Limit != maxListLimit || env.Data.Offset != 1 || len(env.Data.Items) != 1 || env.Data.Items[0].ID != n1.ID {
			t.Fatalf("unexpected pagination response: %+v", env.Data)
		}
	})

	t.Run("user A cannot mark user B notification as read (404)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/notifications/"+nOther.ID.String()+"/read", nil)
		req.Header.Set("Authorization", "Bearer user-a-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("mark one notification as read and verify idempotency", func(t *testing.T) {
		req1 := httptest.NewRequest(http.MethodPatch, "/api/v1/notifications/"+n1.ID.String()+"/read", nil)
		req1.Header.Set("Authorization", "Bearer user-a-token")
		rec1 := httptest.NewRecorder()
		r.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec1.Code)
		}
		var env1 struct {
			Data NotificationDTO `json:"data"`
		}
		_ = json.Unmarshal(rec1.Body.Bytes(), &env1)
		if !env1.Data.IsRead || env1.Data.ReadAt == nil {
			t.Fatalf("expected notification to be marked read, got %+v", env1.Data)
		}

		// Second call must be idempotent and preserve original ReadAt
		req2 := httptest.NewRequest(http.MethodPatch, "/api/v1/notifications/"+n1.ID.String()+"/read", nil)
		req2.Header.Set("Authorization", "Bearer user-a-token")
		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusOK {
			t.Fatalf("expected 200 on second read, got %d", rec2.Code)
		}
		var env2 struct {
			Data NotificationDTO `json:"data"`
		}
		_ = json.Unmarshal(rec2.Body.Bytes(), &env2)
		if env2.Data.ReadAt == nil || !env2.Data.ReadAt.Equal(*env1.Data.ReadAt) {
			t.Fatalf("expected idempotent ReadAt %v, got %v", env1.Data.ReadAt, env2.Data.ReadAt)
		}
	})

	t.Run("mark all as read updates only user A unread notifications", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/notifications/read-all", nil)
		req.Header.Set("Authorization", "Bearer user-a-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var env struct {
			Data MarkAllReadResponse `json:"data"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
		if env.Data.UpdatedCount != 1 {
			t.Fatalf("expected 1 updated notification (n2), got %d", env.Data.UpdatedCount)
		}

		// User B's notification must remain unread
		reqB := httptest.NewRequest(http.MethodGet, "/api/v1/notifications", nil)
		reqB.Header.Set("Authorization", "Bearer user-b-token")
		recB := httptest.NewRecorder()
		r.ServeHTTP(recB, reqB)
		var envB struct {
			Data NotificationListResponse `json:"data"`
		}
		_ = json.Unmarshal(recB.Body.Bytes(), &envB)
		if envB.Data.UnreadCount != 1 {
			t.Fatalf("expected user B unread_count=1, got %d", envB.Data.UnreadCount)
		}
	})
}

type stubTx struct {
	pgx.Tx
	execArgs []any
	execErr  error
}

func (s *stubTx) Exec(_ context.Context, _ string, arguments ...any) (pgconn.CommandTag, error) {
	s.execArgs = arguments
	return pgconn.CommandTag{}, s.execErr
}

func TestInsertTxValidationAndSerialization(t *testing.T) {
	if err := InsertTx(context.Background(), nil, InsertParams{}); err == nil {
		t.Fatalf("expected error for nil tx")
	}

	tx := &stubTx{}
	uid := uuid.New()
	err := InsertTx(context.Background(), tx, InsertParams{
		UserID: uid,
		Type:   TypeBookingCreated,
		Title:  "Judul",
		Body:   "Isi",
		Data:   map[string]any{"booking_id": "b-1", "status": "PENDING"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tx.execArgs) != 5 {
		t.Fatalf("expected 5 SQL args, got %d", len(tx.execArgs))
	}
	dataPtr, ok := tx.execArgs[4].(*string)
	if !ok || dataPtr == nil {
		t.Fatalf("expected serialized JSON string pointer, got %T", tx.execArgs[4])
	}
}
