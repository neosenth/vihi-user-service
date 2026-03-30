package presence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	sessionTTL        = 45 * time.Second
	sessionKeyTTL     = sessionTTL * 2
	lastActiveKeyTTL  = 30 * 24 * time.Hour
	invalidationTopic = "presence:invalidate"
	maxWatchedUserIDs = 256
)

var ErrWatchLimitExceeded = errors.New("presence watch limit exceeded")

type presenceRepository interface {
	GetActivityStatusSettings(context.Context, uuid.UUID) (Settings, error)
	UpsertActivityStatusSettings(context.Context, uuid.UUID, bool) error
	UpsertPresenceState(context.Context, uuid.UUID, time.Time) error
	GetPresenceStateBatch(context.Context, []uuid.UUID) (map[uuid.UUID]time.Time, error)
	GetActivityStatusSettingsBatch(context.Context, []uuid.UUID) (map[uuid.UUID]bool, error)
	GetBlockedMap(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]bool, error)
	GetMutualFollowMap(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]bool, error)
}

type Service struct {
	repo      presenceRepository
	hub       *Hub
	redis     *redis.Client
	keyPrefix string
}

func NewService(repo *Repository, hub *Hub, redisClient *redis.Client, keyPrefix string) *Service {
	return &Service{
		repo:      repo,
		hub:       hub,
		redis:     redisClient,
		keyPrefix: strings.TrimSpace(keyPrefix),
	}
}

func (s *Service) Start(ctx context.Context) {
	if s.redis == nil {
		return
	}
	pubsub := s.redis.Subscribe(ctx, s.invalidationChannel())
	go func() {
		defer pubsub.Close()
		ch := pubsub.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				var payload invalidationMessage
				if err := json.Unmarshal([]byte(msg.Payload), &payload); err != nil {
					log.Printf("[presence] invalidation decode failed: %v", err)
					continue
				}
				userIDs := make([]uuid.UUID, 0, len(payload.UserIDs))
				for _, rawID := range payload.UserIDs {
					userID, err := uuid.Parse(strings.TrimSpace(rawID))
					if err != nil {
						continue
					}
					userIDs = append(userIDs, userID)
				}
				if len(userIDs) == 0 {
					continue
				}
				s.refreshImpactedSubscribers(context.Background(), userIDs)
			}
		}
	}()
}

func (s *Service) GetActivityStatusSettings(ctx context.Context, userID uuid.UUID) (Settings, error) {
	return s.repo.GetActivityStatusSettings(ctx, userID)
}

func (s *Service) UpdateActivityStatusSettings(ctx context.Context, userID uuid.UUID, show bool) (Settings, error) {
	if err := s.repo.UpsertActivityStatusSettings(ctx, userID, show); err != nil {
		return Settings{}, err
	}
	s.InvalidateUsers(ctx, userID)
	return Settings{ShowActivityStatus: show}, nil
}

func (s *Service) RegisterSubscriber(viewerID uuid.UUID, sessionID string) *Subscriber {
	sub := s.hub.Register(viewerID, sessionID)
	log.Printf(
		"[presence] subscriber registered viewer=%s session=%s active_subscribers=%d",
		viewerID,
		sessionID,
		s.hub.ActiveSubscriberCount(),
	)
	return sub
}

func (s *Service) UnregisterSubscriber(sub *Subscriber) {
	if sub != nil {
		log.Printf(
			"[presence] subscriber unregistering viewer=%s session=%s watch_count=%d",
			sub.ViewerID,
			sub.ID,
			s.hub.WatchCount(sub),
		)
	}
	s.hub.Unregister(sub)
	log.Printf(
		"[presence] subscriber unregistered active_subscribers=%d",
		s.hub.ActiveSubscriberCount(),
	)
}

func (s *Service) SendReady(sub *Subscriber, sessionID string) {
	s.hub.SendEvent(sub, StreamEvent{
		Ready: &ReadyEvent{
			SessionID:    sessionID,
			ServerTimeMs: time.Now().UnixMilli(),
		},
	})
}

