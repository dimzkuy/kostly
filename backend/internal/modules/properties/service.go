package properties

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dimzkuy/kostly/internal/middleware"
	"github.com/dimzkuy/kostly/internal/storage"
	"github.com/google/uuid"
)

const (
	MaxPhotoSizeBytes = 5 * 1024 * 1024 // Matches kost-photos bucket limit (5242880 bytes)
	MaxPropertyPhotos = 10
	MaxRoomPhotos     = 5
	MaxRoomsPerCreate = 20
	defaultPhotoTTL   = 15 * time.Minute
	defaultListLimit  = 20
	maxListLimit      = 100
)

// ValidationError captures field-level validation failures.
type ValidationError struct {
	Details map[string]string
}

func (e *ValidationError) Error() string {
	return "validation failed"
}

// CreatePropertyRequest is the JSON payload inside multipart field "payload".
type CreatePropertyRequest struct {
	Name        string              `json:"name"`
	GenderType  string              `json:"gender_type"`
	Description string              `json:"description"`
	Address     string              `json:"address"`
	City        string              `json:"city"`
	Province    string              `json:"province"`
	Latitude    *float64            `json:"latitude"`
	Longitude   *float64            `json:"longitude"`
	Status      string              `json:"status"`
	FacilityIDs []string            `json:"facility_ids"`
	Rooms       []CreateRoomRequest `json:"rooms"`
}

// UpdatePropertyRequest is the JSON payload for PATCH /api/v1/owner/properties/:id.
type UpdatePropertyRequest struct {
	Name           string   `json:"name"`
	GenderType     string   `json:"gender_type"`
	Description    string   `json:"description"`
	Address        string   `json:"address"`
	City           string   `json:"city"`
	Province       string   `json:"province"`
	Latitude       *float64 `json:"latitude"`
	Longitude      *float64 `json:"longitude"`
	Status         *string  `json:"status,omitempty"`
	FacilityIDs    []string `json:"facility_ids"`
	RemoveImageIDs []string `json:"remove_image_ids,omitempty"`
}

// UpdatePropertyFiles holds optional uploaded image files for PATCH /api/v1/owner/properties/:id.
type UpdatePropertyFiles struct {
	CoverImage    *UploadedPhotoFile
	GalleryImages []UploadedPhotoFile
}

// CreateRoomRequest represents a single room configuration in CreatePropertyRequest.
type CreateRoomRequest struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	MonthlyPrice int64  `json:"monthly_price"`
	Capacity     int    `json:"capacity"`
	Status       string `json:"status"`
}

// UploadedPhotoFile holds raw bytes of a multipart-uploaded image.
type UploadedPhotoFile struct {
	Data []byte
}

// CreatePropertyFiles groups property and per-room uploaded image bytes.
type CreatePropertyFiles struct {
	PropertyImages []UploadedPhotoFile
	RoomImages     map[int][]UploadedPhotoFile
}

