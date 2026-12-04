package properties

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fbauth "firebase.google.com/go/v4/auth"
	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/storage"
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

type mockStorageClient struct {
	objects         map[string]string
	failUploadAtIdx int // 1-based call index to fail on, 0 = never
	uploadCount     int
}

func (m *mockStorageClient) UploadObject(_ context.Context, bucket, objectPath, contentType string, _ []byte) error {
	m.uploadCount++
	if m.failUploadAtIdx > 0 && m.uploadCount == m.failUploadAtIdx {
		return errors.New("storage upload error")
	}
	if m.objects == nil {
		m.objects = make(map[string]string)
	}
	m.objects[bucket+"/"+objectPath] = contentType
	return nil
}

func (m *mockStorageClient) DeleteObject(_ context.Context, bucket, objectPath string) error {
	key := bucket + "/" + objectPath
	if m.objects == nil {
		return storage.ErrObjectNotFound
	}
	if _, ok := m.objects[key]; !ok {
		return storage.ErrObjectNotFound
	}
	delete(m.objects, key)
	return nil
}

func (m *mockStorageClient) CreateSignedURL(_ context.Context, bucket, objectPath string, expiresIn time.Duration) (string, error) {
	return "https://example.supabase.co/storage/v1/object/sign/" + bucket + "/" + objectPath + "?token=" + expiresIn.String(), nil
}

type mockPropertiesRepo struct {
	validFacilities map[uuid.UUID]string
	failTx          bool
	calls           int
	lastParams      *NewPropertyParams
	stored          []CreatedProperty
	lastOwnerFilter uuid.UUID
}

func (m *mockPropertiesRepo) CreatePropertyWithRooms(_ context.Context, params NewPropertyParams) (*CreatedProperty, error) {
	m.calls++
	m.lastParams = &params

	facilityNames := make([]string, 0, len(params.FacilityIDs))
	for _, fid := range params.FacilityIDs {
		name, ok := m.validFacilities[fid]
		if !ok {
			return nil, ErrInvalidFacilityIDs
		}
		facilityNames = append(facilityNames, name)
	}

	if m.failTx {
		return nil, errors.New("tx failed: room insert constraint violation")
	}

	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	rooms := make([]CreatedRoom, 0, len(params.Rooms))
	for _, rm := range params.Rooms {
		imgs := make([]CreatedImage, 0, len(rm.Images))
		for _, img := range rm.Images {
			imgs = append(imgs, CreatedImage(img))
		}
		rooms = append(rooms, CreatedRoom{
			ID:           rm.ID,
			PropertyID:   params.ID,
			Name:         rm.Name,
			Description:  rm.Description,
			MonthlyPrice: rm.MonthlyPrice,
			Capacity:     rm.Capacity,
			Status:       rm.Status,
			Images:       imgs,
			CreatedAt:    now,
			UpdatedAt:    now,
		})
	}

	propImgs := make([]CreatedImage, 0, len(params.Images))
	for _, img := range params.Images {
		propImgs = append(propImgs, CreatedImage(img))
	}

	return &CreatedProperty{
		ID:                params.ID,
		OwnerID:           params.OwnerID,
		Name:              params.Name,
		Description:       params.Description,
		Address:           params.Address,
		City:              params.City,
		Province:          params.Province,
		Status:            params.Status,
		HasBookingHistory: false,
		FacilityNames:     facilityNames,
		Images:            propImgs,
		Rooms:             rooms,
		CreatedAt:         now,
		UpdatedAt:         now,
	}, nil
}

func (m *mockPropertiesRepo) ListOwnerProperties(_ context.Context, ownerID uuid.UUID, params ListPropertiesParams) (*ListPropertiesResult, error) {
	m.lastOwnerFilter = ownerID
	matched := make([]CreatedProperty, 0)
	for _, p := range m.stored {
		if p.OwnerID == ownerID {
			matched = append(matched, p)
		}
	}
	return paginateMockProperties(matched, params), nil
}

