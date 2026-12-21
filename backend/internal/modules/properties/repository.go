package properties

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const dbQueryTimeout = 10 * time.Second

// ErrInvalidFacilityIDs indicates one or more supplied facility IDs do not exist in public.facilities.
var ErrInvalidFacilityIDs = errors.New("one or more facility_ids do not exist")

// ErrPropertyNotFound indicates the requested property does not exist or is not accessible to the caller.
var ErrPropertyNotFound = errors.New("property not found")

// ErrPropertyHasBookingHistory indicates the property has active or historical bookings and cannot be deleted.
var ErrPropertyHasBookingHistory = errors.New("property has booking history and cannot be deleted")

// ErrPropertyHasReports indicates the property is referenced by property reports and cannot be deleted.
var ErrPropertyHasReports = errors.New("property has reports and cannot be deleted")

// ListPropertiesParams defines pagination parameters for property list queries.
type ListPropertiesParams struct {
	Limit  int
	Offset int
}

// ListPropertiesResult holds a paginated slice of properties and the total matching row count.
type ListPropertiesResult struct {
	Items []CreatedProperty
	Total int
}

// NewPropertyParams holds validated data to insert atomically in a single PostgreSQL transaction.
type NewPropertyParams struct {
	ID          uuid.UUID
	OwnerID     uuid.UUID
	Name        string
	GenderType  string
	Description *string
	Address     string
	City        string
	Province    string
	Latitude    *float64
	Longitude   *float64
	Status      string
	FacilityIDs []uuid.UUID
	Images      []NewImageParams
	Rooms       []NewRoomParams
}

// NewRoomParams holds validated room data for transactional insertion.
type NewRoomParams struct {
	ID           uuid.UUID
	Name         string
	Description  *string
	MonthlyPrice int64
	Capacity     int
	Status       string
	Images       []NewImageParams
}

// NewImageParams holds validated storage image metadata for transactional insertion.
type NewImageParams struct {
	ID          uuid.UUID
	StoragePath string
	SortOrder   int
}