func (s *Service) SendPong(sub *Subscriber, clientTimeMs int64) {
	s.hub.SendEvent(sub, StreamEvent{
		Pong: &PongEvent{
			ServerTimeMs: time.Now().UnixMilli(),
			ClientTimeMs: clientTimeMs,
		},
	})
}

func (s *Service) ReplaceWatchSet(ctx context.Context, sub *Subscriber, userIDs []uuid.UUID) error {
	if len(userIDs) > maxWatchedUserIDs {
		log.Printf(
			"[presence] watch_replace_rejected viewer=%s session=%s requested=%d limit=%d",
			sub.ViewerID,
			sub.ID,
			len(userIDs),
			maxWatchedUserIDs,
		)
		return ErrWatchLimitExceeded
	}

	added, removed := s.hub.ReplaceWatchSet(sub, userIDs)
	log.Printf(
		"[presence] watch_replace viewer=%s session=%s watch_count=%d added=%d removed=%d",
		sub.ViewerID,
		sub.ID,
		s.hub.WatchCount(sub),
		len(added),
		len(removed),
	)

	if !sub.presence.hasBootstrapped() {
		return s.pushBootstrapSnapshot(ctx, sub)
	}
	return s.pushDeltaForChange(ctx, sub, added, removed)
}

func (s *Service) AddWatched(ctx context.Context, sub *Subscriber, userIDs []uuid.UUID) error {
	pendingAdditions := s.hub.NewWatchIDs(sub, userIDs)
	if s.hub.WatchCount(sub)+len(pendingAdditions) > maxWatchedUserIDs {
		log.Printf(
			"[presence] watch_add_rejected viewer=%s session=%s requested=%d pending=%d limit=%d",
			sub.ViewerID,
			sub.ID,
			len(userIDs),
			len(pendingAdditions),
			maxWatchedUserIDs,
		)
		return ErrWatchLimitExceeded
	}

	added := s.hub.AddWatched(sub, userIDs)
	log.Printf(
		"[presence] watch_add viewer=%s session=%s watch_count=%d added=%d",
		sub.ViewerID,
		sub.ID,
		s.hub.WatchCount(sub),
		len(added),
	)
	return s.pushDeltaForChange(ctx, sub, added, nil)
}

func (s *Service) RemoveWatched(ctx context.Context, sub *Subscriber, userIDs []uuid.UUID) error {
	removed := s.hub.RemoveWatched(sub, userIDs)
	log.Printf(
		"[presence] watch_remove viewer=%s session=%s watch_count=%d removed=%d",
		sub.ViewerID,
		sub.ID,
		s.hub.WatchCount(sub),
		len(removed),
	)
	return s.pushDeltaForChange(ctx, sub, nil, removed)
}

func (s *Service) StartSession(ctx context.Context, userID uuid.UUID, sessionID string) error {
	wasOnline, _ := s.isUserOnline(ctx, userID)
	if err := s.TouchSession(ctx, userID, sessionID); err != nil {
		return err
	}
	if !wasOnline {
		s.InvalidateUsers(ctx, userID)
	}
	return nil
}

func (s *Service) TouchSession(ctx context.Context, userID uuid.UUID, sessionID string) error {
	return s.touchSession(ctx, userID, sessionID)
}

func (s *Service) Ping(ctx context.Context, userID uuid.UUID, sessionID string) error {
	return s.TouchSession(ctx, userID, sessionID)
}

func (s *Service) EndSession(ctx context.Context, userID uuid.UUID, sessionID string) error {
	if s.redis == nil {
		return nil
	}

	now := time.Now().UTC()
	lastActiveMs := now.UnixMilli()
	key := s.sessionsKey(userID)
	cutoffMs := time.Now().Add(-sessionTTL).UnixMilli()
	cutoff := strconv.FormatInt(cutoffMs, 10)

	pipe := s.redis.TxPipeline()
	pipe.ZRem(ctx, key, sessionID)
	pipe.ZRemRangeByScore(ctx, key, "-inf", cutoff)
	card := pipe.ZCard(ctx, key)
	pipe.Expire(ctx, key, sessionKeyTTL)
	pipe.Set(ctx, s.lastActiveKey(userID), strconv.FormatInt(lastActiveMs, 10), lastActiveKeyTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return err
	}

	if err := s.repo.UpsertPresenceState(ctx, userID, now); err != nil {
		return err
	}

	if card.Val() == 0 {
		s.InvalidateUsers(ctx, userID)
	}
	return nil
}