func (m *mockPropertiesRepo) UpdateOwnerProperty(_ context.Context, params UpdatePropertyParams) (*CreatedProperty, error) {
	m.lastOwnerFilter = params.OwnerID
	facNames := make([]string, 0, len(params.FacilityIDs))
	for _, fid := range params.FacilityIDs {
		name, ok := m.validFacilities[fid]
		if !ok {
			return nil, ErrInvalidFacilityIDs
		}
		facNames = append(facNames, name)
	}
	for i := range m.stored {
		if m.stored[i].ID == params.PropertyID && m.stored[i].OwnerID == params.OwnerID {
			m.stored[i].Name = params.Name
			m.stored[i].Description = params.Description
			m.stored[i].Address = params.Address
			m.stored[i].City = params.City
			m.stored[i].Province = params.Province
			if params.Status != nil {
				m.stored[i].Status = *params.Status
			}
			m.stored[i].FacilityNames = facNames
			cp := m.stored[i]
			return &cp, nil
		}
	}
	return nil, ErrPropertyNotFound
}

func (m *mockPropertiesRepo) ListPublishedProperties(_ context.Context, params ListPropertiesParams) (*ListPropertiesResult, error) {
	matched := make([]CreatedProperty, 0)
	for _, p := range m.stored {
		if p.Status == "PUBLISHED" {
			matched = append(matched, p)
		}
	}
	return paginateMockProperties(matched, params), nil
}

func (m *mockPropertiesRepo) GetOwnerPropertyByID(_ context.Context, propertyID uuid.UUID, ownerID uuid.UUID) (*CreatedProperty, error) {
	m.lastOwnerFilter = ownerID
	for i := range m.stored {
		if m.stored[i].ID == propertyID && m.stored[i].OwnerID == ownerID {
			cp := m.stored[i]
			return &cp, nil
		}
	}
	return nil, ErrPropertyNotFound
}

func (m *mockPropertiesRepo) GetPublishedPropertyByID(_ context.Context, propertyID uuid.UUID) (*CreatedProperty, error) {
	for i := range m.stored {
		if m.stored[i].ID == propertyID && m.stored[i].Status == "PUBLISHED" {
			cp := m.stored[i]
			return &cp, nil
		}
	}
	return nil, ErrPropertyNotFound
}

func paginateMockProperties(matched []CreatedProperty, params ListPropertiesParams) *ListPropertiesResult {
	total := len(matched)
	start := params.Offset
	if start > total {
		start = total
	}
	end := start + params.Limit
	if end > total {
		end = total
	}
	return &ListPropertiesResult{
		Items: matched[start:end],
		Total: total,
	}
}

func setupPropertiesTestRouter(repo Repository, store storage.Client) (*gin.Engine, uuid.UUID) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	ownerID := uuid.New()
	tenantID := uuid.New()
	const (
		ownerUID  = "fb-prop-owner"
		tenantUID = "fb-prop-tenant"
	)

	fbClient := &mockFirebaseClient{
		tokens: map[string]*fbauth.Token{
			"owner-token": {
				UID:      ownerUID,
				Audience: testFirebaseProjectID,
				Issuer:   "https://securetoken.google.com/" + testFirebaseProjectID,
				Claims:   map[string]any{"email_verified": true},
			},
			"tenant-token": {
				UID:      tenantUID,
				Audience: testFirebaseProjectID,
				Issuer:   "https://securetoken.google.com/" + testFirebaseProjectID,
				Claims:   map[string]any{"email_verified": true},
			},
		},
	}

	mwRepo := &mockProfileRepo{
		profiles: map[string]*middleware.Profile{
			ownerUID:  {ID: ownerID, Role: middleware.RoleOwner, IsActive: true},
			tenantUID: {ID: tenantID, Role: middleware.RoleTenant, IsActive: true},
		},
	}

	verifier := middleware.NewFirebaseTokenVerifier(fbClient, testFirebaseProjectID, false)
	protected := r.Group("/api/v1")
	protected.Use(middleware.RequireVerifiedUser(verifier, mwRepo))

	h := NewHandler(NewService(repo, store, "kost-photos", 15*time.Minute))
	protected.GET("/properties", h.ListPublished)
	protected.GET("/properties/:id", h.GetByID)

	ownerRoutes := protected.Group("/owner")
	ownerRoutes.Use(middleware.RequireRole(middleware.RoleOwner))
	ownerRoutes.GET("/properties", h.ListOwner)
	ownerRoutes.GET("/properties/:id", h.GetOwner)
	ownerRoutes.POST("/properties", h.Create)
	ownerRoutes.PATCH("/properties/:id", h.UpdateOwner)

	return r, ownerID
}

