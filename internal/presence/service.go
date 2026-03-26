package presence

import (
	"context"
	"encoding/json"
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
)

type Service struct {
	repo      *Repository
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
	return s.hub.Register(viewerID, sessionID)
}

func (s *Service) UnregisterSubscriber(sub *Subscriber) {
	s.hub.Unregister(sub)
}

func (s *Service) SendReady(sub *Subscriber, sessionID string) {
	s.hub.SendEvent(sub, StreamEvent{
		Ready: &ReadyEvent{
			SessionID:    sessionID,
			ServerTimeMs: time.Now().UnixMilli(),
		},
	})
}

func (s *Service) SendKeepalive(sub *Subscriber) {
	s.hub.SendEvent(sub, StreamEvent{
		Keepalive: &KeepaliveEvent{
			ServerTimeMs: time.Now().UnixMilli(),
		},
	})
}

func (s *Service) ReplaceWatchSet(ctx context.Context, sub *Subscriber, userIDs []uuid.UUID) error {
	s.hub.ReplaceWatchSet(sub, userIDs)
	return s.pushSnapshot(ctx, sub)
}

func (s *Service) AddWatched(ctx context.Context, sub *Subscriber, userIDs []uuid.UUID) error {
	s.hub.AddWatched(sub, userIDs)
	return s.pushSnapshot(ctx, sub)
}

func (s *Service) RemoveWatched(ctx context.Context, sub *Subscriber, userIDs []uuid.UUID) error {
	s.hub.RemoveWatched(sub, userIDs)
	return s.pushSnapshot(ctx, sub)
}

func (s *Service) StartSession(ctx context.Context, userID uuid.UUID, sessionID string) error {
	wasOnline, _ := s.isUserOnline(ctx, userID)
	if err := s.touchSession(ctx, userID, sessionID); err != nil {
		return err
	}
	if !wasOnline {
		s.InvalidateUsers(ctx, userID)
	}
	return nil
}

func (s *Service) Heartbeat(ctx context.Context, userID uuid.UUID, sessionID string) error {
	return s.touchSession(ctx, userID, sessionID)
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
	s.hub.SendEvent(sub, StreamEvent{Snapshot: entries})
	return nil
}

func (s *Service) refreshImpactedSubscribers(ctx context.Context, userIDs []uuid.UUID) {
	for _, sub := range s.hub.ImpactedSubscribers(userIDs) {
		subscriber := sub
		go func() {
			refreshCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.pushSnapshot(refreshCtx, subscriber); err != nil {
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