// CreatedProperty is the authoritative database representation returned after commit.
type CreatedProperty struct {
	ID                uuid.UUID
	OwnerID           uuid.UUID
	Name              string
	GenderType        string
	Description       *string
	Address           string
	City              string
	Province          string
	Latitude          *float64
	Longitude         *float64
	Status            string
	HasBookingHistory bool
	FacilityNames     []string
	Images            []CreatedImage
	Rooms             []CreatedRoom
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// CreatedRoom represents a committed row from public.rooms.
type CreatedRoom struct {
	ID           uuid.UUID
	PropertyID   uuid.UUID
	Name         string
	Description  *string
	MonthlyPrice int64
	Capacity     int
	Status       string
	Images       []CreatedImage
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// CreatedImage represents a committed row from public.property_images or public.room_images.
type CreatedImage struct {
	ID          uuid.UUID
	StoragePath string
	SortOrder   int
}

// UpdatePropertyParams holds validated fields for updating an owner's property.
type UpdatePropertyParams struct {
	PropertyID     uuid.UUID
	OwnerID        uuid.UUID
	Name           string
	GenderType     string
	Description    *string
	Address        string
	City           string
	Province       string
	Latitude       *float64
	Longitude      *float64
	Status         *string
	FacilityIDs    []uuid.UUID
	CoverImage     *NewImageParams
	GalleryImages  []NewImageParams
	RemoveImageIDs []uuid.UUID
}

// UpdateOwnerPropertyResult returns the updated property and storage keys that are no longer referenced.
type UpdateOwnerPropertyResult struct {
	Property          *CreatedProperty
	ObsoleteImageKeys []string
}

// Repository defines transactional persistence operations for properties and rooms.
type Repository interface {
	CreatePropertyWithRooms(ctx context.Context, params NewPropertyParams) (*CreatedProperty, error)
	UpdateOwnerProperty(ctx context.Context, params UpdatePropertyParams) (*UpdateOwnerPropertyResult, error)
	ListOwnerProperties(ctx context.Context, ownerID uuid.UUID, params ListPropertiesParams) (*ListPropertiesResult, error)
	ListPublishedProperties(ctx context.Context, params ListPropertiesParams) (*ListPropertiesResult, error)
	GetOwnerPropertyByID(ctx context.Context, propertyID uuid.UUID, ownerID uuid.UUID) (*CreatedProperty, error)
	GetPublishedPropertyByID(ctx context.Context, propertyID uuid.UUID) (*CreatedProperty, error)
	DeleteOwnerProperty(ctx context.Context, propertyID uuid.UUID, ownerID uuid.UUID) ([]string, error)
}

type postgresRepository struct {
	pool *pgxpool.Pool
}

// NewRepository creates a PostgreSQL-backed properties Repository.
func NewRepository(pool *pgxpool.Pool) Repository {
	return &postgresRepository{pool: pool}
}

func (r *postgresRepository) CreatePropertyWithRooms(ctx context.Context, params NewPropertyParams) (*CreatedProperty, error) {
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

	facilityNames, err := validateAndFetchFacilityNames(txCtx, tx, params.FacilityIDs)
	if err != nil {
		return nil, err
	}

	const insertPropertyQuery = `
		INSERT INTO public.properties (id, owner_id, name, gender_type, description, address, city, province, latitude, longitude, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id, owner_id, name, gender_type, description, address, city, province, latitude, longitude, status, has_booking_history, created_at, updated_at
	`
	var created CreatedProperty
	err = tx.QueryRow(
		txCtx,
		insertPropertyQuery,
		params.ID,
		params.OwnerID,
		params.Name,
		params.GenderType,
		params.Description,
		params.Address,
		params.City,
		params.Province,
		params.Latitude,
		params.Longitude,
		params.Status,
	).Scan(
		&created.ID,
		&created.OwnerID,
		&created.Name,
		&created.GenderType,
		&created.Description,
		&created.Address,
		&created.City,
		&created.Province,
		&created.Latitude,
		&created.Longitude,
		&created.Status,
		&created.HasBookingHistory,
		&created.CreatedAt,
		&created.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	created.FacilityNames = facilityNames

	const insertFacilityQuery = `
		INSERT INTO public.property_facilities (property_id, facility_id)
		VALUES ($1, $2)
	`
	for _, fid := range params.FacilityIDs {
		if _, err := tx.Exec(txCtx, insertFacilityQuery, created.ID, fid); err != nil {
			return nil, err
		}
	}

	const insertPropImageQuery = `
		INSERT INTO public.property_images (id, property_id, storage_path, sort_order)
		VALUES ($1, $2, $3, $4)
	`
	created.Images = make([]CreatedImage, 0, len(params.Images))
	for _, img := range params.Images {
		if _, err := tx.Exec(txCtx, insertPropImageQuery, img.ID, created.ID, img.StoragePath, img.SortOrder); err != nil {
			return nil, err
		}
		created.Images = append(created.Images, CreatedImage{
			ID:          img.ID,
			StoragePath: img.StoragePath,
			SortOrder:   img.SortOrder,
		})
	}

	const insertRoomQuery = `
		INSERT INTO public.rooms (id, property_id, name, description, monthly_price, capacity, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, property_id, name, description, monthly_price, capacity, status, created_at, updated_at
	`
	const insertRoomImageQuery = `
		INSERT INTO public.room_images (id, room_id, storage_path, sort_order)
		VALUES ($1, $2, $3, $4)
	`
	created.Rooms = make([]CreatedRoom, 0, len(params.Rooms))
	for _, room := range params.Rooms {
		var cr CreatedRoom
		err := tx.QueryRow(
			txCtx,
			insertRoomQuery,
			room.ID,
			created.ID,
			room.Name,
			room.Description,
			room.MonthlyPrice,
			room.Capacity,
			room.Status,
		).Scan(
			&cr.ID,
			&cr.PropertyID,
			&cr.Name,
			&cr.Description,
			&cr.MonthlyPrice,
			&cr.Capacity,
			&cr.Status,
			&cr.CreatedAt,
			&cr.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}

		cr.Images = make([]CreatedImage, 0, len(room.Images))
		for _, img := range room.Images {
			if _, err := tx.Exec(txCtx, insertRoomImageQuery, img.ID, cr.ID, img.StoragePath, img.SortOrder); err != nil {
				return nil, err
			}
			cr.Images = append(cr.Images, CreatedImage{
				ID:          img.ID,
				StoragePath: img.StoragePath,
				SortOrder:   img.SortOrder,
			})
		}

		created.Rooms = append(created.Rooms, cr)
	}

	if err := tx.Commit(txCtx); err != nil {
		return nil, err
	}

	return &created, nil
}

func (r *postgresRepository) UpdateOwnerProperty(ctx context.Context, params UpdatePropertyParams) (*UpdateOwnerPropertyResult, error) {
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

	facilityNames, err := validateAndFetchFacilityNames(txCtx, tx, params.FacilityIDs)
	if err != nil {
		return nil, err
	}

	const updateQuery = `
		UPDATE public.properties
		SET name = $3,
			gender_type = $4,
			description = $5,
			address = $6,
			city = $7,
			province = $8,
			latitude = $9,
			longitude = $10,
			status = COALESCE($11, status),
			updated_at = now()
		WHERE id = $1 AND owner_id = $2
		RETURNING id, owner_id, name, gender_type, description, address, city, province, latitude, longitude, status, has_booking_history, created_at, updated_at
	`
	var updated CreatedProperty
	err = tx.QueryRow(
		txCtx,
		updateQuery,
		params.PropertyID,
		params.OwnerID,
		params.Name,
		params.GenderType,
		params.Description,
		params.Address,
		params.City,
		params.Province,
		params.Latitude,
		params.Longitude,
		params.Status,
	).Scan(
		&updated.ID,
		&updated.OwnerID,
		&updated.Name,
		&updated.GenderType,
		&updated.Description,
		&updated.Address,
		&updated.City,
		&updated.Province,
		&updated.Latitude,
		&updated.Longitude,
		&updated.Status,
		&updated.HasBookingHistory,
		&updated.CreatedAt,
		&updated.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPropertyNotFound
		}
		return nil, err
	}

	if _, err := tx.Exec(txCtx, `DELETE FROM public.property_facilities WHERE property_id = $1`, updated.ID); err != nil {
		return nil, err
	}
	const insertFacilityQuery = `
		INSERT INTO public.property_facilities (property_id, facility_id)
		VALUES ($1, $2)
	`
	for _, fid := range params.FacilityIDs {
		if _, err := tx.Exec(txCtx, insertFacilityQuery, updated.ID, fid); err != nil {
			return nil, err
		}
	}

	obsoleteCandidates := make([]string, 0)

	if len(params.RemoveImageIDs) > 0 {
		const deleteImagesQuery = `
			DELETE FROM public.property_images
			WHERE property_id = $1
			  AND id = ANY($2::uuid[])
			  AND id <> COALESCE((
				SELECT id
				FROM public.property_images
				WHERE property_id = $1
				ORDER BY sort_order ASC, created_at ASC
				LIMIT 1
			  ), '00000000-0000-0000-0000-000000000000'::uuid)
			RETURNING storage_path
		`
		delRows, delErr := tx.Query(txCtx, deleteImagesQuery, updated.ID, facilityIDStrings(params.RemoveImageIDs))
		if delErr != nil {
			return nil, delErr
		}
		for delRows.Next() {
			var p string
			if scanErr := delRows.Scan(&p); scanErr != nil {
				delRows.Close()
				return nil, scanErr
			}
			obsoleteCandidates = append(obsoleteCandidates, p)
		}
		if rowsErr := delRows.Err(); rowsErr != nil {
			delRows.Close()
			return nil, rowsErr
		}
		delRows.Close()
	}

	if params.CoverImage != nil {
		var existingCoverID uuid.UUID
		var existingCoverPath string
		const findCoverQuery = `
			SELECT id, storage_path
			FROM public.property_images
			WHERE property_id = $1
			ORDER BY sort_order ASC, created_at ASC
			LIMIT 1
		`
		coverErr := tx.QueryRow(txCtx, findCoverQuery, updated.ID).Scan(&existingCoverID, &existingCoverPath)
		if coverErr != nil && !errors.Is(coverErr, pgx.ErrNoRows) {
			return nil, coverErr
		}
		if coverErr == nil {
			const replaceCoverQuery = `
				UPDATE public.property_images
				SET storage_path = $1
				WHERE id = $2
			`
			if _, err := tx.Exec(txCtx, replaceCoverQuery, params.CoverImage.StoragePath, existingCoverID); err != nil {
				return nil, err
			}
			if existingCoverPath != params.CoverImage.StoragePath {
				obsoleteCandidates = append(obsoleteCandidates, existingCoverPath)
			}
		} else {
			const insertCoverQuery = `
				INSERT INTO public.property_images (id, property_id, storage_path, sort_order)
				VALUES ($1, $2, $3, 0)
			`
			if _, err := tx.Exec(txCtx, insertCoverQuery, params.CoverImage.ID, updated.ID, params.CoverImage.StoragePath); err != nil {
				return nil, err
			}
		}
	}

	if len(params.GalleryImages) > 0 {
		var maxSort int
		if err := tx.QueryRow(txCtx, `SELECT COALESCE(MAX(sort_order), 0) FROM public.property_images WHERE property_id = $1`, updated.ID).Scan(&maxSort); err != nil {
			return nil, err
		}
		const insertGalleryQuery = `
			INSERT INTO public.property_images (id, property_id, storage_path, sort_order)
			VALUES ($1, $2, $3, $4)
		`
		for i, img := range params.GalleryImages {
			if _, err := tx.Exec(txCtx, insertGalleryQuery, img.ID, updated.ID, img.StoragePath, maxSort+1+i); err != nil {
				return nil, err
			}
		}
	}

	obsoleteKeys := make([]string, 0, len(obsoleteCandidates))
	seenObsolete := make(map[string]struct{}, len(obsoleteCandidates))
	for _, candidate := range obsoleteCandidates {
		if candidate == "" {
			continue
		}
		if _, dup := seenObsolete[candidate]; dup {
			continue
		}
		seenObsolete[candidate] = struct{}{}

		var refCount int
		if err := tx.QueryRow(
			txCtx,
			`SELECT (
				(SELECT COUNT(*) FROM public.property_images WHERE storage_path = $1) +
				(SELECT COUNT(*) FROM public.room_images WHERE storage_path = $1)
			)`,
			candidate,
		).Scan(&refCount); err != nil {
			return nil, err
		}
		if refCount == 0 {
			obsoleteKeys = append(obsoleteKeys, candidate)
		}
	}

	if err := tx.Commit(txCtx); err != nil {
		return nil, err
	}

	items := []CreatedProperty{updated}
	if err := r.hydrateProperties(txCtx, items); err != nil {
		return nil, err
	}
	items[0].FacilityNames = facilityNames
	return &UpdateOwnerPropertyResult{
		Property:          &items[0],
		ObsoleteImageKeys: obsoleteKeys,
	}, nil
}

func validateAndFetchFacilityNames(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) ([]string, error) {
	facilityNames := make([]string, 0, len(ids))
	if len(ids) == 0 {
		return facilityNames, nil
	}

	const checkFacilitiesQuery = `
		SELECT id, name
		FROM public.facilities
		WHERE id = ANY($1::uuid[])
		ORDER BY name ASC
	`
	rows, err := tx.Query(ctx, checkFacilitiesQuery, facilityIDStrings(ids))
	if err != nil {
		return nil, err
	}
	foundIDs := make(map[uuid.UUID]string, len(ids))
	for rows.Next() {
		var fid uuid.UUID
		var fname string
		if scanErr := rows.Scan(&fid, &fname); scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		foundIDs[fid] = fname
		facilityNames = append(facilityNames, fname)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		rows.Close()
		return nil, rowsErr
	}
	rows.Close()

	if len(foundIDs) != len(ids) {
		return nil, ErrInvalidFacilityIDs
	}
	return facilityNames, nil
}

func (r *postgresRepository) ListOwnerProperties(ctx context.Context, ownerID uuid.UUID, params ListPropertiesParams) (*ListPropertiesResult, error) {
	const countQuery = `SELECT COUNT(*) FROM public.properties WHERE owner_id = $1`
	const listQuery = `
		SELECT id, owner_id, name, gender_type, description, address, city, province, latitude, longitude, status, has_booking_history, created_at, updated_at
		FROM public.properties
		WHERE owner_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`
	return r.listPropertiesWithQuery(ctx, countQuery, []any{ownerID}, listQuery, []any{ownerID, params.Limit, params.Offset})
}

func (r *postgresRepository) ListPublishedProperties(ctx context.Context, params ListPropertiesParams) (*ListPropertiesResult, error) {
	const countQuery = `SELECT COUNT(*) FROM public.properties WHERE status = 'PUBLISHED'`
	const listQuery = `
		SELECT id, owner_id, name, gender_type, description, address, city, province, latitude, longitude, status, has_booking_history, created_at, updated_at
		FROM public.properties
		WHERE status = 'PUBLISHED'
		ORDER BY created_at DESC
		LIMIT $1 OFFSET $2
	`
	return r.listPropertiesWithQuery(ctx, countQuery, nil, listQuery, []any{params.Limit, params.Offset})
}

func (r *postgresRepository) GetOwnerPropertyByID(ctx context.Context, propertyID uuid.UUID, ownerID uuid.UUID) (*CreatedProperty, error) {
	const query = `
		SELECT id, owner_id, name, gender_type, description, address, city, province, latitude, longitude, status, has_booking_history, created_at, updated_at
		FROM public.properties
		WHERE id = $1 AND owner_id = $2
	`
	return r.getPropertyWithQuery(ctx, query, propertyID, ownerID)
}

func (r *postgresRepository) GetPublishedPropertyByID(ctx context.Context, propertyID uuid.UUID) (*CreatedProperty, error) {
	const query = `
		SELECT id, owner_id, name, gender_type, description, address, city, province, latitude, longitude, status, has_booking_history, created_at, updated_at
		FROM public.properties
		WHERE id = $1 AND status = 'PUBLISHED'
	`
	return r.getPropertyWithQuery(ctx, query, propertyID)
}

func (r *postgresRepository) getPropertyWithQuery(ctx context.Context, query string, args ...any) (*CreatedProperty, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	qCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	var p CreatedProperty
	err := r.pool.QueryRow(qCtx, query, args...).Scan(
		&p.ID,
		&p.OwnerID,
		&p.Name,
		&p.GenderType,
		&p.Description,
		&p.Address,
		&p.City,
		&p.Province,
		&p.Latitude,
		&p.Longitude,
		&p.Status,
		&p.HasBookingHistory,
		&p.CreatedAt,
		&p.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPropertyNotFound
		}
		return nil, err
	}

	items := []CreatedProperty{p}
	if err := r.hydrateProperties(qCtx, items); err != nil {
		return nil, err
	}
	return &items[0], nil
}

func (r *postgresRepository) listPropertiesWithQuery(
	ctx context.Context,
	countQuery string,
	countArgs []any,
	listQuery string,
	listArgs []any,
) (*ListPropertiesResult, error) {
	if r.pool == nil {
		return nil, errors.New("database pool is not initialized")
	}

	qCtx, cancel := context.WithTimeout(ctx, dbQueryTimeout)
	defer cancel()

	var total int
	if err := r.pool.QueryRow(qCtx, countQuery, countArgs...).Scan(&total); err != nil {
		return nil, err
	}

	rows, err := r.pool.Query(qCtx, listQuery, listArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]CreatedProperty, 0)
	for rows.Next() {
		var p CreatedProperty
		if scanErr := rows.Scan(
			&p.ID,
			&p.OwnerID,
			&p.Name,
			&p.GenderType,
			&p.Description,
			&p.Address,
			&p.City,
			&p.Province,
			&p.Latitude,
			&p.Longitude,
			&p.Status,
			&p.HasBookingHistory,
			&p.CreatedAt,
			&p.UpdatedAt,
		); scanErr != nil {
			return nil, scanErr
		}
		items = append(items, p)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}

	if err := r.hydrateProperties(qCtx, items); err != nil {
		return nil, err
	}

	return &ListPropertiesResult{
		Items: items,
		Total: total,
	}, nil
}