func buildMultipartPropertyReq(t *testing.T, payload any, propImages [][]byte, roomImages map[int][][]byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	rawJSON, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := writer.WriteField("payload", string(rawJSON)); err != nil {
		t.Fatalf("WriteField payload: %v", err)
	}
	for i, img := range propImages {
		part, err := writer.CreateFormFile("property_images", fmt.Sprintf("prop-%d.jpg", i))
		if err != nil {
			t.Fatalf("CreateFormFile property: %v", err)
		}
		_, _ = part.Write(img)
	}
	for roomIdx, imgs := range roomImages {
		for j, img := range imgs {
			part, err := writer.CreateFormFile(fmt.Sprintf("room_images_%d", roomIdx), fmt.Sprintf("room-%d-%d.png", roomIdx, j))
			if err != nil {
				t.Fatalf("CreateFormFile room: %v", err)
			}
			_, _ = part.Write(img)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/owner/properties", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func TestCreatePropertyEndpoint(t *testing.T) {
	facWifi := uuid.New()
	facAC := uuid.New()
	jpegBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 32)...)
	pngBytes := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, make([]byte, 32)...)

	t.Run("unauthorized request returns 401", func(t *testing.T) {
		r, _ := setupPropertiesTestRouter(&mockPropertiesRepo{}, &mockStorageClient{})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/owner/properties", strings.NewReader(`{}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})

	t.Run("TENANT user is rejected with 403 FORBIDDEN", func(t *testing.T) {
		r, _ := setupPropertiesTestRouter(&mockPropertiesRepo{}, &mockStorageClient{})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/owner/properties", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer tenant-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("required field validation rejects missing name/address/rooms", func(t *testing.T) {
		r, _ := setupPropertiesTestRouter(&mockPropertiesRepo{}, &mockStorageClient{})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/owner/properties", strings.NewReader(`{"name":"","address":"ab","rooms":[]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid facility_id is rejected with 400 and cleans up no orphan objects", func(t *testing.T) {
		store := &mockStorageClient{objects: map[string]string{}}
		repo := &mockPropertiesRepo{validFacilities: map[uuid.UUID]string{facWifi: "WiFi"}}
		r, _ := setupPropertiesTestRouter(repo, store)

		payload := CreatePropertyRequest{
			Name:        "Kost Melati Indah",
			Address:     "Jl. Melati No. 10",
			City:        "Jakarta Selatan",
			Province:    "DKI Jakarta",
			Status:      "PUBLISHED",
			FacilityIDs: []string{uuid.NewString()},
			Rooms:       []CreateRoomRequest{{Name: "Standard", MonthlyPrice: 1500000, Capacity: 1, Status: "ACTIVE"}},
		}
		req := buildMultipartPropertyReq(t, payload, [][]byte{jpegBytes}, nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		if len(store.objects) != 0 {
			t.Fatalf("expected all uploaded objects to be cleaned up on invalid facility_ids, remaining=%d", len(store.objects))
		}
	})

	t.Run("DB failure rolls back and cleans up all uploaded property and room images", func(t *testing.T) {
		store := &mockStorageClient{objects: map[string]string{}}
		repo := &mockPropertiesRepo{
			validFacilities: map[uuid.UUID]string{facWifi: "WiFi"},
			failTx:          true,
		}
		r, _ := setupPropertiesTestRouter(repo, store)

		payload := CreatePropertyRequest{
			Name:        "Kost Rollback Test",
			Address:     "Jl. Kebayoran No. 5",
			City:        "Jakarta Selatan",
			Province:    "DKI Jakarta",
			Status:      "PUBLISHED",
			FacilityIDs: []string{facWifi.String()},
			Rooms:       []CreateRoomRequest{{Name: "Deluxe", MonthlyPrice: 2000000, Capacity: 1, Status: "ACTIVE"}},
		}
		req := buildMultipartPropertyReq(t, payload, [][]byte{jpegBytes}, map[int][][]byte{0: {pngBytes}})
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		if len(store.objects) != 0 {
			t.Fatalf("expected 0 orphan objects after DB rollback, got %d", len(store.objects))
		}
	})

	t.Run("partial storage upload failure cleans up earlier uploaded objects and skips DB", func(t *testing.T) {
		store := &mockStorageClient{objects: map[string]string{}, failUploadAtIdx: 2}
		repo := &mockPropertiesRepo{validFacilities: map[uuid.UUID]string{facWifi: "WiFi"}}
		r, _ := setupPropertiesTestRouter(repo, store)

		payload := CreatePropertyRequest{
			Name:        "Kost Upload Fail",
			Address:     "Jl. Kemang No. 8",
			City:        "Jakarta Selatan",
			Province:    "DKI Jakarta",
			Status:      "PUBLISHED",
			FacilityIDs: []string{facWifi.String()},
			Rooms:       []CreateRoomRequest{{Name: "Standard", MonthlyPrice: 1800000, Capacity: 1, Status: "ACTIVE"}},
		}
		req := buildMultipartPropertyReq(t, payload, [][]byte{jpegBytes, pngBytes}, nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		if repo.calls != 0 {
			t.Fatalf("expected DB repository not to be called when storage upload fails, calls=%d", repo.calls)
		}
		if len(store.objects) != 0 {
			t.Fatalf("expected 0 orphan objects after partial upload failure, got %d", len(store.objects))
		}
	})

	t.Run("OWNER creates property with multiple rooms, facilities, and photos", func(t *testing.T) {
		store := &mockStorageClient{objects: map[string]string{}}
		repo := &mockPropertiesRepo{
			validFacilities: map[uuid.UUID]string{
				facWifi: "WiFi",
				facAC:   "AC",
			},
		}
		r, ownerID := setupPropertiesTestRouter(repo, store)

		payload := CreatePropertyRequest{
			Name:        "Kost Senopati Suites",
			Description: "Kost nyaman dekat perkantoran.",
			Address:     "Jl. Senopati No. 14",
			City:        "Jakarta Selatan",
			Province:    "DKI Jakarta",
			Status:      "PUBLISHED",
			FacilityIDs: []string{facWifi.String(), facAC.String(), facWifi.String()},
			Rooms: []CreateRoomRequest{
				{Name: "Tipe Standar", MonthlyPrice: 2000000, Capacity: 1, Status: "ACTIVE"},
				{Name: "Tipe Deluxe", MonthlyPrice: 3000000, Capacity: 2, Status: "ACTIVE"},
			},
		}
		req := buildMultipartPropertyReq(t, payload, [][]byte{jpegBytes}, map[int][][]byte{0: {pngBytes}, 1: {jpegBytes}})
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201 Created, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.OwnerID != ownerID {
			t.Fatalf("expected owner_id=%s from auth context, got %s", ownerID, env.Data.OwnerID)
		}
		if len(env.Data.Facilities) != 2 || len(env.Data.Rooms) != 2 || len(env.Data.Images) != 1 {
			t.Fatalf("unexpected created property counts: facilities=%d rooms=%d images=%d", len(env.Data.Facilities), len(env.Data.Rooms), len(env.Data.Images))
		}
		if len(store.objects) != 3 {
			t.Fatalf("expected 3 uploaded objects (1 prop + 2 room), got %d", len(store.objects))
		}
	})
}

func TestPropertyVisibilityAndOwnership(t *testing.T) {
	otherOwnerID := uuid.New()
	ownDraftID := uuid.New()
	ownPublishedID := uuid.New()
	ownArchivedID := uuid.New()
	otherPublishedID := uuid.New()
	otherDraftID := uuid.New()

	repo := &mockPropertiesRepo{}
	r, ownerID := setupPropertiesTestRouter(repo, &mockStorageClient{})

	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	repo.stored = []CreatedProperty{
		{ID: ownDraftID, OwnerID: ownerID, Name: "Own Draft", Address: "Jl. A", City: "Jakarta", Province: "DKI", Status: "DRAFT", CreatedAt: now, UpdatedAt: now},
		{ID: ownPublishedID, OwnerID: ownerID, Name: "Own Published", Address: "Jl. B", City: "Jakarta", Province: "DKI", Status: "PUBLISHED", CreatedAt: now, UpdatedAt: now},
		{ID: ownArchivedID, OwnerID: ownerID, Name: "Own Archived", Address: "Jl. C", City: "Jakarta", Province: "DKI", Status: "ARCHIVED", CreatedAt: now, UpdatedAt: now},
		{ID: otherPublishedID, OwnerID: otherOwnerID, Name: "Other Published", Address: "Jl. D", City: "Bandung", Province: "Jabar", Status: "PUBLISHED", CreatedAt: now, UpdatedAt: now},
		{ID: otherDraftID, OwnerID: otherOwnerID, Name: "Other Draft", Address: "Jl. E", City: "Bandung", Province: "Jabar", Status: "DRAFT", CreatedAt: now, UpdatedAt: now},
	}

	t.Run("unauthenticated requests are rejected with 401", func(t *testing.T) {
		for _, path := range []string{
			"/api/v1/owner/properties",
			"/api/v1/owner/properties/" + ownPublishedID.String(),
			"/api/v1/properties",
			"/api/v1/properties/" + ownPublishedID.String(),
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("GET %s expected 401, got %d", path, rec.Code)
			}
		}
	})

	t.Run("TENANT cannot access OWNER-only property endpoints", func(t *testing.T) {
		for _, path := range []string{
			"/api/v1/owner/properties",
			"/api/v1/owner/properties/" + ownPublishedID.String(),
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer tenant-token")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("GET %s as TENANT expected 403, got %d", path, rec.Code)
			}
		}
	})

	t.Run("OWNER receives only their own properties (DRAFT, PUBLISHED, ARCHIVED) and never other owners", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/owner/properties", nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data PropertyListResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.Total != 3 || len(env.Data.Items) != 3 {
			t.Fatalf("expected 3 own properties, got total=%d items=%d", env.Data.Total, len(env.Data.Items))
		}
		for _, item := range env.Data.Items {
			if item.OwnerID != ownerID {
				t.Fatalf("OWNER received property belonging to another owner: %s", item.OwnerID)
			}
		}
	})

	t.Run("OWNER cannot spoof owner_id via query parameter", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/owner/properties?owner_id="+otherOwnerID.String(), nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if repo.lastOwnerFilter != ownerID {
			t.Fatalf("expected repository filter ownerID=%s from auth context, got %s", ownerID, repo.lastOwnerFilter)
		}
		var env struct {
			Data PropertyListResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		for _, item := range env.Data.Items {
			if item.OwnerID != ownerID {
				t.Fatalf("spoofed owner_id leaked another owner's property: %s", item.OwnerID)
			}
		}
	})

	t.Run("TENANT receives only PUBLISHED properties across owners", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/properties", nil)
		req.Header.Set("Authorization", "Bearer tenant-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		var env struct {
			Data PropertyListResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.Total != 2 || len(env.Data.Items) != 2 {
			t.Fatalf("expected 2 published properties, got total=%d items=%d", env.Data.Total, len(env.Data.Items))
		}
		for _, item := range env.Data.Items {
			if item.Status != "PUBLISHED" {
				t.Fatalf("TENANT received non-PUBLISHED property: id=%s status=%s", item.ID, item.Status)
			}
		}
	})

	t.Run("by-ID endpoints enforce OWNER ownership and TENANT PUBLISHED visibility", func(t *testing.T) {
		// OWNER can view own DRAFT property on /owner/properties/:id and /properties/:id
		for _, path := range []string{
			"/api/v1/owner/properties/" + ownDraftID.String(),
			"/api/v1/properties/" + ownDraftID.String(),
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer owner-token")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("OWNER GET %s expected 200, got %d", path, rec.Code)
			}
		}

		// OWNER cannot view other owner's PUBLISHED or DRAFT property by ID
		for _, path := range []string{
			"/api/v1/owner/properties/" + otherPublishedID.String(),
			"/api/v1/properties/" + otherPublishedID.String(),
			"/api/v1/owner/properties/" + otherDraftID.String(),
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer owner-token")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("OWNER GET %s expected 404, got %d", path, rec.Code)
			}
		}

		// TENANT can view PUBLISHED property but not DRAFT or ARCHIVED
		reqPub := httptest.NewRequest(http.MethodGet, "/api/v1/properties/"+otherPublishedID.String(), nil)
		reqPub.Header.Set("Authorization", "Bearer tenant-token")
		recPub := httptest.NewRecorder()
		r.ServeHTTP(recPub, reqPub)
		if recPub.Code != http.StatusOK {
			t.Fatalf("TENANT GET published expected 200, got %d", recPub.Code)
		}

		for _, hiddenID := range []uuid.UUID{ownDraftID, ownArchivedID} {
			reqHid := httptest.NewRequest(http.MethodGet, "/api/v1/properties/"+hiddenID.String(), nil)
			reqHid.Header.Set("Authorization", "Bearer tenant-token")
			recHid := httptest.NewRecorder()
			r.ServeHTTP(recHid, reqHid)
			if recHid.Code != http.StatusNotFound {
				t.Fatalf("TENANT GET %s expected 404, got %d", hiddenID, recHid.Code)
			}
		}
	})

	t.Run("PATCH /owner/properties/:id enforces OWNER role and ownership", func(t *testing.T) {
		body := `{"name":"Own Draft Updated","description":"Updated desc","address":"Jl. Baru No. 99","city":"Jakarta Selatan","province":"DKI Jakarta","facility_ids":[]}`

		// TENANT is rejected with 403
		reqTenant := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+ownDraftID.String(), strings.NewReader(body))
		reqTenant.Header.Set("Content-Type", "application/json")
		reqTenant.Header.Set("Authorization", "Bearer tenant-token")
		recTenant := httptest.NewRecorder()
		r.ServeHTTP(recTenant, reqTenant)
		if recTenant.Code != http.StatusForbidden {
			t.Fatalf("TENANT PATCH expected 403, got %d", recTenant.Code)
		}

		// OWNER cannot update another owner's property -> 404
		reqOther := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+otherPublishedID.String(), strings.NewReader(body))
		reqOther.Header.Set("Content-Type", "application/json")
		reqOther.Header.Set("Authorization", "Bearer owner-token")
		recOther := httptest.NewRecorder()
		r.ServeHTTP(recOther, reqOther)
		if recOther.Code != http.StatusNotFound {
			t.Fatalf("OWNER PATCH other owner property expected 404, got %d", recOther.Code)
		}

		// OWNER updates own property -> 200
		reqOwn := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+ownDraftID.String(), strings.NewReader(body))
		reqOwn.Header.Set("Content-Type", "application/json")
		reqOwn.Header.Set("Authorization", "Bearer owner-token")
		recOwn := httptest.NewRecorder()
		r.ServeHTTP(recOwn, reqOwn)
		if recOwn.Code != http.StatusOK {
			t.Fatalf("OWNER PATCH own property expected 200, got %d (body=%s)", recOwn.Code, recOwn.Body.String())
		}
		var env struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(recOwn.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.Name != "Own Draft Updated" {
			t.Fatalf("expected updated name, got %q", env.Data.Name)
		}
	})
}
