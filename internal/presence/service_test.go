package presence

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type fakePresenceRepo struct {
	viewerSettings map[uuid.UUID]bool
	targetSettings map[uuid.UUID]bool
	lastActive     map[uuid.UUID]time.Time
	blocked        map[uuid.UUID]bool
	mutual         map[uuid.UUID]bool
}

func newFakePresenceRepo() *fakePresenceRepo {
	return &fakePresenceRepo{
		viewerSettings: make(map[uuid.UUID]bool),
		targetSettings: make(map[uuid.UUID]bool),
		lastActive:     make(map[uuid.UUID]time.Time),
		blocked:        make(map[uuid.UUID]bool),
		mutual:         make(map[uuid.UUID]bool),
	}
}

func (r *fakePresenceRepo) GetActivityStatusSettings(
	_ context.Context,
	userID uuid.UUID,
) (Settings, error) {
	show, ok := r.viewerSettings[userID]
	if !ok {
		show = true
	}
	return Settings{ShowActivityStatus: show}, nil
}

func (r *fakePresenceRepo) UpsertActivityStatusSettings(
	_ context.Context,
	userID uuid.UUID,
	show bool,
) error {
	r.viewerSettings[userID] = show
	return nil
}

func (r *fakePresenceRepo) UpsertPresenceState(
	_ context.Context,
	userID uuid.UUID,
	lastActiveAt time.Time,
) error {
	r.lastActive[userID] = lastActiveAt.UTC()
	return nil
}

func (r *fakePresenceRepo) GetPresenceStateBatch(
	_ context.Context,
	userIDs []uuid.UUID,
) (map[uuid.UUID]time.Time, error) {
	result := make(map[uuid.UUID]time.Time, len(userIDs))
	for _, userID := range userIDs {
		if lastActive, ok := r.lastActive[userID]; ok {
			result[userID] = lastActive
		}
	}
	return result, nil
}

func (r *fakePresenceRepo) GetActivityStatusSettingsBatch(
	_ context.Context,
	userIDs []uuid.UUID,
) (map[uuid.UUID]bool, error) {
	result := make(map[uuid.UUID]bool, len(userIDs))
	for _, userID := range userIDs {
		show, ok := r.targetSettings[userID]
		if !ok {
			show = true
		}
		result[userID] = show
	}
	return result, nil
}

func (r *fakePresenceRepo) GetBlockedMap(
	_ context.Context,
	_ uuid.UUID,
	targetIDs []uuid.UUID,
) (map[uuid.UUID]bool, error) {
	result := make(map[uuid.UUID]bool, len(targetIDs))
	for _, userID := range targetIDs {
		result[userID] = r.blocked[userID]
	}
	return result, nil
}

func (r *fakePresenceRepo) GetMutualFollowMap(
	_ context.Context,
	_ uuid.UUID,
	targetIDs []uuid.UUID,
) (map[uuid.UUID]bool, error) {
	result := make(map[uuid.UUID]bool, len(targetIDs))
	for _, userID := range targetIDs {
		mutual, ok := r.mutual[userID]
		if !ok {
			mutual = true
		}
		result[userID] = mutual
	}
	return result, nil
}

func newTestService(repo presenceRepository) *Service {
	return &Service{
		repo: repo,
		hub:  NewHub(),
	}
}

func receiveEvent(t *testing.T, sub *Subscriber) StreamEvent {
	t.Helper()

	select {
	case event := <-sub.Send():
		return event
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for presence event")
		return StreamEvent{}
	}
}