func (r *postgresRepository) hydrateProperties(ctx context.Context, items []CreatedProperty) error {
	if len(items) == 0 {
		return nil
	}

	propIdx := make(map[uuid.UUID]int, len(items))
	propIDs := make([]string, len(items))
	for i := range items {
		items[i].FacilityNames = make([]string, 0)
		items[i].Images = make([]CreatedImage, 0)
		items[i].Rooms = make([]CreatedRoom, 0)
		propIdx[items[i].ID] = i
		propIDs[i] = items[i].ID.String()
	}

	const facilitiesQuery = `
		SELECT pf.property_id, f.name
		FROM public.property_facilities pf
		JOIN public.facilities f ON f.id = pf.facility_id
		WHERE pf.property_id = ANY($1::uuid[])
		ORDER BY f.name ASC
	`
	facRows, err := r.pool.Query(ctx, facilitiesQuery, propIDs)
	if err != nil {
		return err
	}
	for facRows.Next() {
		var pid uuid.UUID
		var fname string
		if scanErr := facRows.Scan(&pid, &fname); scanErr != nil {
			facRows.Close()
			return scanErr
		}
		if idx, ok := propIdx[pid]; ok {
			items[idx].FacilityNames = append(items[idx].FacilityNames, fname)
		}
	}
	if rowsErr := facRows.Err(); rowsErr != nil {
		facRows.Close()
		return rowsErr
	}
	facRows.Close()

	const propImagesQuery = `
		SELECT id, property_id, storage_path, sort_order
		FROM public.property_images
		WHERE property_id = ANY($1::uuid[])
		ORDER BY sort_order ASC, created_at ASC
	`
	imgRows, err := r.pool.Query(ctx, propImagesQuery, propIDs)
	if err != nil {
		return err
	}
	for imgRows.Next() {
		var img CreatedImage
		var pid uuid.UUID
		if scanErr := imgRows.Scan(&img.ID, &pid, &img.StoragePath, &img.SortOrder); scanErr != nil {
			imgRows.Close()
			return scanErr
		}
		if idx, ok := propIdx[pid]; ok {
			items[idx].Images = append(items[idx].Images, img)
		}
	}
	if rowsErr := imgRows.Err(); rowsErr != nil {
		imgRows.Close()
		return rowsErr
	}
	imgRows.Close()

	const roomsQuery = `
		SELECT id, property_id, name, description, monthly_price, capacity, status, created_at, updated_at
		FROM public.rooms
		WHERE property_id = ANY($1::uuid[])
		ORDER BY created_at ASC
	`
	roomRows, err := r.pool.Query(ctx, roomsQuery, propIDs)
	if err != nil {
		return err
	}
	type roomLoc struct {
		propIdx int
		roomIdx int
	}
	roomIdxMap := make(map[uuid.UUID]roomLoc)
	roomIDs := make([]string, 0)
	for roomRows.Next() {
		var rm CreatedRoom
		if scanErr := roomRows.Scan(
			&rm.ID,
			&rm.PropertyID,
			&rm.Name,
			&rm.Description,
			&rm.MonthlyPrice,
			&rm.Capacity,
			&rm.Status,
			&rm.CreatedAt,
			&rm.UpdatedAt,
		); scanErr != nil {
			roomRows.Close()
			return scanErr
		}
		rm.Images = make([]CreatedImage, 0)
		if pIdx, ok := propIdx[rm.PropertyID]; ok {
			rIdx := len(items[pIdx].Rooms)
			items[pIdx].Rooms = append(items[pIdx].Rooms, rm)
			roomIdxMap[rm.ID] = roomLoc{propIdx: pIdx, roomIdx: rIdx}
			roomIDs = append(roomIDs, rm.ID.String())
		}
	}
	if rowsErr := roomRows.Err(); rowsErr != nil {
		roomRows.Close()
		return rowsErr
	}
	roomRows.Close()

	if len(roomIDs) > 0 {
		const roomImagesQuery = `
			SELECT id, room_id, storage_path, sort_order
			FROM public.room_images
			WHERE room_id = ANY($1::uuid[])
			ORDER BY sort_order ASC, created_at ASC
		`
		rImgRows, err := r.pool.Query(ctx, roomImagesQuery, roomIDs)
		if err != nil {
			return err
		}
		for rImgRows.Next() {
			var img CreatedImage
			var rid uuid.UUID
			if scanErr := rImgRows.Scan(&img.ID, &rid, &img.StoragePath, &img.SortOrder); scanErr != nil {
				rImgRows.Close()
				return scanErr
			}
			if loc, ok := roomIdxMap[rid]; ok {
				items[loc.propIdx].Rooms[loc.roomIdx].Images = append(items[loc.propIdx].Rooms[loc.roomIdx].Images, img)
			}
		}
		if rowsErr := rImgRows.Err(); rowsErr != nil {
			rImgRows.Close()
			return rowsErr
		}
		rImgRows.Close()
	}

	return nil
}

