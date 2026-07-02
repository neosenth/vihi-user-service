package repository

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// StaffProviderRow pairs a provider profile with the owning user's display
// fields, for the staff provider-moderation console (a single JOIN read).
type StaffProviderRow struct {
	Profile     *models.ProviderProfile
	DisplayName string
	AvatarURL   string
}

// ProviderProfileRepository persists provider storefront profiles.
type ProviderProfileRepository interface {
	Upsert(ctx context.Context, profile *models.ProviderProfile) (*models.ProviderProfile, error)
	GetByUserID(ctx context.Context, userID uuid.UUID) (*models.ProviderProfile, error)
	GetByUserIDs(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]*models.ProviderProfile, error)
	SetAcceptingBookings(ctx context.Context, userID uuid.UUID, accepting bool) (*models.ProviderProfile, error)
	UpdateStatus(ctx context.Context, userID uuid.UUID, status, reason string) (*models.ProviderProfile, error)
	// SubmitForReview transitions a profile to PENDING_REVIEW (the gated submit /
	// resubmit). Clears any stale rejection reason; refuses BLOCKED profiles.
	SubmitForReview(ctx context.Context, userID uuid.UUID) (*models.ProviderProfile, error)
	// RejectApplication sets status REJECTED, records the reason, and increments
	// rejection_count (the moderation reject action).
	RejectApplication(ctx context.Context, userID uuid.UUID, reason string) (*models.ProviderProfile, error)
	DeleteByUserID(ctx context.Context, userID uuid.UUID) error
	// ListForStaff returns provider profiles (joined with the owning user for
	// display_name/avatar_url) for the moderation console, with an optional
	// case-insensitive match on display_name/headline and an optional status
	// filter, plus the total count for pagination.
	ListForStaff(ctx context.Context, query, statusFilter string, limit, offset int) ([]StaffProviderRow, int64, error)
	// GetForStaff returns one provider profile joined with the owning user's
	// display fields.
	GetForStaff(ctx context.Context, userID uuid.UUID) (*StaffProviderRow, error)
}

// ServicePackageRepository persists provider service packages.
// ProviderOfferRow pairs a LIVE provider's profile with the active service
// package they offer for a requested subcategory.
type ProviderOfferRow struct {
	Profile *models.ProviderProfile
	Package *models.ServicePackage
}

// NearbyProviderRow is a LIVE provider (accepting or soft-paused) plus the
// distinct titles + subcategory ids of their active packages — for the
// service-agnostic "Top pros near you" home rail.
type NearbyProviderRow struct {
	Profile        *models.ProviderProfile
	ServiceTitles  []string
	SubcategoryIDs []string
}

type ServicePackageRepository interface {
	Upsert(ctx context.Context, pkg *models.ServicePackage) (*models.ServicePackage, error)
	ListByProvider(ctx context.Context, providerID uuid.UUID) ([]*models.ServicePackage, error)
	// ListProvidersForSubcategory returns LIVE providers with an active package
	// for the subcategory (accepting first, then cheapest; capLimit rows max).
	// Soft-paused (non-accepting) pros stay listed — booking is blocked
	// downstream by booking-service.
	ListProvidersForSubcategory(ctx context.Context, subcategoryID string, capLimit int) ([]ProviderOfferRow, error)
	// ListLiveProvidersWithServices returns LIVE providers (accepting first,
	// then most-completed) who have at least one active package, each with
	// their distinct active package titles + subcategory ids (capLimit max).
	ListLiveProvidersWithServices(ctx context.Context, capLimit int) ([]NearbyProviderRow, error)
	Delete(ctx context.Context, providerID, packageID uuid.UUID) error
	DeleteByProvider(ctx context.Context, providerID uuid.UUID) error
}

// ServedAreaRepository reads backend-controlled serviceability coverage areas.
type ServedAreaRepository interface {
	ListActive(ctx context.Context) ([]*models.ServedArea, error)
	// ListAll returns every served area (active + inactive) for the admin CMS.
	ListAll(ctx context.Context) ([]*models.ServedArea, error)
	// Upsert creates (empty id) or updates a served area; returns the saved row.
	Upsert(ctx context.Context, area *models.ServedArea) (*models.ServedArea, error)
	// Deactivate flips active=false and returns the updated row.
	Deactivate(ctx context.Context, id uuid.UUID) (*models.ServedArea, error)
}

