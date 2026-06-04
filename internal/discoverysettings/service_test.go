package discoverysettings

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRepository struct {
	settings map[uuid.UUID]Settings
	err      error
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		settings: make(map[uuid.UUID]Settings),
	}
}

func (r *fakeRepository) GetFeedDiscoverySettings(_ context.Context, userID uuid.UUID) (Settings, error) {
	if r.err != nil {
		return Settings{}, r.err
	}
	settings, ok := r.settings[userID]
	if !ok {
		return DefaultSettings(), nil
	}
	return settings, nil
}

func (r *fakeRepository) UpsertFeedDiscoverySettings(
	_ context.Context,
	userID uuid.UUID,
	showOnlyNearbyGigs bool,
	gigRadiusKM int32,
) (Settings, error) {
	if r.err != nil {
		return Settings{}, r.err
	}
	settings := Settings{
		ShowOnlyNearbyGigs: showOnlyNearbyGigs,
		GigRadiusKM:        gigRadiusKM,
		UpdatedAt:          time.Now().UTC(),
	}
	r.settings[userID] = settings
	return settings, nil
}

type capturedSettingsEvent struct {
	eventID            string
	aggregateKey       string
	userID             string
	showOnlyNearbyGigs bool
	gigRadiusKM        int32
	updatedAt          time.Time
}

type fakePublisher struct {
	events    []capturedSettingsEvent
	returnErr error
}

func (p *fakePublisher) PublishFeedDiscoverySettingsUpdated(
	_ context.Context,
	eventID, aggregateKey, userID string,
	showOnlyNearbyGigs bool,
	gigRadiusKM int32,
	updatedAt time.Time,
) error {
	p.events = append(p.events, capturedSettingsEvent{
		eventID:            eventID,
		aggregateKey:       aggregateKey,
		userID:             userID,
		showOnlyNearbyGigs: showOnlyNearbyGigs,
		gigRadiusKM:        gigRadiusKM,
		updatedAt:          updatedAt,
	})
	return p.returnErr
}

func TestServiceGetReturnsDefaultsWhenMissing(t *testing.T) {
	repo := newFakeRepository()
	service := &Service{repo: repo}

	settings, err := service.GetFeedDiscoverySettings(context.Background(), uuid.New())
	require.NoError(t, err)
	assert.False(t, settings.ShowOnlyNearbyGigs)
	assert.Equal(t, DefaultGigRadiusKM, settings.GigRadiusKM)
}

func TestNormalizeGigRadiusKMUsesCurrentRadiusRange(t *testing.T) {
	assert.Equal(t, int32(15), DefaultGigRadiusKM)
	assert.Equal(t, []int32{1, 5, 10, 15, 25, 50}, AllowedGigRadiusKM())
	assert.Equal(t, int32(15), NormalizeGigRadiusKM(0))
	assert.Equal(t, int32(5), NormalizeGigRadiusKM(3))
	assert.Equal(t, int32(50), NormalizeGigRadiusKM(125))
}

func TestServiceGetNormalizesLegacyRadius(t *testing.T) {
	repo := newFakeRepository()
	userID := uuid.New()
	repo.settings[userID] = Settings{
		ShowOnlyNearbyGigs: true,
		GigRadiusKM:        125,
		UpdatedAt:          time.Now().UTC(),
	}
	service := &Service{repo: repo}

	settings, err := service.GetFeedDiscoverySettings(context.Background(), userID)
	require.NoError(t, err)
	assert.True(t, settings.ShowOnlyNearbyGigs)
	assert.Equal(t, int32(50), settings.GigRadiusKM)
}

func TestServiceUpdateRejectsUnsupportedRadius(t *testing.T) {
	repo := newFakeRepository()
	service := &Service{repo: repo}

	_, err := service.UpdateFeedDiscoverySettings(context.Background(), uuid.New(), true, 42)
	require.ErrorIs(t, err, ErrInvalidGigRadius)
}

func TestServiceUpdatePublishesPersistedValues(t *testing.T) {
	repo := newFakeRepository()
	publisher := &fakePublisher{}
	service := &Service{repo: repo, publisher: publisher}
	userID := uuid.New()

	settings, err := service.UpdateFeedDiscoverySettings(context.Background(), userID, true, 25)
	require.NoError(t, err)
	require.Len(t, publisher.events, 1)
	assert.NotEmpty(t, publisher.events[0].eventID)
	assert.Equal(t, userID.String(), publisher.events[0].aggregateKey)
	assert.Equal(t, userID.String(), publisher.events[0].userID)
	assert.True(t, publisher.events[0].showOnlyNearbyGigs)
	assert.Equal(t, int32(25), publisher.events[0].gigRadiusKM)
	assert.WithinDuration(t, settings.UpdatedAt, publisher.events[0].updatedAt, time.Second)
}

func TestServiceUpdateSucceedsWhenPublishFails(t *testing.T) {
	repo := newFakeRepository()
	publisher := &fakePublisher{returnErr: errors.New("nats down")}
	service := &Service{repo: repo, publisher: publisher}
	userID := uuid.New()

	settings, err := service.UpdateFeedDiscoverySettings(context.Background(), userID, false, 50)
	require.NoError(t, err)
	assert.Equal(t, int32(50), settings.GigRadiusKM)
	assert.False(t, settings.ShowOnlyNearbyGigs)
	require.Len(t, publisher.events, 1)
}