func (s *Service) InvalidateUsers(ctx context.Context, userIDs ...uuid.UUID) {
	ids := make([]uuid.UUID, 0, len(userIDs))
	seen := make(map[uuid.UUID]struct{}, len(userIDs))
	for _, userID := range userIDs {
		if userID == uuid.Nil {
			continue
		}
		if _, exists := seen[userID]; exists {
			continue
		}
		seen[userID] = struct{}{}
		ids = append(ids, userID)
	}
	if len(ids) == 0 {
		return
	}
	s.refreshImpactedSubscribers(ctx, ids)
	s.publishInvalidation(ctx, ids)
}

func (s *Service) GetRawPresenceEntries(ctx context.Context, userIDs []uuid.UUID) ([]Entry, error) {
	unique := uniqueUserIDs(userIDs)
	if len(unique) == 0 {
		return nil, nil
	}
	lastActiveDB, err := s.repo.GetPresenceStateBatch(ctx, unique)
	if err != nil {
		return nil, err
	}
	lastActiveRedis := s.getLastActiveBatch(ctx, unique)

	entries := make([]Entry, 0, len(unique))
	for _, userID := range unique {
		online, err := s.isUserOnline(ctx, userID)
		if err != nil {
			return nil, err
		}
		lastActive := lastActiveRedis[userID]
		if lastActive.IsZero() {
			lastActive = lastActiveDB[userID]
		}
		state := StateOffline
		if online {
			state = StateOnline
		}
		entries = append(entries, Entry{
			UserID:       userID,
			State:        state,
			LastActiveAt: lastActive,
		})
	}
	return entries, nil
}

