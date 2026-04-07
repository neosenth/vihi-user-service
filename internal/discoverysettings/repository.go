package discoverysettings

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) GetFeedDiscoverySettings(ctx context.Context, userID uuid.UUID) (Settings, error) {
	var settings Settings
	err := r.db.QueryRowContext(
		ctx,
		`
		SELECT show_only_nearby_gigs, gig_radius_km, updated_at
		FROM user_discovery_settings
		WHERE user_id = $1
		`,
		userID,
	).Scan(&settings.ShowOnlyNearbyGigs, &settings.GigRadiusKM, &settings.UpdatedAt)
	if err == sql.ErrNoRows {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, err
	}
	return settings, nil
}

func (r *Repository) UpsertFeedDiscoverySettings(
	ctx context.Context,
	userID uuid.UUID,
	showOnlyNearbyGigs bool,
	gigRadiusKM int32,
) (Settings, error) {
	var settings Settings
	err := r.db.QueryRowContext(
		ctx,
		`
		INSERT INTO user_discovery_settings (
			user_id,
			show_only_nearby_gigs,
			gig_radius_km,
			updated_at
		)
		VALUES ($1, $2, $3, CURRENT_TIMESTAMP)
		ON CONFLICT (user_id) DO UPDATE
		SET show_only_nearby_gigs = EXCLUDED.show_only_nearby_gigs,
		    gig_radius_km = EXCLUDED.gig_radius_km,
		    updated_at = CURRENT_TIMESTAMP
		RETURNING show_only_nearby_gigs, gig_radius_km, updated_at
		`,
		userID,
		showOnlyNearbyGigs,
		gigRadiusKM,
	).Scan(&settings.ShowOnlyNearbyGigs, &settings.GigRadiusKM, &settings.UpdatedAt)
	if err != nil {
		return Settings{}, err
	}
	return settings, nil
}