func (r *postgresRepository) DeleteOwnerProperty(ctx context.Context, propertyID uuid.UUID, ownerID uuid.UUID) ([]string, error) {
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

	var hasBookingHistory bool
	const lockQuery = `
		SELECT has_booking_history
		FROM public.properties
		WHERE id = $1 AND owner_id = $2
		FOR UPDATE
	`
	if err := tx.QueryRow(txCtx, lockQuery, propertyID, ownerID).Scan(&hasBookingHistory); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPropertyNotFound
		}
		return nil, err
	}

	if hasBookingHistory {
		return nil, ErrPropertyHasBookingHistory
	}

	var hasBookings bool
	const bookingCheckQuery = `
		SELECT EXISTS (
			SELECT 1
			FROM public.bookings b
			JOIN public.rooms r ON r.id = b.room_id
			WHERE r.property_id = $1
		)
	`
	if err := tx.QueryRow(txCtx, bookingCheckQuery, propertyID).Scan(&hasBookings); err != nil {
		return nil, err
	}
	if hasBookings {
		return nil, ErrPropertyHasBookingHistory
	}

	var hasReports bool
	const reportCheckQuery = `
		SELECT EXISTS (
			SELECT 1
			FROM public.property_reports
			WHERE property_id = $1
		)
	`
	if err := tx.QueryRow(txCtx, reportCheckQuery, propertyID).Scan(&hasReports); err != nil {
		return nil, err
	}
	if hasReports {
		return nil, ErrPropertyHasReports
	}

	candidates := make([]string, 0)
	const collectImagesQuery = `
		SELECT storage_path FROM public.property_images WHERE property_id = $1
		UNION
		SELECT ri.storage_path
		FROM public.room_images ri
		JOIN public.rooms r ON r.id = ri.room_id
		WHERE r.property_id = $1
	`
	imgRows, err := tx.Query(txCtx, collectImagesQuery, propertyID)
	if err != nil {
		return nil, err
	}
	for imgRows.Next() {
		var p string
		if scanErr := imgRows.Scan(&p); scanErr != nil {
			imgRows.Close()
			return nil, scanErr
		}
		candidates = append(candidates, p)
	}
	if rowsErr := imgRows.Err(); rowsErr != nil {
		imgRows.Close()
		return nil, rowsErr
	}
	imgRows.Close()

	tag, err := tx.Exec(txCtx, `DELETE FROM public.properties WHERE id = $1 AND owner_id = $2`, propertyID, ownerID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrPropertyNotFound
	}

	obsoleteKeys := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		var refCount int
		if err := tx.QueryRow(
			txCtx,
			`SELECT (
				(SELECT COUNT(*) FROM public.property_images WHERE storage_path = $1) +
				(SELECT COUNT(*) FROM public.room_images WHERE storage_path = $1)
			)`,
			candidate,
		).Scan(&refCount); err != nil {
			return nil, err
		}
		if refCount == 0 {
			obsoleteKeys = append(obsoleteKeys, candidate)
		}
	}

	if err := tx.Commit(txCtx); err != nil {
		return nil, err
	}

	return obsoleteKeys, nil
}

func facilityIDStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}