// PropertyResponse is the API response returned after creating a property with rooms.
type PropertyResponse struct {
	ID                uuid.UUID      `json:"id"`
	OwnerID           uuid.UUID      `json:"owner_id"`
	Name              string         `json:"name"`
	GenderType        string         `json:"gender_type"`
	Description       *string        `json:"description"`
	Address           string         `json:"address"`
	City              string         `json:"city"`
	Province          string         `json:"province"`
	Latitude          *float64       `json:"latitude"`
	Longitude         *float64       `json:"longitude"`
	Status            string         `json:"status"`
	HasBookingHistory bool           `json:"has_booking_history"`
	Facilities        []string       `json:"facilities"`
	Images            []ImageDTO     `json:"images"`
	Rooms             []RoomResponse `json:"rooms"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}

// RoomResponse represents a created room in PropertyResponse.
type RoomResponse struct {
	ID           uuid.UUID  `json:"id"`
	PropertyID   uuid.UUID  `json:"property_id"`
	Name         string     `json:"name"`
	Description  *string    `json:"description"`
	MonthlyPrice int64      `json:"monthly_price"`
	Capacity     int        `json:"capacity"`
	Status       string     `json:"status"`
	Images       []ImageDTO `json:"images"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// ImageDTO represents a persisted image with an optional short-lived signed URL.
type ImageDTO struct {
	ID          uuid.UUID `json:"id"`
	StoragePath string    `json:"storage_path"`
	URL         *string   `json:"url,omitempty"`
	SortOrder   int       `json:"sort_order"`
}

// PropertyListResponse is a paginated list of properties.
type PropertyListResponse struct {
	Items  []PropertyResponse `json:"items"`
	Total  int                `json:"total"`
	Limit  int                `json:"limit"`
	Offset int                `json:"offset"`
}

// Service defines business operations for the properties module.
type Service interface {
	Create(ctx context.Context, authUser middleware.AuthUser, req CreatePropertyRequest, files CreatePropertyFiles) (*PropertyResponse, error)
	UpdateOwnerProperty(ctx context.Context, authUser middleware.AuthUser, propertyID uuid.UUID, req UpdatePropertyRequest, files UpdatePropertyFiles) (*PropertyResponse, error)
	ListOwnerProperties(ctx context.Context, authUser middleware.AuthUser, limit, offset int) (*PropertyListResponse, error)
	ListPublishedProperties(ctx context.Context, limit, offset int) (*PropertyListResponse, error)
	GetOwnerProperty(ctx context.Context, authUser middleware.AuthUser, propertyID uuid.UUID) (*PropertyResponse, error)
	GetPropertyByID(ctx context.Context, authUser middleware.AuthUser, propertyID uuid.UUID) (*PropertyResponse, error)
	DeleteOwnerProperty(ctx context.Context, authUser middleware.AuthUser, propertyID uuid.UUID) error
}

type service struct {
	repo       Repository
	storage    storage.Client
	bucket     string
	signedTTL  time.Duration
}

// NewService creates a properties Service backed by Repository and optional Storage client.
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
	}
}

type preparedUpload struct {
	id          uuid.UUID
	storagePath string
	mimeType    string
	data        []byte
	sortOrder   int
}

func (s *service) Create(
	ctx context.Context,
	authUser middleware.AuthUser,
	req CreatePropertyRequest,
	files CreatePropertyFiles,
) (*PropertyResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("missing authenticated user ID")
	}

	params, propUploads, roomUploads, valErr := validateCreateProperty(authUser.UserID, req, files)
	if valErr != nil {
		return nil, valErr
	}

	totalUploads := len(propUploads)
	for _, list := range roomUploads {
		totalUploads += len(list)
	}
	if totalUploads > 0 && s.storage == nil {
		return nil, storage.ErrNotConfigured
	}

	uploadedPaths := make([]string, 0, totalUploads)
	cleanupUploaded := func() {
		for i := len(uploadedPaths) - 1; i >= 0; i-- {
			p := uploadedPaths[i]
			if delErr := s.storage.DeleteObject(ctx, s.bucket, p); delErr != nil && !errors.Is(delErr, storage.ErrObjectNotFound) {
				log.Printf("properties: failed to clean up storage object %q: %v", p, delErr)
			}
		}
	}

	for _, up := range propUploads {
		if err := s.storage.UploadObject(ctx, s.bucket, up.storagePath, up.mimeType, up.data); err != nil {
			cleanupUploaded()
			return nil, fmt.Errorf("uploading property image: %w", err)
		}
		uploadedPaths = append(uploadedPaths, up.storagePath)
	}

	for roomIdx := range params.Rooms {
		for _, up := range roomUploads[roomIdx] {
			if err := s.storage.UploadObject(ctx, s.bucket, up.storagePath, up.mimeType, up.data); err != nil {
				cleanupUploaded()
				return nil, fmt.Errorf("uploading room image: %w", err)
			}
			uploadedPaths = append(uploadedPaths, up.storagePath)
		}
	}

	created, err := s.repo.CreatePropertyWithRooms(ctx, params)
	if err != nil {
		cleanupUploaded()
		if errors.Is(err, ErrInvalidFacilityIDs) {
			return nil, &ValidationError{
				Details: map[string]string{
					"facility_ids": "One or more selected facilities do not exist.",
				},
			}
		}
		return nil, err
	}

	return s.toPropertyResponse(ctx, created), nil
}