func (s *Service) GetVisiblePresenceEntries(ctx context.Context, viewerID uuid.UUID, watchedIDs []uuid.UUID) ([]Entry, error) {
	unique := uniqueUserIDs(watchedIDs)
	if len(unique) == 0 {
		return nil, nil
	}

	viewerSettings, err := s.repo.GetActivityStatusSettings(ctx, viewerID)
	if err != nil {
		return nil, err
	}
	targetSettings, err := s.repo.GetActivityStatusSettingsBatch(ctx, unique)
	if err != nil {
		return nil, err
	}
	blockedMap, err := s.repo.GetBlockedMap(ctx, viewerID, unique)
	if err != nil {
		return nil, err
	}
	mutualFollowMap, err := s.repo.GetMutualFollowMap(ctx, viewerID, unique)
	if err != nil {
		return nil, err
	}
	rawEntries, err := s.GetRawPresenceEntries(ctx, unique)
	if err != nil {
		return nil, err
	}

	rawByUserID := make(map[uuid.UUID]Entry, len(rawEntries))
	for _, entry := range rawEntries {
		rawByUserID[entry.UserID] = entry
	}

	entries := make([]Entry, 0, len(unique))
	for _, userID := range unique {
		authorized := viewerSettings.ShowActivityStatus &&
			targetSettings[userID] &&
			!blockedMap[userID] &&
			mutualFollowMap[userID]
		if !authorized {
			entries = append(entries, Entry{
				UserID: userID,
				State:  StateUnknown,
			})
			continue
		}
		entry := rawByUserID[userID]
		entry.UserID = userID
		if entry.State == StateUnknown {
			entry.State = StateOffline
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (s *Service) pushSnapshot(ctx context.Context, sub *Subscriber) error {
	if sub == nil {
		return nil
	}
	entries, err := s.GetVisiblePresenceEntries(ctx, sub.ViewerID, s.hub.WatchedIDs(sub))
	if err != nil {
		return err
	}
	sub.presence.applySnapshot(entries)
	s.hub.SendEvent(sub, StreamEvent{Snapshot: entries})
	log.Printf(
		"[presence] snapshot_sent viewer=%s session=%s rows=%d watch_count=%d active_subscribers=%d",
		sub.ViewerID,
		sub.ID,
		len(entries),
		s.hub.WatchCount(sub),
		s.hub.ActiveSubscriberCount(),
	)
	return nil
}

func (s *Service) refreshImpactedSubscribers(ctx context.Context, userIDs []uuid.UUID) {
	impacted := s.hub.ImpactedSubscribers(userIDs)
	log.Printf(
		"[presence] invalidation_fanout users=%d impacted_subscribers=%d",
		len(userIDs),
		len(impacted),
	)
	for _, sub := range impacted {
		subscriber := sub
		go func() {
			impactedUserIDs := s.impactedWatchIDs(subscriber, userIDs)
			if len(impactedUserIDs) == 0 {
				return
			}
			refreshCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.pushDeltaForWatchedIDs(refreshCtx, subscriber, impactedUserIDs); err != nil {
				log.Printf("[presence] snapshot refresh failed for viewer=%s session=%s: %v", subscriber.ViewerID, subscriber.ID, err)
			}
		}()
	}
}

func (s *Service) touchSession(ctx context.Context, userID uuid.UUID, sessionID string) error {
	if s.redis == nil {
		return nil
	}

	now := time.Now().UTC()
	nowMs := now.UnixMilli()
	key := s.sessionsKey(userID)
	cutoff := strconv.FormatInt(time.Now().Add(-sessionTTL).UnixMilli(), 10)

	pipe := s.redis.TxPipeline()
	pipe.ZAdd(ctx, key, redis.Z{Score: float64(nowMs), Member: sessionID})
	pipe.ZRemRangeByScore(ctx, key, "-inf", cutoff)
	pipe.Expire(ctx, key, sessionKeyTTL)
	pipe.Set(ctx, s.lastActiveKey(userID), strconv.FormatInt(nowMs, 10), lastActiveKeyTTL)
	_, err := pipe.Exec(ctx)
	return err
}

func (s *Service) isUserOnline(ctx context.Context, userID uuid.UUID) (bool, error) {
	if s.redis == nil {
		return false, nil
	}
	key := s.sessionsKey(userID)
	cutoff := strconv.FormatInt(time.Now().Add(-sessionTTL).UnixMilli(), 10)

	pipe := s.redis.TxPipeline()
	pipe.ZRemRangeByScore(ctx, key, "-inf", cutoff)
	card := pipe.ZCard(ctx, key)
	pipe.Expire(ctx, key, sessionKeyTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	return card.Val() > 0, nil
}

func (s *Service) sessionsKey(userID uuid.UUID) string {
	return fmt.Sprintf("%s:presence:sessions:%s", s.keyPrefix, userID)
}

func (s *Service) lastActiveKey(userID uuid.UUID) string {
	return fmt.Sprintf("%s:presence:last-active:%s", s.keyPrefix, userID)
}

func (s *Service) invalidationChannel() string {
	return fmt.Sprintf("%s:%s", s.keyPrefix, invalidationTopic)
}

func (s *Service) publishInvalidation(ctx context.Context, userIDs []uuid.UUID) {
	if s.redis == nil || len(userIDs) == 0 {
		return
	}
	payload := invalidationMessage{
		UserIDs: make([]string, 0, len(userIDs)),
	}
	for _, userID := range userIDs {
		payload.UserIDs = append(payload.UserIDs, userID.String())
	}
	data, err := json.Marshal(payload)
	if err != nil {
		log.Printf("[presence] invalidation encode failed: %v", err)
		return
	}
	if err := s.redis.Publish(ctx, s.invalidationChannel(), data).Err(); err != nil {
		log.Printf("[presence] invalidation publish failed: %v", err)
	}
}

func (s *Service) getLastActiveBatch(ctx context.Context, userIDs []uuid.UUID) map[uuid.UUID]time.Time {
	result := make(map[uuid.UUID]time.Time, len(userIDs))
	if s.redis == nil || len(userIDs) == 0 {
		return result
	}

	keys := make([]string, 0, len(userIDs))
	for _, userID := range userIDs {
		keys = append(keys, s.lastActiveKey(userID))
	}
	values, err := s.redis.MGet(ctx, keys...).Result()
	if err != nil {
		return result
	}
	for idx, value := range values {
		if value == nil {
			continue
		}
		raw := strings.TrimSpace(fmt.Sprint(value))
		ms, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ms <= 0 {
			continue
		}
		result[userIDs[idx]] = time.UnixMilli(ms).UTC()
	}
	return result
}

func uniqueUserIDs(userIDs []uuid.UUID) []uuid.UUID {
	if len(userIDs) == 0 {
		return nil
	}
	unique := make([]uuid.UUID, 0, len(userIDs))
	seen := make(map[uuid.UUID]struct{}, len(userIDs))
	for _, userID := range userIDs {
		if userID == uuid.Nil {
			continue
		}
		if _, exists := seen[userID]; exists {
			continue
		}
		seen[userID] = struct{}{}
		unique = append(unique, userID)
	}
	return unique
}

func (s *Service) impactedWatchIDs(sub *Subscriber, userIDs []uuid.UUID) []uuid.UUID {
	if sub == nil {
		return nil
	}

	watchedIDs := s.hub.WatchedIDs(sub)
	if len(watchedIDs) == 0 {
		return nil
	}

	invalidated := make(map[uuid.UUID]struct{}, len(userIDs))
	for _, userID := range userIDs {
		if userID != uuid.Nil {
			invalidated[userID] = struct{}{}
		}
	}

	if _, viewerChanged := invalidated[sub.ViewerID]; viewerChanged {
		return watchedIDs
	}

	impacted := make([]uuid.UUID, 0, len(watchedIDs))
	for _, watchedID := range watchedIDs {
		if _, ok := invalidated[watchedID]; ok {
			impacted = append(impacted, watchedID)
		}
	}
	return impacted
}

func (s *Service) pushBootstrapSnapshot(ctx context.Context, sub *Subscriber) error {
	return s.pushSnapshot(ctx, sub)
}

func (s *Service) pushDeltaForWatchedIDs(
	ctx context.Context,
	sub *Subscriber,
	userIDs []uuid.UUID,
) error {
	if sub == nil {
		return nil
	}
	targetIDs := uniqueUserIDs(userIDs)
	if len(targetIDs) == 0 {
		return nil
	}
	entries, err := s.GetVisiblePresenceEntries(ctx, sub.ViewerID, targetIDs)
	if err != nil {
		return err
	}
	return s.sendDelta(sub, entries, nil)
}

func (s *Service) pushDeltaForChange(
	ctx context.Context,
	sub *Subscriber,
	added []uuid.UUID,
	removed []uuid.UUID,
) error {
	if sub == nil {
		return nil
	}
	added = uniqueUserIDs(added)
	removed = uniqueUserIDs(removed)
	if len(added) == 0 && len(removed) == 0 {
		return nil
	}

	var entries []Entry
	if len(added) > 0 {
		var err error
		entries, err = s.GetVisiblePresenceEntries(ctx, sub.ViewerID, added)
		if err != nil {
			return err
		}
	}
	return s.sendDelta(sub, entries, removed)
}

func (s *Service) sendDelta(
	sub *Subscriber,
	upserts []Entry,
	removed []uuid.UUID,
) error {
	if sub == nil {
		return nil
	}
	changedUpserts, changedRemoved := sub.presence.applyDelta(upserts, removed)
	if len(changedUpserts) == 0 && len(changedRemoved) == 0 {
		return nil
	}
	s.hub.SendEvent(sub, StreamEvent{
		Delta: &DeltaEvent{
			Upserts:        changedUpserts,
			RemovedUserIDs: changedRemoved,
		},
	})
	log.Printf(
		"[presence] delta_sent viewer=%s session=%s upserts=%d removed=%d watch_count=%d active_subscribers=%d",
		sub.ViewerID,
		sub.ID,
		len(changedUpserts),
		len(changedRemoved),
		s.hub.WatchCount(sub),
		s.hub.ActiveSubscriberCount(),
	)
	return nil
}