// SavedProviderRepository persists a client's saved providers.
type SavedProviderRepository interface {
	Save(ctx context.Context, userID, providerID uuid.UUID) error
	Unsave(ctx context.Context, userID, providerID uuid.UUID) error
	List(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.SavedProvider, error)
	Count(ctx context.Context, userID uuid.UUID) (int64, error)
	DeleteAllForUser(ctx context.Context, userID uuid.UUID) error
}

// ClientAddressRepository persists client addresses.
type ClientAddressRepository interface {
	Upsert(ctx context.Context, address *models.ClientAddress) (*models.ClientAddress, error)
	ListByUser(ctx context.Context, userID uuid.UUID) ([]*models.ClientAddress, error)
	GetByIDForUser(ctx context.Context, userID, addressID uuid.UUID) (*models.ClientAddress, error)
	Delete(ctx context.Context, userID, addressID uuid.UUID) error
	DeleteByUser(ctx context.Context, userID uuid.UUID) error
}

// ---------------------------------------------------------------------------
// ProviderProfileRepository
// ---------------------------------------------------------------------------

type providerProfileRepository struct {
	db *sql.DB
}

func NewProviderProfileRepository(db *sql.DB) ProviderProfileRepository {
	return &providerProfileRepository{db: db}
}

const providerProfileColumns = `
	user_id, status, category_ids,
	service_area_city, service_area_center_lat, service_area_center_lng, service_area_radius_km,
	headline, bio_long, payout_ready, completed_bookings_count, accepting_bookings,
	status_reason, moderated_at, rejection_count,
	created_at, updated_at
`

func scanProviderProfile(scanner interface{ Scan(...any) error }) (*models.ProviderProfile, error) {
	p := &models.ProviderProfile{}
	var categoryIDs pq.StringArray
	if err := scanner.Scan(
		&p.UserID, &p.Status, &categoryIDs,
		&p.ServiceAreaCity, &p.ServiceAreaCenterLat, &p.ServiceAreaCenterLng, &p.ServiceAreaRadiusKm,
		&p.Headline, &p.BioLong, &p.PayoutReady, &p.CompletedBookingsCount, &p.AcceptingBookings,
		&p.StatusReason, &p.ModeratedAt, &p.RejectionCount,
		&p.CreatedAt, &p.UpdatedAt,
	); err != nil {
		return nil, err
	}
	p.CategoryIDs = []string(categoryIDs)
	return p, nil
}

func (r *providerProfileRepository) Upsert(ctx context.Context, profile *models.ProviderProfile) (*models.ProviderProfile, error) {
	query := `
		INSERT INTO provider_profiles (
			user_id, status, category_ids,
			service_area_city, service_area_center_lat, service_area_center_lng, service_area_radius_km,
			headline, bio_long, payout_ready, completed_bookings_count, accepting_bookings
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (user_id) DO UPDATE SET
			status = EXCLUDED.status,
			category_ids = EXCLUDED.category_ids,
			service_area_city = EXCLUDED.service_area_city,
			service_area_center_lat = EXCLUDED.service_area_center_lat,
			service_area_center_lng = EXCLUDED.service_area_center_lng,
			service_area_radius_km = EXCLUDED.service_area_radius_km,
			headline = EXCLUDED.headline,
			bio_long = EXCLUDED.bio_long,
			payout_ready = EXCLUDED.payout_ready,
			completed_bookings_count = EXCLUDED.completed_bookings_count,
			accepting_bookings = EXCLUDED.accepting_bookings,
			updated_at = CURRENT_TIMESTAMP
		RETURNING ` + providerProfileColumns
	row := r.db.QueryRowContext(ctx, query,
		profile.UserID, profile.Status, pq.StringArray(profile.CategoryIDs),
		profile.ServiceAreaCity, profile.ServiceAreaCenterLat, profile.ServiceAreaCenterLng, profile.ServiceAreaRadiusKm,
		profile.Headline, profile.BioLong, profile.PayoutReady, profile.CompletedBookingsCount, profile.AcceptingBookings,
	)
	return scanProviderProfile(row)
}