func validateCreateProperty(
	ownerID uuid.UUID,
	req CreatePropertyRequest,
	files CreatePropertyFiles,
) (NewPropertyParams, []preparedUpload, map[int][]preparedUpload, error) {
	details := make(map[string]string)

	name := strings.TrimSpace(req.Name)
	if nameLen := utf8.RuneCountInString(name); name == "" {
		details["name"] = "Property name is required."
	} else if nameLen < 3 || nameLen > 120 {
		details["name"] = "Property name must be between 3 and 120 characters."
	}

	address := strings.TrimSpace(req.Address)
	if addrLen := utf8.RuneCountInString(address); address == "" {
		details["address"] = "Property address is required."
	} else if addrLen < 5 || addrLen > 300 {
		details["address"] = "Property address must be between 5 and 300 characters."
	}

	city := strings.TrimSpace(req.City)
	if city == "" {
		details["city"] = "City is required."
	}

	province := strings.TrimSpace(req.Province)
	if province == "" {
		details["province"] = "Province is required."
	}

	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = "DRAFT"
	}
	if status != "DRAFT" && status != "PUBLISHED" {
		details["status"] = "Status must be DRAFT or PUBLISHED."
	}

	genderType, ok := normalizeGenderType(req.GenderType)
	if !ok {
		details["gender_type"] = "Gender type must be CAMPUR, PUTRA, or PUTRI."
	}

	validateCoordinates(req.Latitude, req.Longitude, details)

	var descPtr *string
	if trimmedDesc := strings.TrimSpace(req.Description); trimmedDesc != "" {
		if utf8.RuneCountInString(trimmedDesc) > 2000 {
			details["description"] = "Description must be at most 2000 characters."
		} else {
			descPtr = &trimmedDesc
		}
	}

	seenFacilities := make(map[uuid.UUID]struct{}, len(req.FacilityIDs))
	facilityIDs := make([]uuid.UUID, 0, len(req.FacilityIDs))
	for _, rawID := range req.FacilityIDs {
		parsedID, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil || parsedID == uuid.Nil {
			details["facility_ids"] = "All facility_ids must be valid UUIDs."
			break
		}
		if _, dup := seenFacilities[parsedID]; !dup {
			seenFacilities[parsedID] = struct{}{}
			facilityIDs = append(facilityIDs, parsedID)
		}
	}

	if len(req.Rooms) == 0 {
		details["rooms"] = "At least one room is required."
	} else if len(req.Rooms) > MaxRoomsPerCreate {
		details["rooms"] = fmt.Sprintf("At most %d rooms can be created at once.", MaxRoomsPerCreate)
	}

	if len(files.PropertyImages) > MaxPropertyPhotos {
		details["property_images"] = fmt.Sprintf("At most %d property photos are allowed.", MaxPropertyPhotos)
	}

	propertyID := uuid.New()
	propUploads := make([]preparedUpload, 0, len(files.PropertyImages))
	propImages := make([]NewImageParams, 0, len(files.PropertyImages))
	for idx, f := range files.PropertyImages {
		if len(f.Data) == 0 || len(f.Data) > MaxPhotoSizeBytes {
			details["property_images"] = "Each property photo must be non-empty and at most 5 MB."
			break
		}
		mimeType, ext, ok := detectSupportedImage(f.Data)
		if !ok {
			details["property_images"] = "Property photos must be JPEG, PNG, or WebP."
			break
		}
		imgID := uuid.New()
		path := fmt.Sprintf("properties/%s/%s%s", propertyID.String(), imgID.String(), ext)
		propUploads = append(propUploads, preparedUpload{
			id:          imgID,
			storagePath: path,
			mimeType:    mimeType,
			data:        f.Data,
			sortOrder:   idx,
		})
		propImages = append(propImages, NewImageParams{
			ID:          imgID,
			StoragePath: path,
			SortOrder:   idx,
		})
	}

	rooms := make([]NewRoomParams, 0, len(req.Rooms))
	roomUploads := make(map[int][]preparedUpload, len(req.Rooms))
	for i, rm := range req.Rooms {
		roomID := uuid.New()
		rName := strings.TrimSpace(rm.Name)
		if rName == "" || utf8.RuneCountInString(rName) > 100 {
			details[fmt.Sprintf("rooms.%d.name", i)] = "Room name is required and must be at most 100 characters."
		}
		if rm.MonthlyPrice <= 0 {
			details[fmt.Sprintf("rooms.%d.monthly_price", i)] = "Monthly price must be greater than 0."
		}
		capVal := rm.Capacity
		if capVal == 0 {
			capVal = 1
		}
		if capVal <= 0 {
			details[fmt.Sprintf("rooms.%d.capacity", i)] = "Capacity must be greater than 0."
		}
		rStatus := strings.TrimSpace(rm.Status)
		if rStatus == "" {
			rStatus = "ACTIVE"
		}
		if rStatus != "ACTIVE" && rStatus != "INACTIVE" && rStatus != "MAINTENANCE" {
			details[fmt.Sprintf("rooms.%d.status", i)] = "Room status must be ACTIVE, INACTIVE, or MAINTENANCE."
		}
		var rDesc *string
		if td := strings.TrimSpace(rm.Description); td != "" {
			rDesc = &td
		}

		rFiles := files.RoomImages[i]
		if len(rFiles) > MaxRoomPhotos {
			details[fmt.Sprintf("rooms.%d.images", i)] = fmt.Sprintf("At most %d photos are allowed per room.", MaxRoomPhotos)
		}
		rImages := make([]NewImageParams, 0, len(rFiles))
		for imgIdx, rf := range rFiles {
			if len(rf.Data) == 0 || len(rf.Data) > MaxPhotoSizeBytes {
				details[fmt.Sprintf("rooms.%d.images", i)] = "Each room photo must be non-empty and at most 5 MB."
				break
			}
			mimeType, ext, ok := detectSupportedImage(rf.Data)
			if !ok {
				details[fmt.Sprintf("rooms.%d.images", i)] = "Room photos must be JPEG, PNG, or WebP."
				break
			}
			imgID := uuid.New()
			path := fmt.Sprintf("rooms/%s/%s%s", roomID.String(), imgID.String(), ext)
			roomUploads[i] = append(roomUploads[i], preparedUpload{
				id:          imgID,
				storagePath: path,
				mimeType:    mimeType,
				data:        rf.Data,
				sortOrder:   imgIdx,
			})
			rImages = append(rImages, NewImageParams{
				ID:          imgID,
				StoragePath: path,
				SortOrder:   imgIdx,
			})
		}

		rooms = append(rooms, NewRoomParams{
			ID:           roomID,
			Name:         rName,
			Description:  rDesc,
			MonthlyPrice: rm.MonthlyPrice,
			Capacity:     capVal,
			Status:       rStatus,
			Images:       rImages,
		})
	}

	if len(details) > 0 {
		return NewPropertyParams{}, nil, nil, &ValidationError{Details: details}
	}

	return NewPropertyParams{
		ID:          propertyID,
		OwnerID:     ownerID,
		Name:        name,
		GenderType:  genderType,
		Description: descPtr,
		Address:     address,
		City:        city,
		Province:    province,
		Latitude:    req.Latitude,
		Longitude:   req.Longitude,
		Status:      status,
		FacilityIDs: facilityIDs,
		Images:      propImages,
		Rooms:       rooms,
	}, propUploads, roomUploads, nil
}

