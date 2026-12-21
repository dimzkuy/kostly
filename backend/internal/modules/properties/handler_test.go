package properties

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
		GenderType:        params.GenderType,
		Description:       params.Description,
		Address:           params.Address,
		City:              params.City,
		Province:          params.Province,
		Latitude:          params.Latitude,
		Longitude:         params.Longitude,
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

func (m *mockPropertiesRepo) UpdateOwnerProperty(_ context.Context, params UpdatePropertyParams) (*UpdateOwnerPropertyResult, error) {
	m.calls++
	m.lastOwnerFilter = params.OwnerID
	facNames := make([]string, 0, len(params.FacilityIDs))
	for _, fid := range params.FacilityIDs {
		name, ok := m.validFacilities[fid]
		if !ok {
			return nil, ErrInvalidFacilityIDs
		}
		facNames = append(facNames, name)
	}
	if m.failTx {
		return nil, errors.New("tx failed: update error")
	}
	for i := range m.stored {
		if m.stored[i].ID == params.PropertyID && m.stored[i].OwnerID == params.OwnerID {
			m.stored[i].Name = params.Name
			m.stored[i].GenderType = params.GenderType
			m.stored[i].Description = params.Description
			m.stored[i].Address = params.Address
			m.stored[i].City = params.City
			m.stored[i].Province = params.Province
			m.stored[i].Latitude = params.Latitude
			m.stored[i].Longitude = params.Longitude
			if params.Status != nil {
				m.stored[i].Status = *params.Status
			}
			m.stored[i].FacilityNames = facNames

			obsoleteCandidates := make([]string, 0)
			if len(params.RemoveImageIDs) > 0 && len(m.stored[i].Images) > 1 {
				coverID := m.stored[i].Images[0].ID
				remSet := make(map[uuid.UUID]struct{}, len(params.RemoveImageIDs))
				for _, rid := range params.RemoveImageIDs {
					if rid != coverID {
						remSet[rid] = struct{}{}
					}
				}
				kept := make([]CreatedImage, 0, len(m.stored[i].Images))
				for _, img := range m.stored[i].Images {
					if _, del := remSet[img.ID]; del {
						obsoleteCandidates = append(obsoleteCandidates, img.StoragePath)
					} else {
						kept = append(kept, img)
					}
				}
				m.stored[i].Images = kept
			}

			if params.CoverImage != nil {
				if len(m.stored[i].Images) > 0 {
					oldPath := m.stored[i].Images[0].StoragePath
					m.stored[i].Images[0].StoragePath = params.CoverImage.StoragePath
					if oldPath != params.CoverImage.StoragePath {
						obsoleteCandidates = append(obsoleteCandidates, oldPath)
					}
				} else {
					m.stored[i].Images = append(m.stored[i].Images, CreatedImage{
						ID:          params.CoverImage.ID,
						StoragePath: params.CoverImage.StoragePath,
						SortOrder:   0,
					})
				}
			}

			if len(params.GalleryImages) > 0 {
				maxSort := 0
				for _, img := range m.stored[i].Images {
					if img.SortOrder > maxSort {
						maxSort = img.SortOrder
					}
				}
				for idx, gi := range params.GalleryImages {
					m.stored[i].Images = append(m.stored[i].Images, CreatedImage{
						ID:          gi.ID,
						StoragePath: gi.StoragePath,
						SortOrder:   maxSort + 1 + idx,
					})
				}
			}

			obsoleteKeys := make([]string, 0, len(obsoleteCandidates))
			for _, cand := range obsoleteCandidates {
				stillReferenced := false
				for _, prop := range m.stored {
					for _, img := range prop.Images {
						if img.StoragePath == cand {
							stillReferenced = true
							break
						}
					}
					if stillReferenced {
						break
					}
				}
				if !stillReferenced {
					obsoleteKeys = append(obsoleteKeys, cand)
				}
			}

			cp := m.stored[i]
			cp.Images = append([]CreatedImage(nil), m.stored[i].Images...)
			return &UpdateOwnerPropertyResult{
				Property:          &cp,
				ObsoleteImageKeys: obsoleteKeys,
			}, nil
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

func (m *mockPropertiesRepo) DeleteOwnerProperty(_ context.Context, propertyID uuid.UUID, ownerID uuid.UUID) ([]string, error) {
	for i := range m.stored {
		if m.stored[i].ID == propertyID && m.stored[i].OwnerID == ownerID {
			if m.stored[i].HasBookingHistory {
				return nil, ErrPropertyHasBookingHistory
			}
			var candidates []string
			for _, img := range m.stored[i].Images {
				candidates = append(candidates, img.StoragePath)
			}
			for _, rm := range m.stored[i].Rooms {
				for _, img := range rm.Images {
					candidates = append(candidates, img.StoragePath)
				}
			}
			m.stored = append(m.stored[:i], m.stored[i+1:]...)
			obsolete := make([]string, 0, len(candidates))
			for _, cand := range candidates {
				stillReferenced := false
				for _, prop := range m.stored {
					for _, img := range prop.Images {
						if img.StoragePath == cand {
							stillReferenced = true
							break
						}
					}
					if stillReferenced {
						break
					}
				}
				if !stillReferenced {
					obsolete = append(obsolete, cand)
				}
			}
			return obsolete, nil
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
	ownerRoutes.DELETE("/properties/:id", h.DeleteOwner)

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

func buildMultipartUpdateReq(t *testing.T, payload any, coverImage []byte, galleryImages [][]byte) *http.Request {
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
	if len(coverImage) > 0 {
		part, err := writer.CreateFormFile("cover_image", "cover.jpg")
		if err != nil {
			t.Fatalf("CreateFormFile cover_image: %v", err)
		}
		_, _ = part.Write(coverImage)
	}
	for i, img := range galleryImages {
		part, err := writer.CreateFormFile("gallery_images", fmt.Sprintf("gallery-%d.png", i))
		if err != nil {
			t.Fatalf("CreateFormFile gallery_images: %v", err)
		}
		_, _ = part.Write(img)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	return &http.Request{
		Method: http.MethodPatch,
		Header: http.Header{"Content-Type": []string{writer.FormDataContentType()}},
		Body:   ioNopCloser(&body),
	}
}

func ioNopCloser(b *bytes.Buffer) *nopReadCloser {
	return &nopReadCloser{Reader: bytes.NewReader(b.Bytes())}
}

type nopReadCloser struct {
	*bytes.Reader
}

func (n *nopReadCloser) Close() error { return nil }

func TestUpdatePropertyGenderAndCoverPhoto(t *testing.T) {
	jpegBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 32)...)
	pngBytes := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, make([]byte, 32)...)

	setup := func(failTx bool, failUploadIdx int) (*gin.Engine, *mockPropertiesRepo, *mockStorageClient, uuid.UUID, string, string) {
		repo := &mockPropertiesRepo{failTx: failTx}
		store := &mockStorageClient{objects: map[string]string{}, failUploadAtIdx: failUploadIdx}
		r, ownerID := setupPropertiesTestRouter(repo, store)

		propID := uuid.New()
		oldCoverPath := fmt.Sprintf("properties/%s/old-cover.jpg", propID)
		galleryPath := fmt.Sprintf("properties/%s/gallery-1.png", propID)
		store.objects["kost-photos/"+oldCoverPath] = "image/jpeg"
		store.objects["kost-photos/"+galleryPath] = "image/png"

		now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
		repo.stored = []CreatedProperty{
			{
				ID:         propID,
				OwnerID:    ownerID,
				Name:       "Kost Wawa",
				GenderType: "CAMPUR",
				Address:    "Jl. Senopati No. 1",
				City:       "Jakarta Selatan",
				Province:   "DKI Jakarta",
				Status:     "PUBLISHED",
				Images: []CreatedImage{
					{ID: uuid.New(), StoragePath: oldCoverPath, SortOrder: 0},
					{ID: uuid.New(), StoragePath: galleryPath, SortOrder: 1},
				},
				CreatedAt: now,
				UpdatedAt: now,
			},
		}
		return r, repo, store, propID, oldCoverPath, galleryPath
	}

	t.Run("Bug 1: updates gender_type from CAMPUR to PUTRA and persists on GET", func(t *testing.T) {
		r, _, _, propID, _, _ := setup(false, 0)
		body := `{"name":"Kost Wawa","gender_type":"PUTRA","description":"Nyaman","address":"Jl. Senopati No. 1","city":"Jakarta Selatan","province":"DKI Jakarta","facility_ids":[]}`
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var patchEnv struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &patchEnv); err != nil {
			t.Fatalf("decode PATCH: %v", err)
		}
		if patchEnv.Data.GenderType != "PUTRA" {
			t.Fatalf("expected gender_type=PUTRA in PATCH response, got %q", patchEnv.Data.GenderType)
		}

		getReq := httptest.NewRequest(http.MethodGet, "/api/v1/owner/properties/"+propID.String(), nil)
		getReq.Header.Set("Authorization", "Bearer owner-token")
		getRec := httptest.NewRecorder()
		r.ServeHTTP(getRec, getReq)
		if getRec.Code != http.StatusOK {
			t.Fatalf("GET expected 200, got %d", getRec.Code)
		}
		var getEnv struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(getRec.Body.Bytes(), &getEnv); err != nil {
			t.Fatalf("decode GET: %v", err)
		}
		if getEnv.Data.GenderType != "PUTRA" {
			t.Fatalf("expected persisted gender_type=PUTRA on GET, got %q", getEnv.Data.GenderType)
		}
	})

	t.Run("Bug 1: rejects invalid gender_type with 400 VALIDATION_ERROR", func(t *testing.T) {
		r, _, _, propID, _, _ := setup(false, 0)
		body := `{"name":"Kost Wawa","gender_type":"INVALID","description":"","address":"Jl. Senopati No. 1","city":"Jakarta Selatan","province":"DKI Jakarta","facility_ids":[]}`
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("Bug 2: replacing cover_image replaces slot 0 without adding a new photo and cleans up old cover", func(t *testing.T) {
		r, _, store, propID, oldCoverPath, galleryPath := setup(false, 0)
		payload := UpdatePropertyRequest{
			Name:       "Kost Wawa",
			GenderType: "PUTRI",
			Address:    "Jl. Senopati No. 1",
			City:       "Jakarta Selatan",
			Province:   "DKI Jakarta",
		}
		baseReq := buildMultipartUpdateReq(t, payload, jpegBytes, nil)
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), baseReq.Body)
		req.Header = baseReq.Header
		req.Header.Set("Authorization", "Bearer owner-token")

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(env.Data.Images) != 2 {
			t.Fatalf("expected image count to stay 2 (replace cover, not append), got %d", len(env.Data.Images))
		}
		if env.Data.Images[0].StoragePath == oldCoverPath {
			t.Fatalf("expected images[0] storage_path to be replaced, still %q", oldCoverPath)
		}
		if env.Data.Images[1].StoragePath != galleryPath {
			t.Fatalf("expected gallery image at index 1 to be preserved, got %q", env.Data.Images[1].StoragePath)
		}
		if _, exists := store.objects["kost-photos/"+oldCoverPath]; exists {
			t.Fatalf("expected old cover object %q to be deleted after DB commit", oldCoverPath)
		}
		if _, exists := store.objects["kost-photos/"+galleryPath]; !exists {
			t.Fatalf("expected gallery object %q to remain in storage", galleryPath)
		}
	})

	t.Run("Bug 2: failed cover upload keeps DB and old cover untouched", func(t *testing.T) {
		r, repo, store, propID, oldCoverPath, _ := setup(false, 1)
		payload := UpdatePropertyRequest{
			Name:       "Kost Wawa",
			GenderType: "CAMPUR",
			Address:    "Jl. Senopati No. 1",
			City:       "Jakarta Selatan",
			Province:   "DKI Jakarta",
		}
		baseReq := buildMultipartUpdateReq(t, payload, jpegBytes, nil)
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), baseReq.Body)
		req.Header = baseReq.Header
		req.Header.Set("Authorization", "Bearer owner-token")

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on storage upload failure, got %d", rec.Code)
		}
		if repo.calls != 0 {
			t.Fatalf("expected repo not to be called when upload fails, calls=%d", repo.calls)
		}
		if _, exists := store.objects["kost-photos/"+oldCoverPath]; !exists {
			t.Fatalf("expected old cover %q to remain intact on upload failure", oldCoverPath)
		}
		if len(store.objects) != 2 {
			t.Fatalf("expected storage object count to remain 2, got %d", len(store.objects))
		}
	})

	t.Run("Bug 2: failed DB update cleans up newly uploaded cover and preserves old cover", func(t *testing.T) {
		r, _, store, propID, oldCoverPath, galleryPath := setup(true, 0)
		payload := UpdatePropertyRequest{
			Name:       "Kost Wawa",
			GenderType: "CAMPUR",
			Address:    "Jl. Senopati No. 1",
			City:       "Jakarta Selatan",
			Province:   "DKI Jakarta",
		}
		baseReq := buildMultipartUpdateReq(t, payload, jpegBytes, nil)
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), baseReq.Body)
		req.Header = baseReq.Header
		req.Header.Set("Authorization", "Bearer owner-token")

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on DB failure, got %d", rec.Code)
		}
		if _, exists := store.objects["kost-photos/"+oldCoverPath]; !exists {
			t.Fatalf("expected old cover %q to remain intact when DB update fails", oldCoverPath)
		}
		if _, exists := store.objects["kost-photos/"+galleryPath]; !exists {
			t.Fatalf("expected gallery %q to remain intact when DB update fails", galleryPath)
		}
		if len(store.objects) != 2 {
			t.Fatalf("expected newly uploaded cover to be cleaned up so storage count remains 2, got %d", len(store.objects))
		}
	})

	t.Run("Bug 2: adding gallery_images appends without replacing cover", func(t *testing.T) {
		r, _, _, propID, oldCoverPath, _ := setup(false, 0)
		payload := UpdatePropertyRequest{
			Name:       "Kost Wawa",
			GenderType: "CAMPUR",
			Address:    "Jl. Senopati No. 1",
			City:       "Jakarta Selatan",
			Province:   "DKI Jakarta",
		}
		baseReq := buildMultipartUpdateReq(t, payload, nil, [][]byte{pngBytes})
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), baseReq.Body)
		req.Header = baseReq.Header
		req.Header.Set("Authorization", "Bearer owner-token")

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		var env struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(env.Data.Images) != 3 {
			t.Fatalf("expected 3 images after appending 1 gallery photo, got %d", len(env.Data.Images))
		}
		if env.Data.Images[0].StoragePath != oldCoverPath {
			t.Fatalf("expected cover image to remain unchanged, got %q", env.Data.Images[0].StoragePath)
		}
	})

	t.Run("Bug 1: multipart PATCH updates gender_type to PUTRA and PUTRI and persists across GET", func(t *testing.T) {
		r, _, _, propID, _, _ := setup(false, 0)

		for _, targetGender := range []string{"PUTRA", "PUTRI"} {
			payload := UpdatePropertyRequest{
				Name:       "Kost Wawa",
				GenderType: targetGender,
				Address:    "Jl. Senopati No. 1",
				City:       "Jakarta Selatan",
				Province:   "DKI Jakarta",
			}
			baseReq := buildMultipartUpdateReq(t, payload, nil, nil)
			req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), baseReq.Body)
			req.Header = baseReq.Header
			req.Header.Set("Authorization", "Bearer owner-token")

			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("multipart PATCH (%s) expected 200, got %d (body=%s)", targetGender, rec.Code, rec.Body.String())
			}

			var patchEnv struct {
				Data PropertyResponse `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &patchEnv); err != nil {
				t.Fatalf("decode PATCH (%s): %v", targetGender, err)
			}
			if patchEnv.Data.GenderType != targetGender {
				t.Fatalf("expected PATCH gender_type=%s, got %q", targetGender, patchEnv.Data.GenderType)
			}

			getReq := httptest.NewRequest(http.MethodGet, "/api/v1/owner/properties/"+propID.String(), nil)
			getReq.Header.Set("Authorization", "Bearer owner-token")
			getRec := httptest.NewRecorder()
			r.ServeHTTP(getRec, getReq)
			if getRec.Code != http.StatusOK {
				t.Fatalf("GET (%s) expected 200, got %d", targetGender, getRec.Code)
			}
			var getEnv struct {
				Data PropertyResponse `json:"data"`
			}
			if err := json.Unmarshal(getRec.Body.Bytes(), &getEnv); err != nil {
				t.Fatalf("decode GET (%s): %v", targetGender, err)
			}
			if getEnv.Data.GenderType != targetGender {
				t.Fatalf("expected persisted GET gender_type=%s, got %q", targetGender, getEnv.Data.GenderType)
			}
		}
	})
}

func TestPropertyPhotoGalleryManagement(t *testing.T) {
	jpegBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 32)...)
	pngBytes := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, make([]byte, 32)...)

	setup := func(failTx bool, failUploadIdx int) (*gin.Engine, *mockPropertiesRepo, *mockStorageClient, uuid.UUID, uuid.UUID, uuid.UUID, string, string) {
		repo := &mockPropertiesRepo{failTx: failTx}
		store := &mockStorageClient{objects: map[string]string{}, failUploadAtIdx: failUploadIdx}
		r, ownerID := setupPropertiesTestRouter(repo, store)

		propID := uuid.New()
		coverID := uuid.New()
		gallery1ID := uuid.New()
		coverPath := fmt.Sprintf("properties/%s/cover.jpg", propID)
		gallery1Path := fmt.Sprintf("properties/%s/gallery-1.png", propID)
		store.objects["kost-photos/"+coverPath] = "image/jpeg"
		store.objects["kost-photos/"+gallery1Path] = "image/png"

		now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		repo.stored = []CreatedProperty{
			{
				ID:         propID,
				OwnerID:    ownerID,
				Name:       "Kost Galeri",
				GenderType: "CAMPUR",
				Address:    "Jl. Melati No. 12",
				City:       "Jakarta Selatan",
				Province:   "DKI Jakarta",
				Status:     "PUBLISHED",
				Images: []CreatedImage{
					{ID: coverID, StoragePath: coverPath, SortOrder: 0},
					{ID: gallery1ID, StoragePath: gallery1Path, SortOrder: 1},
				},
				CreatedAt: now,
				UpdatedAt: now,
			},
		}
		return r, repo, store, propID, coverID, gallery1ID, coverPath, gallery1Path
	}

	t.Run("uploads multiple gallery images in one operation while keeping cover and existing gallery intact", func(t *testing.T) {
		r, _, store, propID, _, _, coverPath, gallery1Path := setup(false, 0)
		payload := UpdatePropertyRequest{
			Name:       "Kost Galeri",
			GenderType: "CAMPUR",
			Address:    "Jl. Melati No. 12",
			City:       "Jakarta Selatan",
			Province:   "DKI Jakarta",
		}
		baseReq := buildMultipartUpdateReq(t, payload, nil, [][]byte{pngBytes, jpegBytes})
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), baseReq.Body)
		req.Header = baseReq.Header
		req.Header.Set("Authorization", "Bearer owner-token")

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}

		var env struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(env.Data.Images) != 4 {
			t.Fatalf("expected 4 total images (1 cover + 3 gallery), got %d", len(env.Data.Images))
		}
		if env.Data.Images[0].StoragePath != coverPath {
			t.Fatalf("expected cover image unchanged at index 0, got %q", env.Data.Images[0].StoragePath)
		}
		if env.Data.Images[1].StoragePath != gallery1Path {
			t.Fatalf("expected existing gallery image unchanged at index 1, got %q", env.Data.Images[1].StoragePath)
		}
		if len(store.objects) != 4 {
			t.Fatalf("expected 4 objects in storage, got %d", len(store.objects))
		}
	})

	t.Run("deletes individual gallery image without affecting cover and protects cover from remove_image_ids", func(t *testing.T) {
		r, _, store, propID, coverID, gallery1ID, coverPath, gallery1Path := setup(false, 0)
		payload := UpdatePropertyRequest{
			Name:           "Kost Galeri",
			GenderType:     "CAMPUR",
			Address:        "Jl. Melati No. 12",
			City:           "Jakarta Selatan",
			Province:       "DKI Jakarta",
			RemoveImageIDs: []string{coverID.String(), gallery1ID.String()},
		}
		baseReq := buildMultipartUpdateReq(t, payload, nil, nil)
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), baseReq.Body)
		req.Header = baseReq.Header
		req.Header.Set("Authorization", "Bearer owner-token")

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		var env struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(env.Data.Images) != 1 || env.Data.Images[0].ID != coverID {
			t.Fatalf("expected cover image to remain intact and gallery image deleted, got %+v", env.Data.Images)
		}
		if _, exists := store.objects["kost-photos/"+coverPath]; !exists {
			t.Fatalf("expected cover object %q to remain in storage", coverPath)
		}
		if _, exists := store.objects["kost-photos/"+gallery1Path]; exists {
			t.Fatalf("expected deleted gallery object %q to be removed from storage", gallery1Path)
		}
	})

	t.Run("does not delete storage object if still referenced by another property", func(t *testing.T) {
		r, repo, store, propID, _, gallery1ID, _, gallery1Path := setup(false, 0)
		repo.stored = append(repo.stored, CreatedProperty{
			ID:         uuid.New(),
			OwnerID:    uuid.New(),
			Name:       "Other Kost",
			GenderType: "CAMPUR",
			Address:    "Jl. Lain",
			City:       "Bandung",
			Province:   "Jabar",
			Status:     "PUBLISHED",
			Images: []CreatedImage{
				{ID: uuid.New(), StoragePath: gallery1Path, SortOrder: 0},
			},
		})

		payload := UpdatePropertyRequest{
			Name:           "Kost Galeri",
			GenderType:     "CAMPUR",
			Address:        "Jl. Melati No. 12",
			City:           "Jakarta Selatan",
			Province:       "DKI Jakarta",
			RemoveImageIDs: []string{gallery1ID.String()},
		}
		baseReq := buildMultipartUpdateReq(t, payload, nil, nil)
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), baseReq.Body)
		req.Header = baseReq.Header
		req.Header.Set("Authorization", "Bearer owner-token")

		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if _, exists := store.objects["kost-photos/"+gallery1Path]; !exists {
			t.Fatalf("expected shared storage object %q NOT to be deleted while still referenced", gallery1Path)
		}
	})

	t.Run("rejects invalid file format and oversized gallery upload", func(t *testing.T) {
		r, repo, _, propID, _, _, _, _ := setup(false, 0)
		payload := UpdatePropertyRequest{
			Name:       "Kost Galeri",
			GenderType: "CAMPUR",
			Address:    "Jl. Melati No. 12",
			City:       "Jakarta Selatan",
			Province:   "DKI Jakarta",
		}

		// Invalid MIME (plain text)
		badReq := buildMultipartUpdateReq(t, payload, nil, [][]byte{[]byte("not an image file")})
		req1 := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), badReq.Body)
		req1.Header = badReq.Header
		req1.Header.Set("Authorization", "Bearer owner-token")
		rec1 := httptest.NewRecorder()
		r.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid image format, got %d", rec1.Code)
		}

		// Oversized (> 5 MB)
		oversized := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, make([]byte, MaxPhotoSizeBytes+10)...)
		bigReq := buildMultipartUpdateReq(t, payload, nil, [][]byte{oversized})
		req2 := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propID.String(), bigReq.Body)
		req2.Header = bigReq.Header
		req2.Header.Set("Authorization", "Bearer owner-token")
		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected 413 for oversized image, got %d", rec2.Code)
		}
		if repo.calls != 0 {
			t.Fatalf("expected repo not to be called for invalid uploads, calls=%d", repo.calls)
		}
	})

	t.Run("failed gallery upload or DB update preserves existing storage objects without orphans", func(t *testing.T) {
		// Upload failure on 2nd gallery image cleans up 1st uploaded gallery image
		rFailUp, repoFailUp, storeFailUp, propIDUp, _, _, _, _ := setup(false, 2)
		payload := UpdatePropertyRequest{
			Name:       "Kost Galeri",
			GenderType: "CAMPUR",
			Address:    "Jl. Melati No. 12",
			City:       "Jakarta Selatan",
			Province:   "DKI Jakarta",
		}
		baseReqUp := buildMultipartUpdateReq(t, payload, nil, [][]byte{pngBytes, jpegBytes})
		reqUp := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propIDUp.String(), baseReqUp.Body)
		reqUp.Header = baseReqUp.Header
		reqUp.Header.Set("Authorization", "Bearer owner-token")
		recUp := httptest.NewRecorder()
		rFailUp.ServeHTTP(recUp, reqUp)
		if recUp.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on partial gallery upload failure, got %d", recUp.Code)
		}
		if repoFailUp.calls != 0 || len(storeFailUp.objects) != 2 {
			t.Fatalf("expected 0 repo calls and 2 original storage objects, calls=%d objs=%d", repoFailUp.calls, len(storeFailUp.objects))
		}

		// DB failure cleans up uploaded gallery image and preserves existing objects
		rFailDB, _, storeFailDB, propIDDB, _, _, coverPath, gallery1Path := setup(true, 0)
		baseReqDB := buildMultipartUpdateReq(t, payload, nil, [][]byte{pngBytes})
		reqDB := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+propIDDB.String(), baseReqDB.Body)
		reqDB.Header = baseReqDB.Header
		reqDB.Header.Set("Authorization", "Bearer owner-token")
		recDB := httptest.NewRecorder()
		rFailDB.ServeHTTP(recDB, reqDB)
		if recDB.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on DB failure, got %d", recDB.Code)
		}
		if len(storeFailDB.objects) != 2 {
			t.Fatalf("expected 2 original storage objects after DB rollback cleanup, got %d", len(storeFailDB.objects))
		}
		if _, ok := storeFailDB.objects["kost-photos/"+coverPath]; !ok {
			t.Fatalf("expected cover object to remain intact")
		}
		if _, ok := storeFailDB.objects["kost-photos/"+gallery1Path]; !ok {
			t.Fatalf("expected existing gallery object to remain intact")
		}
	})

	t.Run("Property Detail GET returns cover and gallery without duplication and handles empty gallery", func(t *testing.T) {
		r, repo, _, propID, _, _, coverPath, gallery1Path := setup(false, 0)
		// Both OWNER and TENANT can retrieve published property with cover + gallery
		for _, token := range []string{"owner-token", "tenant-token"} {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/properties/"+propID.String(), nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET detail (%s) expected 200, got %d", token, rec.Code)
			}
			var env struct {
				Data PropertyResponse `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(env.Data.Images) != 2 || env.Data.Images[0].StoragePath != coverPath || env.Data.Images[1].StoragePath != gallery1Path {
				t.Fatalf("unexpected detail images: %+v", env.Data.Images)
			}
		}

		// Empty gallery (cover only)
		repo.stored[0].Images = repo.stored[0].Images[:1]
		reqEmpty := httptest.NewRequest(http.MethodGet, "/api/v1/properties/"+propID.String(), nil)
		reqEmpty.Header.Set("Authorization", "Bearer tenant-token")
		recEmpty := httptest.NewRecorder()
		r.ServeHTTP(recEmpty, reqEmpty)
		if recEmpty.Code != http.StatusOK {
			t.Fatalf("expected 200 for cover-only property, got %d", recEmpty.Code)
		}
		var emptyEnv struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(recEmpty.Body.Bytes(), &emptyEnv); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(emptyEnv.Data.Images) != 1 || emptyEnv.Data.Images[0].StoragePath != coverPath {
			t.Fatalf("expected 1 cover image with empty gallery, got %+v", emptyEnv.Data.Images)
		}
	})

	t.Run("TENANT listing count reflects exact PUBLISHED total across pagination", func(t *testing.T) {
		r, repo, _, _, _, _, _, _ := setup(false, 0)
		now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		repo.stored = []CreatedProperty{
			{ID: uuid.New(), OwnerID: uuid.New(), Name: "Pub 1", GenderType: "CAMPUR", Address: "Jl. 1", City: "Jakarta", Province: "DKI", Status: "PUBLISHED", CreatedAt: now, UpdatedAt: now},
			{ID: uuid.New(), OwnerID: uuid.New(), Name: "Draft 1", GenderType: "PUTRA", Address: "Jl. 2", City: "Jakarta", Province: "DKI", Status: "DRAFT", CreatedAt: now, UpdatedAt: now},
			{ID: uuid.New(), OwnerID: uuid.New(), Name: "Archived 1", GenderType: "PUTRI", Address: "Jl. 3", City: "Jakarta", Province: "DKI", Status: "ARCHIVED", CreatedAt: now, UpdatedAt: now},
		}

		// Page 1 with limit=1, offset=0: items=1, total=1
		req1 := httptest.NewRequest(http.MethodGet, "/api/v1/properties?limit=1&offset=0", nil)
		req1.Header.Set("Authorization", "Bearer tenant-token")
		rec1 := httptest.NewRecorder()
		r.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec1.Code)
		}
		var env1 struct {
			Data PropertyListResponse `json:"data"`
		}
		if err := json.Unmarshal(rec1.Body.Bytes(), &env1); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env1.Data.Total != 1 || len(env1.Data.Items) != 1 {
			t.Fatalf("expected total=1 items=1, got total=%d items=%d", env1.Data.Total, len(env1.Data.Items))
		}

		// Add second PUBLISHED property and verify pagination limit=1 does not inflate total
		repo.stored = append(repo.stored, CreatedProperty{
			ID: uuid.New(), OwnerID: uuid.New(), Name: "Pub 2", GenderType: "PUTRI", Address: "Jl. 4", City: "Bandung", Province: "Jabar", Status: "PUBLISHED", CreatedAt: now, UpdatedAt: now,
		})
		req2 := httptest.NewRequest(http.MethodGet, "/api/v1/properties?limit=1&offset=1", nil)
		req2.Header.Set("Authorization", "Bearer tenant-token")
		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec2.Code)
		}
		var env2 struct {
			Data PropertyListResponse `json:"data"`
		}
		if err := json.Unmarshal(rec2.Body.Bytes(), &env2); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env2.Data.Total != 2 || len(env2.Data.Items) != 1 {
			t.Fatalf("expected total=2 items=1, got total=%d items=%d", env2.Data.Total, len(env2.Data.Items))
		}
	})
}