func assertNoEvent(t *testing.T, sub *Subscriber) {
	t.Helper()

	select {
	case event := <-sub.Send():
		t.Fatalf("expected no event, got %#v", event)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestReplaceWatchSetBootstrapsOnceThenDiffs(t *testing.T) {
	ctx := context.Background()
	viewerID := uuid.New()
	userA := uuid.New()
	userB := uuid.New()
	userC := uuid.New()

	repo := newFakePresenceRepo()
	repo.lastActive[userA] = time.UnixMilli(1700000000000)
	repo.lastActive[userB] = time.UnixMilli(1700001000000)
	repo.lastActive[userC] = time.UnixMilli(1700002000000)

	service := newTestService(repo)
	sub := service.RegisterSubscriber(viewerID, "session-1")
	defer service.UnregisterSubscriber(sub)

	require.NoError(t, service.ReplaceWatchSet(ctx, sub, []uuid.UUID{userA, userB}))
	bootstrap := receiveEvent(t, sub)
	require.Len(t, bootstrap.Snapshot, 2)
	require.Nil(t, bootstrap.Delta)

	require.NoError(t, service.ReplaceWatchSet(ctx, sub, []uuid.UUID{userB, userC}))
	delta := receiveEvent(t, sub)
	require.Nil(t, delta.Ready)
	require.Nil(t, delta.Keepalive)
	require.Nil(t, delta.Snapshot)
	require.NotNil(t, delta.Delta)
	require.Len(t, delta.Delta.Upserts, 1)
	require.Equal(t, userC, delta.Delta.Upserts[0].UserID)
	require.Equal(t, []uuid.UUID{userA}, delta.Delta.RemovedUserIDs)
}

func TestAddAndRemoveWatchedSendIncrementalDeltas(t *testing.T) {
	ctx := context.Background()
	viewerID := uuid.New()
	userA := uuid.New()
	userB := uuid.New()

	repo := newFakePresenceRepo()
	repo.lastActive[userA] = time.UnixMilli(1700000000000)
	repo.lastActive[userB] = time.UnixMilli(1700001000000)

	service := newTestService(repo)
	sub := service.RegisterSubscriber(viewerID, "session-2")
	defer service.UnregisterSubscriber(sub)

	require.NoError(t, service.ReplaceWatchSet(ctx, sub, []uuid.UUID{userA}))
	_ = receiveEvent(t, sub)

	require.NoError(t, service.AddWatched(ctx, sub, []uuid.UUID{userB}))
	addEvent := receiveEvent(t, sub)
	require.NotNil(t, addEvent.Delta)
	require.Len(t, addEvent.Delta.Upserts, 1)
	require.Equal(t, userB, addEvent.Delta.Upserts[0].UserID)
	require.Empty(t, addEvent.Delta.RemovedUserIDs)

	require.NoError(t, service.RemoveWatched(ctx, sub, []uuid.UUID{userA}))
	removeEvent := receiveEvent(t, sub)
	require.NotNil(t, removeEvent.Delta)
	require.Empty(t, removeEvent.Delta.Upserts)
	require.Equal(t, []uuid.UUID{userA}, removeEvent.Delta.RemovedUserIDs)
}

func TestAddWatchedRejectsOverLimitWithoutMutatingWatchSet(t *testing.T) {
	ctx := context.Background()
	viewerID := uuid.New()

	repo := newFakePresenceRepo()
	service := newTestService(repo)
	sub := service.RegisterSubscriber(viewerID, "session-3")
	defer service.UnregisterSubscriber(sub)

	userIDs := make([]uuid.UUID, 0, maxWatchedUserIDs+1)
	for range maxWatchedUserIDs + 1 {
		userIDs = append(userIDs, uuid.New())
	}

	err := service.AddWatched(ctx, sub, userIDs)
	require.ErrorIs(t, err, ErrWatchLimitExceeded)
	require.Empty(t, service.hub.WatchedIDs(sub))
	assertNoEvent(t, sub)
}

func TestSendDeltaSuppressesNoops(t *testing.T) {
	viewerID := uuid.New()
	userID := uuid.New()

	repo := newFakePresenceRepo()
	service := newTestService(repo)
	sub := service.RegisterSubscriber(viewerID, "session-4")
	defer service.UnregisterSubscriber(sub)

	entry := Entry{
		UserID:       userID,
		State:        StateOffline,
		LastActiveAt: time.UnixMilli(1700000000000),
	}
	sub.presence.applySnapshot([]Entry{entry})

	require.NoError(t, service.sendDelta(sub, []Entry{entry}, nil))
	assertNoEvent(t, sub)

	require.NoError(t, service.sendDelta(sub, nil, []uuid.UUID{uuid.New()}))
	assertNoEvent(t, sub)
}