func detectSupportedImage(data []byte) (string, string, bool) {
	switch http.DetectContentType(data) {
	case "image/jpeg":
		return "image/jpeg", ".jpg", true
	case "image/png":
		return "image/png", ".png", true
	case "image/webp":
		return "image/webp", ".webp", true
	default:
		return "", "", false
	}
}

func normalizeGenderType(raw string) (string, bool) {
	gt := strings.ToUpper(strings.TrimSpace(raw))
	if gt == "" {
		return "CAMPUR", true
	}
	switch gt {
	case "CAMPUR", "PUTRA", "PUTRI":
		return gt, true
	default:
		return "", false
	}
}

func (s *service) toPropertyResponse(ctx context.Context, created *CreatedProperty) *PropertyResponse {
	genderType := created.GenderType
	if genderType == "" {
		genderType = "CAMPUR"
	}
	resp := &PropertyResponse{
		ID:                created.ID,
		OwnerID:           created.OwnerID,
		Name:              created.Name,
		GenderType:        genderType,
		Description:       created.Description,
		Address:           created.Address,
		City:              created.City,
		Province:          created.Province,
		Latitude:          created.Latitude,
		Longitude:         created.Longitude,
		Status:            created.Status,
		HasBookingHistory: created.HasBookingHistory,
		Facilities:        created.FacilityNames,
		Images:            s.signImageList(ctx, created.Images),
		Rooms:             make([]RoomResponse, 0, len(created.Rooms)),
		CreatedAt:         created.CreatedAt,
		UpdatedAt:         created.UpdatedAt,
	}

	for _, rm := range created.Rooms {
		resp.Rooms = append(resp.Rooms, RoomResponse{
			ID:           rm.ID,
			PropertyID:   rm.PropertyID,
			Name:         rm.Name,
			Description:  rm.Description,
			MonthlyPrice: rm.MonthlyPrice,
			Capacity:     rm.Capacity,
			Status:       rm.Status,
			Images:       s.signImageList(ctx, rm.Images),
			CreatedAt:    rm.CreatedAt,
			UpdatedAt:    rm.UpdatedAt,
		})
	}
	return resp
}