func TestPropertyCoordinatesValidationAndPersistence(t *testing.T) {
	latPtr := func(v float64) *float64 { return &v }

	t.Run("validates coordinates on Create and Update (ranges, pairing, NaN, Inf, null)", func(t *testing.T) {
		repo := &mockPropertiesRepo{}
		svc := NewService(repo, &mockStorageClient{}, "kost-photos", 15*time.Minute)
		ownerAuth := middleware.AuthUser{UserID: uuid.New(), Role: middleware.RoleOwner, EmailVerified: true}

		baseCreate := func(lat, lng *float64) CreatePropertyRequest {
			return CreatePropertyRequest{
				Name:       "Kost Peta",
				GenderType: "CAMPUR",
				Address:    "Jl. Sudirman No. 1",
				City:       "Jakarta Selatan",
				Province:   "DKI Jakarta",
				Latitude:   lat,
				Longitude:  lng,
				Status:     "PUBLISHED",
				Rooms:      []CreateRoomRequest{{Name: "Standard", MonthlyPrice: 1500000, Capacity: 1, Status: "ACTIVE"}},
			}
		}

		// Both null -> valid
		createdNull, err := svc.Create(context.Background(), ownerAuth, baseCreate(nil, nil), CreatePropertyFiles{})
		if err != nil {
			t.Fatalf("expected null coordinates to be valid, got %v", err)
		}
		if createdNull.Latitude != nil || createdNull.Longitude != nil {
			t.Fatalf("expected nil coordinates, got lat=%v lng=%v", createdNull.Latitude, createdNull.Longitude)
		}

		// Valid pair -> valid
		createdValid, err := svc.Create(context.Background(), ownerAuth, baseCreate(latPtr(-6.2088), latPtr(106.8456)), CreatePropertyFiles{})
		if err != nil {
			t.Fatalf("expected valid coordinates to succeed, got %v", err)
		}
		if createdValid.Latitude == nil || *createdValid.Latitude != -6.2088 || createdValid.Longitude == nil || *createdValid.Longitude != 106.8456 {
			t.Fatalf("unexpected saved coordinates: lat=%v lng=%v", createdValid.Latitude, createdValid.Longitude)
		}

		// Invalid cases
		invalidCases := []struct {
			name string
			lat  *float64
			lng  *float64
		}{
			{"latitude below -90", latPtr(-90.0001), latPtr(106.8)},
			{"latitude above 90", latPtr(90.0001), latPtr(106.8)},
			{"longitude below -180", latPtr(-6.2), latPtr(-180.0001)},
			{"longitude above 180", latPtr(-6.2), latPtr(180.0001)},
			{"only latitude provided", latPtr(-6.2), nil},
			{"only longitude provided", nil, latPtr(106.8)},
			{"NaN latitude", latPtr(math.NaN()), latPtr(106.8)},
			{"Inf longitude", latPtr(-6.2), latPtr(math.Inf(1))},
		}

		for _, tc := range invalidCases {
			if _, err := svc.Create(context.Background(), ownerAuth, baseCreate(tc.lat, tc.lng), CreatePropertyFiles{}); err == nil {
				t.Fatalf("%s: expected validation error on Create, got nil", tc.name)
			}
		}
	})

	t.Run("HTTP Create, Update, Clear to null, and GET preserve coordinates", func(t *testing.T) {
		repo := &mockPropertiesRepo{}
		r, _ := setupPropertiesTestRouter(repo, &mockStorageClient{})

		createPayload := CreatePropertyRequest{
			Name:       "Kost Koordinat",
			GenderType: "PUTRA",
			Address:    "Jl. Kemang No. 8",
			City:       "Jakarta Selatan",
			Province:   "DKI Jakarta",
			Latitude:   latPtr(-6.2615),
			Longitude:  latPtr(106.8106),
			Status:     "PUBLISHED",
			Rooms:      []CreateRoomRequest{{Name: "Standard", MonthlyPrice: 1800000, Capacity: 1, Status: "ACTIVE"}},
		}
		reqCreate := buildMultipartPropertyReq(t, createPayload, nil, nil)
		reqCreate.Header.Set("Authorization", "Bearer owner-token")
		recCreate := httptest.NewRecorder()
		r.ServeHTTP(recCreate, reqCreate)
		if recCreate.Code != http.StatusCreated {
			t.Fatalf("Create expected 201, got %d (body=%s)", recCreate.Code, recCreate.Body.String())
		}

		var createdEnv struct {
			Data PropertyResponse `json:"data"`
		}
		if err := json.Unmarshal(recCreate.Body.Bytes(), &createdEnv); err != nil {
			t.Fatalf("decode create: %v", err)
		}
		if createdEnv.Data.Latitude == nil || *createdEnv.Data.Latitude != -6.2615 {
			t.Fatalf("expected created latitude=-6.2615, got %v", createdEnv.Data.Latitude)
		}

		// Store into mock repo for subsequent GET/PATCH
		repo.stored = append(repo.stored, CreatedProperty{
			ID:         createdEnv.Data.ID,
			OwnerID:    createdEnv.Data.OwnerID,
			Name:       createdEnv.Data.Name,
			GenderType: createdEnv.Data.GenderType,
			Address:    createdEnv.Data.Address,
			City:       createdEnv.Data.City,
			Province:   createdEnv.Data.Province,
			Latitude:   createdEnv.Data.Latitude,
			Longitude:  createdEnv.Data.Longitude,
			Status:     createdEnv.Data.Status,
		})

		// Update coordinates
		updateBody := `{"name":"Kost Koordinat","gender_type":"PUTRA","description":"","address":"Jl. Kemang No. 8","city":"Jakarta Selatan","province":"DKI Jakarta","latitude":-6.9175,"longitude":107.6191,"facility_ids":[]}`
		reqUp := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+createdEnv.Data.ID.String(), strings.NewReader(updateBody))
		reqUp.Header.Set("Content-Type", "application/json")
		reqUp.Header.Set("Authorization", "Bearer owner-token")
		recUp := httptest.NewRecorder()
		r.ServeHTTP(recUp, reqUp)
		if recUp.Code != http.StatusOK {
			t.Fatalf("Update expected 200, got %d (body=%s)", recUp.Code, recUp.Body.String())
		}
		var upEnv struct {
			Data PropertyResponse `json:"data"`
		}
		_ = json.Unmarshal(recUp.Body.Bytes(), &upEnv)
		if upEnv.Data.Latitude == nil || *upEnv.Data.Latitude != -6.9175 || upEnv.Data.Longitude == nil || *upEnv.Data.Longitude != 107.6191 {
			t.Fatalf("expected updated coordinates (-6.9175, 107.6191), got (%v, %v)", upEnv.Data.Latitude, upEnv.Data.Longitude)
		}

		// Clear coordinates to null
		clearBody := `{"name":"Kost Koordinat","gender_type":"PUTRA","description":"","address":"Jl. Kemang No. 8","city":"Jakarta Selatan","province":"DKI Jakarta","latitude":null,"longitude":null,"facility_ids":[]}`
		reqClr := httptest.NewRequest(http.MethodPatch, "/api/v1/owner/properties/"+createdEnv.Data.ID.String(), strings.NewReader(clearBody))
		reqClr.Header.Set("Content-Type", "application/json")
		reqClr.Header.Set("Authorization", "Bearer owner-token")
		recClr := httptest.NewRecorder()
		r.ServeHTTP(recClr, reqClr)
		if recClr.Code != http.StatusOK {
			t.Fatalf("Clear expected 200, got %d (body=%s)", recClr.Code, recClr.Body.String())
		}
		var clrEnv struct {
			Data PropertyResponse `json:"data"`
		}
		_ = json.Unmarshal(recClr.Body.Bytes(), &clrEnv)
		if clrEnv.Data.Latitude != nil || clrEnv.Data.Longitude != nil {
			t.Fatalf("expected cleared coordinates to be nil, got (%v, %v)", clrEnv.Data.Latitude, clrEnv.Data.Longitude)
		}

		// Verify GET reflects cleared coordinates
		reqGet := httptest.NewRequest(http.MethodGet, "/api/v1/properties/"+createdEnv.Data.ID.String(), nil)
		reqGet.Header.Set("Authorization", "Bearer tenant-token")
		recGet := httptest.NewRecorder()
		r.ServeHTTP(recGet, reqGet)
		if recGet.Code != http.StatusOK {
			t.Fatalf("GET expected 200, got %d", recGet.Code)
		}
		var getEnv struct {
			Data PropertyResponse `json:"data"`
		}
		_ = json.Unmarshal(recGet.Body.Bytes(), &getEnv)
		if getEnv.Data.Latitude != nil || getEnv.Data.Longitude != nil {
			t.Fatalf("expected GET coordinates to be nil after clear, got (%v, %v)", getEnv.Data.Latitude, getEnv.Data.Longitude)
		}
	})
}

