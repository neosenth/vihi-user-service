package discoverysettings

import (
	"context"
	"log"
	"time"

	"github.com/google/uuid"
)

type repository interface {
	GetFeedDiscoverySettings(context.Context, uuid.UUID) (Settings, error)
	UpsertFeedDiscoverySettings(context.Context, uuid.UUID, bool, int32) (Settings, error)
}

type publisher interface {
	PublishFeedDiscoverySettingsUpdated(
		ctx context.Context,
		eventID, aggregateKey, userID string,
		showOnlyNearbyGigs bool,
		gigRadiusKM int32,
		updatedAt time.Time,
	) error
}

type Service struct {
	repo      repository
	publisher publisher
}

func NewService(repo *Repository, publisher publisher) *Service {
	return &Service{
		repo:      repo,
		publisher: publisher,
	}
}

func (s *Service) GetFeedDiscoverySettings(ctx context.Context, userID uuid.UUID) (Settings, error) {
	settings, err := s.repo.GetFeedDiscoverySettings(ctx, userID)
	if err != nil {
		log.Printf("[discovery-settings] get_failed user=%s err=%v", userID, err)
		return Settings{}, err
	}
	settings = NormalizeSettings(settings)
	log.Printf(
		"[discovery-settings] get user=%s nearby_only=%t radius_km=%d",
		userID,
		settings.ShowOnlyNearbyGigs,
		settings.GigRadiusKM,
	)
	return settings, nil
}

func (s *Service) UpdateFeedDiscoverySettings(
	ctx context.Context,
	userID uuid.UUID,
	showOnlyNearbyGigs bool,
	gigRadiusKM int32,
) (Settings, error) {
	if !IsAllowedGigRadiusKM(gigRadiusKM) {
		log.Printf(
			"[discovery-settings] invalid_radius user=%s radius_km=%d",
			userID,
			gigRadiusKM,
		)
		return Settings{}, ErrInvalidGigRadius
	}

	settings, err := s.repo.UpsertFeedDiscoverySettings(ctx, userID, showOnlyNearbyGigs, gigRadiusKM)
	if err != nil {
		log.Printf("[discovery-settings] update_failed user=%s err=%v", userID, err)
		return Settings{}, err
	}

	log.Printf(
		"[discovery-settings] updated user=%s nearby_only=%t radius_km=%d",
		userID,
		settings.ShowOnlyNearbyGigs,
		settings.GigRadiusKM,
	)

	if s.publisher != nil {
		eventID := uuid.NewString()
		if publishErr := s.publisher.PublishFeedDiscoverySettingsUpdated(
			ctx,
			eventID,
			userID.String(),
			userID.String(),
			settings.ShowOnlyNearbyGigs,
			settings.GigRadiusKM,
			settings.UpdatedAt,
		); publishErr != nil {
			log.Printf(
				"[discovery-settings] publish_failed user=%s event_id=%s err=%v",
				userID,
				eventID,
				publishErr,
			)
		}
	}

	return settings, nil
}