func (s *service) signImageList(ctx context.Context, imgs []CreatedImage) []ImageDTO {
	out := make([]ImageDTO, 0, len(imgs))
	for _, img := range imgs {
		dto := ImageDTO{
			ID:          img.ID,
			StoragePath: img.StoragePath,
			SortOrder:   img.SortOrder,
		}
		if s.storage != nil {
			if signed, err := s.storage.CreateSignedURL(ctx, s.bucket, img.StoragePath, s.signedTTL); err == nil {
				dto.URL = &signed
			}
		}
		out = append(out, dto)
	}
	return out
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

func (s *service) UpdateOwnerProperty(ctx context.Context, authUser middleware.AuthUser, propertyID uuid.UUID, req UpdatePropertyRequest, files UpdatePropertyFiles) (*PropertyResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}

	details := make(map[string]string)

	name := strings.TrimSpace(req.Name)
	if len(name) < 3 || utf8.RuneCountInString(name) > 120 {
		details["name"] = "Property name must be between 3 and 120 characters."
	}

	genderType, gtOK := normalizeGenderType(req.GenderType)
	if !gtOK {
		details["gender_type"] = "Gender type must be CAMPUR, PUTRA, or PUTRI."
	}

	address := strings.TrimSpace(req.Address)
	if len(address) < 5 || utf8.RuneCountInString(address) > 300 {
		details["address"] = "Address must be between 5 and 300 characters."
	}

	city := strings.TrimSpace(req.City)
	if len(city) < 2 || utf8.RuneCountInString(city) > 100 {
		details["city"] = "City is required."
	}

	province := strings.TrimSpace(req.Province)
	if len(province) < 2 || utf8.RuneCountInString(province) > 100 {
		details["province"] = "Province is required."
	}

	validateCoordinates(req.Latitude, req.Longitude, details)

	descTrimmed := strings.TrimSpace(req.Description)
	if utf8.RuneCountInString(descTrimmed) > 2000 {
		details["description"] = "Description must be at most 2000 characters."
	}
	var descPtr *string
	if descTrimmed != "" {
		descPtr = &descTrimmed
	}

	var statusPtr *string
	if req.Status != nil {
		st := strings.ToUpper(strings.TrimSpace(*req.Status))
		if st != "DRAFT" && st != "PUBLISHED" && st != "ARCHIVED" {
			details["status"] = "Status must be DRAFT, PUBLISHED, or ARCHIVED."
		} else {
			statusPtr = &st
		}
	}

	facilityIDs := make([]uuid.UUID, 0, len(req.FacilityIDs))
	seenFac := make(map[uuid.UUID]struct{}, len(req.FacilityIDs))
	for _, rawID := range req.FacilityIDs {
		parsed, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil {
			details["facility_ids"] = "All facility IDs must be valid UUIDs."
			break
		}
		if _, dup := seenFac[parsed]; !dup {
			seenFac[parsed] = struct{}{}
			facilityIDs = append(facilityIDs, parsed)
		}
	}

	removeImageIDs := make([]uuid.UUID, 0, len(req.RemoveImageIDs))
	seenRem := make(map[uuid.UUID]struct{}, len(req.RemoveImageIDs))
	for _, rawID := range req.RemoveImageIDs {
		parsed, err := uuid.Parse(strings.TrimSpace(rawID))
		if err != nil || parsed == uuid.Nil {
			details["remove_image_ids"] = "All remove_image_ids must be valid UUIDs."
			break
		}
		if _, dup := seenRem[parsed]; !dup {
			seenRem[parsed] = struct{}{}
			removeImageIDs = append(removeImageIDs, parsed)
		}
	}

	var coverUpload *preparedUpload
	var coverParam *NewImageParams
	if files.CoverImage != nil {
		if len(files.CoverImage.Data) == 0 || len(files.CoverImage.Data) > MaxPhotoSizeBytes {
			details["cover_image"] = "Cover photo must be non-empty and at most 5 MB."
		} else if mimeType, ext, ok := detectSupportedImage(files.CoverImage.Data); !ok {
			details["cover_image"] = "Cover photo must be JPEG, PNG, or WebP."
		} else {
			imgID := uuid.New()
			path := fmt.Sprintf("properties/%s/%s%s", propertyID.String(), imgID.String(), ext)
			coverUpload = &preparedUpload{
				id:          imgID,
				storagePath: path,
				mimeType:    mimeType,
				data:        files.CoverImage.Data,
				sortOrder:   0,
			}
			coverParam = &NewImageParams{
				ID:          imgID,
				StoragePath: path,
				SortOrder:   0,
			}
		}
	}

	if len(files.GalleryImages) > MaxPropertyPhotos {
		details["gallery_images"] = fmt.Sprintf("At most %d gallery photos can be added at once.", MaxPropertyPhotos)
	}
	galleryUploads := make([]preparedUpload, 0, len(files.GalleryImages))
	galleryParams := make([]NewImageParams, 0, len(files.GalleryImages))
	for i, gf := range files.GalleryImages {
		if len(gf.Data) == 0 || len(gf.Data) > MaxPhotoSizeBytes {
			details["gallery_images"] = "Each gallery photo must be non-empty and at most 5 MB."
			break
		}
		mimeType, ext, ok := detectSupportedImage(gf.Data)
		if !ok {
			details["gallery_images"] = "Gallery photos must be JPEG, PNG, or WebP."
			break
		}
		imgID := uuid.New()
		path := fmt.Sprintf("properties/%s/%s%s", propertyID.String(), imgID.String(), ext)
		galleryUploads = append(galleryUploads, preparedUpload{
			id:          imgID,
			storagePath: path,
			mimeType:    mimeType,
			data:        gf.Data,
			sortOrder:   i + 1,
		})
		galleryParams = append(galleryParams, NewImageParams{
			ID:          imgID,
			StoragePath: path,
			SortOrder:   i + 1,
		})
	}

	if len(details) > 0 {
		return nil, &ValidationError{Details: details}
	}

	hasUploads := coverUpload != nil || len(galleryUploads) > 0
	if hasUploads && s.storage == nil {
		return nil, storage.ErrNotConfigured
	}

	uploadedPaths := make([]string, 0, 1+len(galleryUploads))
	cleanupNewUploads := func() {
		for i := len(uploadedPaths) - 1; i >= 0; i-- {
			p := uploadedPaths[i]
			if delErr := s.storage.DeleteObject(ctx, s.bucket, p); delErr != nil && !errors.Is(delErr, storage.ErrObjectNotFound) {
				log.Printf("properties: failed to clean up new upload %q: %v", p, delErr)
			}
		}
	}

	if coverUpload != nil {
		if err := s.storage.UploadObject(ctx, s.bucket, coverUpload.storagePath, coverUpload.mimeType, coverUpload.data); err != nil {
			return nil, fmt.Errorf("uploading cover image: %w", err)
		}
		uploadedPaths = append(uploadedPaths, coverUpload.storagePath)
	}

	for _, gu := range galleryUploads {
		if err := s.storage.UploadObject(ctx, s.bucket, gu.storagePath, gu.mimeType, gu.data); err != nil {
			cleanupNewUploads()
			return nil, fmt.Errorf("uploading gallery image: %w", err)
		}
		uploadedPaths = append(uploadedPaths, gu.storagePath)
	}

	res, err := s.repo.UpdateOwnerProperty(ctx, UpdatePropertyParams{
		PropertyID:     propertyID,
		OwnerID:        authUser.UserID,
		Name:           name,
		GenderType:     genderType,
		Description:    descPtr,
		Address:        address,
		City:           city,
		Province:       province,
		Latitude:       req.Latitude,
		Longitude:      req.Longitude,
		Status:         statusPtr,
		FacilityIDs:    facilityIDs,
		CoverImage:     coverParam,
		GalleryImages:  galleryParams,
		RemoveImageIDs: removeImageIDs,
	})
	if err != nil {
		cleanupNewUploads()
		if errors.Is(err, ErrInvalidFacilityIDs) {
			return nil, &ValidationError{
				Details: map[string]string{
					"facility_ids": "One or more selected facilities do not exist.",
				},
			}
		}
		return nil, err
	}

	// Best-effort cleanup of replaced/removed storage objects after DB commit succeeds.
	if s.storage != nil {
		for _, oldKey := range res.ObsoleteImageKeys {
			if delErr := s.storage.DeleteObject(ctx, s.bucket, oldKey); delErr != nil && !errors.Is(delErr, storage.ErrObjectNotFound) {
				log.Printf("properties: failed to delete obsolete storage object %q: %v", oldKey, delErr)
			}
		}
	}

	return s.toPropertyResponse(ctx, res.Property), nil
}