func TestDeleteOwnerProperty(t *testing.T) {
	otherOwnerID := uuid.New()
	repo := &mockPropertiesRepo{
		validFacilities: map[uuid.UUID]string{},
	}
	store := &mockStorageClient{}
	r, ownerID := setupPropertiesTestRouter(repo, store)

	ownPropID := uuid.New()
	otherPropID := uuid.New()
	bookedPropID := uuid.New()

	store.objects = map[string]string{
		"kost-photos/properties/" + ownPropID.String() + "/cover.jpg": "image/jpeg",
	}

	repo.stored = []CreatedProperty{
		{
			ID:                ownPropID,
			OwnerID:           ownerID,
			Name:              "Kost Milik Sendiri",
			GenderType:        "CAMPUR",
			Address:           "Jl. Mawar 1",
			City:              "Jakarta Selatan",
			Province:          "DKI Jakarta",
			Status:            "PUBLISHED",
			HasBookingHistory: false,
			Images: []CreatedImage{
				{ID: uuid.New(), StoragePath: "properties/" + ownPropID.String() + "/cover.jpg", SortOrder: 0},
			},
		},
		{
			ID:                otherPropID,
			OwnerID:           otherOwnerID,
			Name:              "Kost Owner Lain",
			GenderType:        "PUTRA",
			Address:           "Jl. Melati 2",
			City:              "Bandung",
			Province:          "Jawa Barat",
			Status:            "PUBLISHED",
			HasBookingHistory: false,
		},
		{
			ID:                bookedPropID,
			OwnerID:           ownerID,
			Name:              "Kost Ada Booking",
			GenderType:        "PUTRI",
			Address:           "Jl. Anggrek 3",
			City:              "Sleman",
			Province:          "DI Yogyakarta",
			Status:            "PUBLISHED",
			HasBookingHistory: true,
		},
	}

	t.Run("unauthenticated request is rejected with 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/owner/properties/"+ownPropID.String(), nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
	})

	t.Run("TENANT cannot delete property (403)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/owner/properties/"+ownPropID.String(), nil)
		req.Header.Set("Authorization", "Bearer tenant-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("OWNER cannot delete another owner's property (404)", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/owner/properties/"+otherPropID.String(), nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("property with booking history is rejected with 409", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/owner/properties/"+bookedPropID.String(), nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409, got %d (body=%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("OWNER deletes own eligible property and cannot delete it again", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/owner/properties/"+ownPropID.String(), nil)
		req.Header.Set("Authorization", "Bearer owner-token")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d (body=%s)", rec.Code, rec.Body.String())
		}
		if len(store.objects) != 0 {
			t.Fatalf("expected obsolete storage object to be deleted, remaining=%v", store.objects)
		}

		// Second delete on already deleted property returns 404
		req2 := httptest.NewRequest(http.MethodDelete, "/api/v1/owner/properties/"+ownPropID.String(), nil)
		req2.Header.Set("Authorization", "Bearer owner-token")
		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on second delete, got %d (body=%s)", rec2.Code, rec2.Body.String())
		}
	})
}