// SetAcceptingBookings flips the provider's real-time booking-availability flag.
func (r *providerProfileRepository) SetAcceptingBookings(ctx context.Context, userID uuid.UUID, accepting bool) (*models.ProviderProfile, error) {
	query := `UPDATE provider_profiles
		SET accepting_bookings = $2, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $1
		RETURNING ` + providerProfileColumns
	row := r.db.QueryRowContext(ctx, query, userID, accepting)
	profile, err := scanProviderProfile(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	return profile, nil
}

// UpdateStatus sets the provider profile's moderation status (staff action),
// records the moderation reason + timestamp, and returns the updated row.
func (r *providerProfileRepository) UpdateStatus(ctx context.Context, userID uuid.UUID, status, reason string) (*models.ProviderProfile, error) {
	var reasonArg any
	if strings.TrimSpace(reason) != "" {
		reasonArg = strings.TrimSpace(reason)
	}
	query := `UPDATE provider_profiles
		SET status = $2, status_reason = $3, moderated_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $1
		RETURNING ` + providerProfileColumns
	row := r.db.QueryRowContext(ctx, query, userID, status, reasonArg)
	profile, err := scanProviderProfile(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	return profile, nil
}

// SubmitForReview transitions the caller's profile to PENDING_REVIEW. This is the
// gated submit / resubmit: it clears any stale rejection reason and refuses to
// promote a BLOCKED profile (defense-in-depth — the service also checks). It does
// NOT touch moderated_at (that records staff actions, not the applicant's submit).
func (r *providerProfileRepository) SubmitForReview(ctx context.Context, userID uuid.UUID) (*models.ProviderProfile, error) {
	query := `UPDATE provider_profiles
		SET status = $2, status_reason = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $1 AND status <> $3
		RETURNING ` + providerProfileColumns
	row := r.db.QueryRowContext(ctx, query, userID, models.ProviderStatusPendingReview, models.ProviderStatusBlocked)
	profile, err := scanProviderProfile(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	return profile, nil
}

// RejectApplication sets status REJECTED, records the reason, stamps moderated_at
// and increments rejection_count (the staff reject action).
func (r *providerProfileRepository) RejectApplication(ctx context.Context, userID uuid.UUID, reason string) (*models.ProviderProfile, error) {
	var reasonArg any
	if strings.TrimSpace(reason) != "" {
		reasonArg = strings.TrimSpace(reason)
	}
	query := `UPDATE provider_profiles
		SET status = $2, status_reason = $3, rejection_count = rejection_count + 1,
		    moderated_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $1
		RETURNING ` + providerProfileColumns
	row := r.db.QueryRowContext(ctx, query, userID, models.ProviderStatusRejected, reasonArg)
	profile, err := scanProviderProfile(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	return profile, nil
}

// staffDisplayNameExpr builds a display name from the user row: full name when
// present, else username.
const staffDisplayNameExpr = `COALESCE(NULLIF(TRIM(BOTH ' ' FROM CONCAT_WS(' ', u.first_name, u.last_name)), ''), u.username, '')`

func scanStaffProviderRow(scanner interface{ Scan(...any) error }) (*StaffProviderRow, error) {
	p := &models.ProviderProfile{}
	var categoryIDs pq.StringArray
	var displayName string
	var avatarURL sql.NullString
	if err := scanner.Scan(
		&p.UserID, &p.Status, &categoryIDs,
		&p.ServiceAreaCity, &p.ServiceAreaCenterLat, &p.ServiceAreaCenterLng, &p.ServiceAreaRadiusKm,
		&p.Headline, &p.BioLong, &p.PayoutReady, &p.CompletedBookingsCount, &p.AcceptingBookings,
		&p.StatusReason, &p.ModeratedAt, &p.RejectionCount,
		&p.CreatedAt, &p.UpdatedAt,
		&displayName, &avatarURL,
	); err != nil {
		return nil, err
	}
	p.CategoryIDs = []string(categoryIDs)
	return &StaffProviderRow{Profile: p, DisplayName: displayName, AvatarURL: avatarURL.String}, nil
}

func (r *providerProfileRepository) ListForStaff(ctx context.Context, query, statusFilter string, limit, offset int) ([]StaffProviderRow, int64, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	// Build the shared WHERE clause + args (used by both count and page reads).
	where := " WHERE 1=1"
	args := []any{}
	if statusFilter != "" {
		args = append(args, statusFilter)
		where += " AND pp.status = $" + strconv.Itoa(len(args))
	}
	if query != "" {
		args = append(args, "%"+query+"%")
		where += " AND (" + staffDisplayNameExpr + " ILIKE $" + strconv.Itoa(len(args)) +
			" OR pp.headline ILIKE $" + strconv.Itoa(len(args)) + ")"
	}

	var total int64
	countQuery := `SELECT COUNT(*) FROM provider_profiles pp JOIN users u ON u.id = pp.user_id` + where
	if err := r.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return nil, 0, nil
	}

	pageArgs := append(append([]any{}, args...), limit, offset)
	listQuery := `
		SELECT
			pp.user_id, pp.status, pp.category_ids,
			pp.service_area_city, pp.service_area_center_lat, pp.service_area_center_lng, pp.service_area_radius_km,
			pp.headline, pp.bio_long, pp.payout_ready, pp.completed_bookings_count, pp.accepting_bookings,
			pp.status_reason, pp.moderated_at, pp.rejection_count,
			pp.created_at, pp.updated_at,
			` + staffDisplayNameExpr + ` AS display_name, u.avatar_url
		FROM provider_profiles pp
		JOIN users u ON u.id = pp.user_id` + where + `
		ORDER BY pp.created_at DESC
		LIMIT $` + strconv.Itoa(len(pageArgs)-1) + ` OFFSET $` + strconv.Itoa(len(pageArgs))
	rows, err := r.db.QueryContext(ctx, listQuery, pageArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []StaffProviderRow
	for rows.Next() {
		sr, err := scanStaffProviderRow(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *sr)
	}
	return out, total, rows.Err()
}

func (r *providerProfileRepository) GetForStaff(ctx context.Context, userID uuid.UUID) (*StaffProviderRow, error) {
	query := `
		SELECT
			pp.user_id, pp.status, pp.category_ids,
			pp.service_area_city, pp.service_area_center_lat, pp.service_area_center_lng, pp.service_area_radius_km,
			pp.headline, pp.bio_long, pp.payout_ready, pp.completed_bookings_count, pp.accepting_bookings,
			pp.status_reason, pp.moderated_at, pp.rejection_count,
			pp.created_at, pp.updated_at,
			` + staffDisplayNameExpr + ` AS display_name, u.avatar_url
		FROM provider_profiles pp
		JOIN users u ON u.id = pp.user_id
		WHERE pp.user_id = $1`
	row := r.db.QueryRowContext(ctx, query, userID)
	sr, err := scanStaffProviderRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	return sr, nil
}

func (r *providerProfileRepository) GetByUserID(ctx context.Context, userID uuid.UUID) (*models.ProviderProfile, error) {
	query := `SELECT ` + providerProfileColumns + ` FROM provider_profiles WHERE user_id = $1`
	row := r.db.QueryRowContext(ctx, query, userID)
	profile, err := scanProviderProfile(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	return profile, nil
}

func (r *providerProfileRepository) GetByUserIDs(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]*models.ProviderProfile, error) {
	result := make(map[uuid.UUID]*models.ProviderProfile, len(userIDs))
	if len(userIDs) == 0 {
		return result, nil
	}
	query := `SELECT ` + providerProfileColumns + ` FROM provider_profiles WHERE user_id = ANY($1::uuid[])`
	rows, err := r.db.QueryContext(ctx, query, pq.Array(userIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		profile, err := scanProviderProfile(rows)
		if err != nil {
			return nil, err
		}
		result[profile.UserID] = profile
	}
	return result, rows.Err()
}

func (r *providerProfileRepository) DeleteByUserID(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM provider_profiles WHERE user_id = $1`, userID)
	return err
}

// ---------------------------------------------------------------------------
// ServicePackageRepository
// ---------------------------------------------------------------------------

type servicePackageRepository struct {
	db *sql.DB
}

func NewServicePackageRepository(db *sql.DB) ServicePackageRepository {
	return &servicePackageRepository{db: db}
}

const servicePackageColumns = `
	id, provider_id, category_id, subcategory_id, title, description,
	price_minor, currency, duration_minutes, perks, active, catalog_item_id, created_at, updated_at
`

func scanServicePackage(scanner interface{ Scan(...any) error }) (*models.ServicePackage, error) {
	p := &models.ServicePackage{}
	var perks pq.StringArray
	var catalogItemID sql.NullString
	if err := scanner.Scan(
		&p.ID, &p.ProviderID, &p.CategoryID, &p.SubcategoryID, &p.Title, &p.Description,
		&p.PriceMinor, &p.Currency, &p.DurationMinutes, &perks, &p.Active, &catalogItemID, &p.CreatedAt, &p.UpdatedAt,
	); err != nil {
		return nil, err
	}
	p.Perks = []string(perks)
	if catalogItemID.Valid && catalogItemID.String != "" {
		v := catalogItemID.String
		p.CatalogItemID = &v
	}
	return p, nil
}

func (r *servicePackageRepository) Upsert(ctx context.Context, pkg *models.ServicePackage) (*models.ServicePackage, error) {
	var catalogItemID interface{}
	if pkg.CatalogItemID != nil && *pkg.CatalogItemID != "" {
		catalogItemID = *pkg.CatalogItemID
	}
	query := `
		INSERT INTO service_packages (
			id, provider_id, category_id, subcategory_id, title, description,
			price_minor, currency, duration_minutes, perks, active, catalog_item_id
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		ON CONFLICT (id) DO UPDATE SET
			category_id = EXCLUDED.category_id,
			subcategory_id = EXCLUDED.subcategory_id,
			title = EXCLUDED.title,
			description = EXCLUDED.description,
			price_minor = EXCLUDED.price_minor,
			currency = EXCLUDED.currency,
			duration_minutes = EXCLUDED.duration_minutes,
			perks = EXCLUDED.perks,
			active = EXCLUDED.active,
			catalog_item_id = EXCLUDED.catalog_item_id,
			updated_at = CURRENT_TIMESTAMP
		WHERE service_packages.provider_id = EXCLUDED.provider_id
		RETURNING ` + servicePackageColumns
	row := r.db.QueryRowContext(ctx, query,
		pkg.ID, pkg.ProviderID, pkg.CategoryID, pkg.SubcategoryID, pkg.Title, pkg.Description,
		pkg.PriceMinor, pkg.Currency, pkg.DurationMinutes, pq.StringArray(pkg.Perks), pkg.Active, catalogItemID,
	)
	saved, err := scanServicePackage(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// id existed but belongs to a different provider: not the caller's package.
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	return saved, nil
}

func (r *servicePackageRepository) ListByProvider(ctx context.Context, providerID uuid.UUID) ([]*models.ServicePackage, error) {
	query := `SELECT ` + servicePackageColumns + `
		FROM service_packages
		WHERE provider_id = $1
		ORDER BY created_at DESC`
	rows, err := r.db.QueryContext(ctx, query, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var packages []*models.ServicePackage
	for rows.Next() {
		pkg, err := scanServicePackage(rows)
		if err != nil {
			return nil, err
		}
		packages = append(packages, pkg)
	}
	return packages, rows.Err()
}

func (r *servicePackageRepository) ListProvidersForSubcategory(ctx context.Context, subcategoryID string, capLimit int) ([]ProviderOfferRow, error) {
	if capLimit <= 0 {
		capLimit = 500
	}
	query := `
		SELECT
			pp.user_id, pp.status, pp.category_ids,
			pp.service_area_city, pp.service_area_center_lat, pp.service_area_center_lng, pp.service_area_radius_km,
			pp.headline, pp.bio_long, pp.payout_ready, pp.completed_bookings_count, pp.accepting_bookings,
			pp.created_at, pp.updated_at,
			sp.id, sp.provider_id, sp.category_id, sp.subcategory_id, sp.title, sp.description,
			sp.price_minor, sp.currency, sp.duration_minutes, sp.perks, sp.active, sp.created_at, sp.updated_at
		FROM service_packages sp
		JOIN provider_profiles pp ON pp.user_id = sp.provider_id
		WHERE sp.subcategory_id = $1 AND sp.active = TRUE
			AND pp.status = $2
		ORDER BY pp.accepting_bookings DESC, sp.price_minor ASC
		LIMIT $3`
	rows, err := r.db.QueryContext(ctx, query, subcategoryID, models.ProviderStatusLive, capLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProviderOfferRow
	for rows.Next() {
		p := &models.ProviderProfile{}
		pkg := &models.ServicePackage{}
		var categoryIDs pq.StringArray
		var perks pq.StringArray
		if err := rows.Scan(
			&p.UserID, &p.Status, &categoryIDs,
			&p.ServiceAreaCity, &p.ServiceAreaCenterLat, &p.ServiceAreaCenterLng, &p.ServiceAreaRadiusKm,
			&p.Headline, &p.BioLong, &p.PayoutReady, &p.CompletedBookingsCount, &p.AcceptingBookings,
			&p.CreatedAt, &p.UpdatedAt,
			&pkg.ID, &pkg.ProviderID, &pkg.CategoryID, &pkg.SubcategoryID, &pkg.Title, &pkg.Description,
			&pkg.PriceMinor, &pkg.Currency, &pkg.DurationMinutes, &perks, &pkg.Active, &pkg.CreatedAt, &pkg.UpdatedAt,
		); err != nil {
			return nil, err
		}
		p.CategoryIDs = []string(categoryIDs)
		pkg.Perks = []string(perks)
		out = append(out, ProviderOfferRow{Profile: p, Package: pkg})
	}
	return out, rows.Err()
}

func (r *servicePackageRepository) ListLiveProvidersWithServices(ctx context.Context, capLimit int) ([]NearbyProviderRow, error) {
	if capLimit <= 0 {
		capLimit = 500
	}
	query := `
		SELECT
			pp.user_id, pp.status, pp.category_ids,
			pp.service_area_city, pp.service_area_center_lat, pp.service_area_center_lng, pp.service_area_radius_km,
			pp.headline, pp.bio_long, pp.payout_ready, pp.completed_bookings_count, pp.accepting_bookings,
			pp.created_at, pp.updated_at,
			COALESCE(array_agg(DISTINCT sp.title) FILTER (WHERE sp.title <> ''), '{}') AS titles,
			COALESCE(array_agg(DISTINCT sp.subcategory_id) FILTER (WHERE sp.subcategory_id <> ''), '{}') AS subcats
		FROM provider_profiles pp
		JOIN service_packages sp ON sp.provider_id = pp.user_id AND sp.active = TRUE
		WHERE pp.status = $1
		GROUP BY pp.user_id, pp.status, pp.category_ids,
			pp.service_area_city, pp.service_area_center_lat, pp.service_area_center_lng, pp.service_area_radius_km,
			pp.headline, pp.bio_long, pp.payout_ready, pp.completed_bookings_count, pp.accepting_bookings,
			pp.created_at, pp.updated_at
		ORDER BY pp.accepting_bookings DESC, pp.completed_bookings_count DESC
		LIMIT $2`
	rows, err := r.db.QueryContext(ctx, query, models.ProviderStatusLive, capLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NearbyProviderRow
	for rows.Next() {
		p := &models.ProviderProfile{}
		var categoryIDs pq.StringArray
		var titles pq.StringArray
		var subcats pq.StringArray
		if err := rows.Scan(
			&p.UserID, &p.Status, &categoryIDs,
			&p.ServiceAreaCity, &p.ServiceAreaCenterLat, &p.ServiceAreaCenterLng, &p.ServiceAreaRadiusKm,
			&p.Headline, &p.BioLong, &p.PayoutReady, &p.CompletedBookingsCount, &p.AcceptingBookings,
			&p.CreatedAt, &p.UpdatedAt,
			&titles, &subcats,
		); err != nil {
			return nil, err
		}
		p.CategoryIDs = []string(categoryIDs)
		out = append(out, NearbyProviderRow{
			Profile:        p,
			ServiceTitles:  []string(titles),
			SubcategoryIDs: []string(subcats),
		})
	}
	return out, rows.Err()
}

func (r *servicePackageRepository) Delete(ctx context.Context, providerID, packageID uuid.UUID) error {
	result, err := r.db.ExecContext(ctx,
		`DELETE FROM service_packages WHERE id = $1 AND provider_id = $2`, packageID, providerID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *servicePackageRepository) DeleteByProvider(ctx context.Context, providerID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM service_packages WHERE provider_id = $1`, providerID)
	return err
}

// ---------------------------------------------------------------------------
// SavedProviderRepository
// ---------------------------------------------------------------------------

type savedProviderRepository struct {
	db *sql.DB
}

func NewSavedProviderRepository(db *sql.DB) SavedProviderRepository {
	return &savedProviderRepository{db: db}
}

func (r *savedProviderRepository) Save(ctx context.Context, userID, providerID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO saved_providers (user_id, provider_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id, provider_id) DO NOTHING
	`, userID, providerID)
	return err
}

func (r *savedProviderRepository) Unsave(ctx context.Context, userID, providerID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM saved_providers WHERE user_id = $1 AND provider_id = $2`, userID, providerID)
	return err
}

func (r *savedProviderRepository) List(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.SavedProvider, error) {
	query := `
		SELECT user_id, provider_id, created_at
		FROM saved_providers
		WHERE user_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3`
	rows, err := r.db.QueryContext(ctx, query, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var saved []*models.SavedProvider
	for rows.Next() {
		s := &models.SavedProvider{}
		if err := rows.Scan(&s.UserID, &s.ProviderID, &s.CreatedAt); err != nil {
			return nil, err
		}
		saved = append(saved, s)
	}
	return saved, rows.Err()
}

func (r *savedProviderRepository) Count(ctx context.Context, userID uuid.UUID) (int64, error) {
	var count int64
	err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM saved_providers WHERE user_id = $1`, userID).Scan(&count)
	return count, err
}

func (r *savedProviderRepository) DeleteAllForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM saved_providers WHERE user_id = $1 OR provider_id = $1`, userID)
	return err
}

// ---------------------------------------------------------------------------
// ClientAddressRepository
// ---------------------------------------------------------------------------

type clientAddressRepository struct {
	db *sql.DB
}

func NewClientAddressRepository(db *sql.DB) ClientAddressRepository {
	return &clientAddressRepository{db: db}
}

const clientAddressColumns = `
	id, user_id, label, line1, area, city, lat, lng, is_default, created_at, updated_at
`

func scanClientAddress(scanner interface{ Scan(...any) error }) (*models.ClientAddress, error) {
	a := &models.ClientAddress{}
	if err := scanner.Scan(
		&a.ID, &a.UserID, &a.Label, &a.Line1, &a.Area, &a.City,
		&a.Lat, &a.Lng, &a.IsDefault, &a.CreatedAt, &a.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return a, nil
}

func (r *clientAddressRepository) Upsert(ctx context.Context, address *models.ClientAddress) (*models.ClientAddress, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Ensure a single default address per user.
	if address.IsDefault {
		if _, err := tx.ExecContext(ctx,
			`UPDATE client_addresses SET is_default = FALSE, updated_at = CURRENT_TIMESTAMP
			 WHERE user_id = $1 AND id <> $2`, address.UserID, address.ID); err != nil {
			return nil, err
		}
	}

	query := `
		INSERT INTO client_addresses (
			id, user_id, label, line1, area, city, lat, lng, is_default
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (id) DO UPDATE SET
			label = EXCLUDED.label,
			line1 = EXCLUDED.line1,
			area = EXCLUDED.area,
			city = EXCLUDED.city,
			lat = EXCLUDED.lat,
			lng = EXCLUDED.lng,
			is_default = EXCLUDED.is_default,
			updated_at = CURRENT_TIMESTAMP
		WHERE client_addresses.user_id = EXCLUDED.user_id
		RETURNING ` + clientAddressColumns
	row := tx.QueryRowContext(ctx, query,
		address.ID, address.UserID, address.Label, address.Line1, address.Area, address.City,
		address.Lat, address.Lng, address.IsDefault,
	)
	saved, err := scanClientAddress(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// id existed but belongs to another user: not the caller's address.
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return saved, nil
}

func (r *clientAddressRepository) ListByUser(ctx context.Context, userID uuid.UUID) ([]*models.ClientAddress, error) {
	query := `SELECT ` + clientAddressColumns + `
		FROM client_addresses
		WHERE user_id = $1
		ORDER BY is_default DESC, created_at DESC`
	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var addresses []*models.ClientAddress
	for rows.Next() {
		address, err := scanClientAddress(rows)
		if err != nil {
			return nil, err
		}
		addresses = append(addresses, address)
	}
	return addresses, rows.Err()
}

func (r *clientAddressRepository) GetByIDForUser(ctx context.Context, userID, addressID uuid.UUID) (*models.ClientAddress, error) {
	query := `SELECT ` + clientAddressColumns + `
		FROM client_addresses
		WHERE id = $1 AND user_id = $2`
	row := r.db.QueryRowContext(ctx, query, addressID, userID)
	addr, err := scanClientAddress(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return addr, nil
}

func (r *clientAddressRepository) Delete(ctx context.Context, userID, addressID uuid.UUID) error {
	result, err := r.db.ExecContext(ctx,
		`DELETE FROM client_addresses WHERE id = $1 AND user_id = $2`, addressID, userID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *clientAddressRepository) DeleteByUser(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM client_addresses WHERE user_id = $1`, userID)
	return err
}

// ---------------------------------------------------------------------------
// ServedAreaRepository
// ---------------------------------------------------------------------------

type servedAreaRepository struct {
	db *sql.DB
}

func NewServedAreaRepository(db *sql.DB) ServedAreaRepository {
	return &servedAreaRepository{db: db}
}

const servedAreaColumns = `
	id, city, center_lat, center_lng, radius_km, active,
	display_name, image_url, tagline, sort_order, created_at, updated_at
`

func scanServedArea(s interface{ Scan(...any) error }) (*models.ServedArea, error) {
	a := &models.ServedArea{}
	if err := s.Scan(
		&a.ID, &a.City, &a.CenterLat, &a.CenterLng, &a.RadiusKm, &a.Active,
		&a.DisplayName, &a.ImageURL, &a.Tagline, &a.SortOrder, &a.CreatedAt, &a.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return a, nil
}

func (r *servedAreaRepository) list(ctx context.Context, activeOnly bool) ([]*models.ServedArea, error) {
	query := `SELECT ` + servedAreaColumns + ` FROM served_areas`
	if activeOnly {
		query += ` WHERE active = TRUE`
	}
	query += ` ORDER BY sort_order ASC, city ASC`
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var areas []*models.ServedArea
	for rows.Next() {
		a, err := scanServedArea(rows)
		if err != nil {
			return nil, err
		}
		areas = append(areas, a)
	}
	return areas, rows.Err()
}

func (r *servedAreaRepository) ListActive(ctx context.Context) ([]*models.ServedArea, error) {
	return r.list(ctx, true)
}

func (r *servedAreaRepository) ListAll(ctx context.Context) ([]*models.ServedArea, error) {
	return r.list(ctx, false)
}

func (r *servedAreaRepository) Upsert(ctx context.Context, area *models.ServedArea) (*models.ServedArea, error) {
	if area.ID == uuid.Nil {
		area.ID = uuid.New()
	}
	query := `
		INSERT INTO served_areas (
			id, city, center_lat, center_lng, radius_km, active,
			display_name, image_url, tagline, sort_order
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET
			city = EXCLUDED.city,
			center_lat = EXCLUDED.center_lat,
			center_lng = EXCLUDED.center_lng,
			radius_km = EXCLUDED.radius_km,
			active = EXCLUDED.active,
			display_name = EXCLUDED.display_name,
			image_url = EXCLUDED.image_url,
			tagline = EXCLUDED.tagline,
			sort_order = EXCLUDED.sort_order,
			updated_at = CURRENT_TIMESTAMP
		RETURNING ` + servedAreaColumns
	row := r.db.QueryRowContext(ctx, query,
		area.ID, area.City, area.CenterLat, area.CenterLng, area.RadiusKm, area.Active,
		area.DisplayName, area.ImageURL, area.Tagline, area.SortOrder,
	)
	return scanServedArea(row)
}

func (r *servedAreaRepository) Deactivate(ctx context.Context, id uuid.UUID) (*models.ServedArea, error) {
	query := `UPDATE served_areas SET active = FALSE, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 RETURNING ` + servedAreaColumns
	return scanServedArea(r.db.QueryRowContext(ctx, query, id))
}