func (s *service) ListOwnerProperties(ctx context.Context, authUser middleware.AuthUser, limit, offset int) (*PropertyListResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}
	limit, offset = normalizePagination(limit, offset)
	res, err := s.repo.ListOwnerProperties(ctx, authUser.UserID, ListPropertiesParams{
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, err
	}
	return s.toPropertyListResponse(ctx, res, limit, offset), nil
}

func (s *service) ListPublishedProperties(ctx context.Context, limit, offset int) (*PropertyListResponse, error) {
	limit, offset = normalizePagination(limit, offset)
	res, err := s.repo.ListPublishedProperties(ctx, ListPropertiesParams{
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, err
	}
	return s.toPropertyListResponse(ctx, res, limit, offset), nil
}

func (s *service) GetOwnerProperty(ctx context.Context, authUser middleware.AuthUser, propertyID uuid.UUID) (*PropertyResponse, error) {
	if authUser.UserID == uuid.Nil {
		return nil, errors.New("authenticated user_id is missing")
	}
	prop, err := s.repo.GetOwnerPropertyByID(ctx, propertyID, authUser.UserID)
	if err != nil {
		return nil, err
	}
	return s.toPropertyResponse(ctx, prop), nil
}

func (s *service) GetPropertyByID(ctx context.Context, authUser middleware.AuthUser, propertyID uuid.UUID) (*PropertyResponse, error) {
	if authUser.Role == middleware.RoleOwner {
		return s.GetOwnerProperty(ctx, authUser, propertyID)
	}
	prop, err := s.repo.GetPublishedPropertyByID(ctx, propertyID)
	if err != nil {
		return nil, err
	}
	return s.toPropertyResponse(ctx, prop), nil
}

func (s *service) DeleteOwnerProperty(ctx context.Context, authUser middleware.AuthUser, propertyID uuid.UUID) error {
	if authUser.UserID == uuid.Nil {
		return errors.New("authenticated user_id is missing")
	}
	if propertyID == uuid.Nil {
		return ErrPropertyNotFound
	}

	obsoleteKeys, err := s.repo.DeleteOwnerProperty(ctx, propertyID, authUser.UserID)
	if err != nil {
		return err
	}

	if s.storage != nil {
		for _, oldKey := range obsoleteKeys {
			if delErr := s.storage.DeleteObject(ctx, s.bucket, oldKey); delErr != nil && !errors.Is(delErr, storage.ErrObjectNotFound) {
				log.Printf("properties: failed to delete storage object %q after property deletion: %v", oldKey, delErr)
			}
		}
	}

	return nil
}

func (s *service) toPropertyListResponse(ctx context.Context, res *ListPropertiesResult, limit, offset int) *PropertyListResponse {
	items := make([]PropertyResponse, 0, len(res.Items))
	for i := range res.Items {
		items = append(items, *s.toPropertyResponse(ctx, &res.Items[i]))
	}
	return &PropertyListResponse{
		Items:  items,
		Total:  res.Total,
		Limit:  limit,
		Offset: offset,
	}
}

func validateCoordinates(lat, lng *float64, details map[string]string) {
	if (lat == nil) != (lng == nil) {
		if lat == nil {
			details["latitude"] = "Latitude and longitude must be provided together."
		} else {
			details["longitude"] = "Latitude and longitude must be provided together."
		}
		return
	}
	if lat == nil && lng == nil {
		return
	}
	if math.IsNaN(*lat) || math.IsInf(*lat, 0) || *lat < -90 || *lat > 90 {
		details["latitude"] = "Latitude must be a finite number between -90 and 90."
	}
	if math.IsNaN(*lng) || math.IsInf(*lng, 0) || *lng < -180 || *lng > 180 {
		details["longitude"] = "Longitude must be a finite number between -180 and 180."
	}
}
