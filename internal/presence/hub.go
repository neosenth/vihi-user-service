package presence

import (
	"slices"
	"sync"

	"github.com/google/uuid"
)

type Subscriber struct {
	ID       string
	ViewerID uuid.UUID
	send     chan StreamEvent
	watched  map[uuid.UUID]struct{}
	presence subscriberPresenceState
}

func (s *Subscriber) Send() <-chan StreamEvent {
	return s.send
}

type Hub struct {
	mu          sync.RWMutex
	subscribers map[string]*Subscriber
	viewerIndex map[uuid.UUID]map[string]*Subscriber
	watchIndex  map[uuid.UUID]map[string]*Subscriber
}

func NewHub() *Hub {
	return &Hub{
		subscribers: make(map[string]*Subscriber),
		viewerIndex: make(map[uuid.UUID]map[string]*Subscriber),
		watchIndex:  make(map[uuid.UUID]map[string]*Subscriber),
	}
}

func (h *Hub) Register(viewerID uuid.UUID, sessionID string) *Subscriber {
	h.mu.Lock()
	defer h.mu.Unlock()

	sub := &Subscriber{
		ID:       sessionID,
		ViewerID: viewerID,
		send:     make(chan StreamEvent, 32),
		watched:  make(map[uuid.UUID]struct{}),
		presence: newSubscriberPresenceState(),
	}
	h.subscribers[sessionID] = sub
	if h.viewerIndex[viewerID] == nil {
		h.viewerIndex[viewerID] = make(map[string]*Subscriber)
	}
	h.viewerIndex[viewerID][sessionID] = sub
	return sub
}

func (h *Hub) Unregister(sub *Subscriber) {
	if sub == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.subscribers, sub.ID)
	if viewerSubs := h.viewerIndex[sub.ViewerID]; viewerSubs != nil {
		delete(viewerSubs, sub.ID)
		if len(viewerSubs) == 0 {
			delete(h.viewerIndex, sub.ViewerID)
		}
	}
	for watchedID := range sub.watched {
		if watchers := h.watchIndex[watchedID]; watchers != nil {
			delete(watchers, sub.ID)
			if len(watchers) == 0 {
				delete(h.watchIndex, watchedID)
			}
		}
	}
	close(sub.send)
}

func (h *Hub) ReplaceWatchSet(sub *Subscriber, userIDs []uuid.UUID) ([]uuid.UUID, []uuid.UUID) {
	if sub == nil {
		return nil, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	next := make(map[uuid.UUID]struct{}, len(userIDs))
	for _, userID := range userIDs {
		if userID == uuid.Nil || userID == sub.ViewerID {
			continue
		}
		next[userID] = struct{}{}
	}

	added := make([]uuid.UUID, 0, len(next))
	removed := make([]uuid.UUID, 0, len(sub.watched))

	for watchedID := range sub.watched {
		if _, keep := next[watchedID]; keep {
			continue
		}
		removed = append(removed, watchedID)
		if watchers := h.watchIndex[watchedID]; watchers != nil {
			delete(watchers, sub.ID)
			if len(watchers) == 0 {
				delete(h.watchIndex, watchedID)
			}
		}
	}

	for watchedID := range next {
		if _, already := sub.watched[watchedID]; already {
			continue
		}
		added = append(added, watchedID)
		if h.watchIndex[watchedID] == nil {
			h.watchIndex[watchedID] = make(map[string]*Subscriber)
		}
		h.watchIndex[watchedID][sub.ID] = sub
	}

	sub.watched = next
	slices.SortFunc(added, func(a, b uuid.UUID) int {
		switch {
		case a.String() < b.String():
			return -1
		case a.String() > b.String():
			return 1
		default:
			return 0
		}
	})
	slices.SortFunc(removed, func(a, b uuid.UUID) int {
		switch {
		case a.String() < b.String():
			return -1
		case a.String() > b.String():
			return 1
		default:
			return 0
		}
	})
	return added, removed
}

func (h *Hub) AddWatched(sub *Subscriber, userIDs []uuid.UUID) []uuid.UUID {
	if sub == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	added := make([]uuid.UUID, 0, len(userIDs))
	for _, userID := range userIDs {
		if userID == uuid.Nil || userID == sub.ViewerID {
			continue
		}
		if _, exists := sub.watched[userID]; exists {
			continue
		}
		sub.watched[userID] = struct{}{}
		added = append(added, userID)
		if h.watchIndex[userID] == nil {
			h.watchIndex[userID] = make(map[string]*Subscriber)
		}
		h.watchIndex[userID][sub.ID] = sub
	}
	slices.SortFunc(added, func(a, b uuid.UUID) int {
		switch {
		case a.String() < b.String():
			return -1
		case a.String() > b.String():
			return 1
		default:
			return 0
		}
	})
	return added
}

func (h *Hub) RemoveWatched(sub *Subscriber, userIDs []uuid.UUID) []uuid.UUID {
	if sub == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	removed := make([]uuid.UUID, 0, len(userIDs))
	for _, userID := range userIDs {
		if _, exists := sub.watched[userID]; !exists {
			continue
		}
		delete(sub.watched, userID)
		removed = append(removed, userID)
		if watchers := h.watchIndex[userID]; watchers != nil {
			delete(watchers, sub.ID)
			if len(watchers) == 0 {
				delete(h.watchIndex, userID)
			}
		}
	}
	slices.SortFunc(removed, func(a, b uuid.UUID) int {
		switch {
		case a.String() < b.String():
			return -1
		case a.String() > b.String():
			return 1
		default:
			return 0
		}
	})
	return removed
}

func (h *Hub) WatchedIDs(sub *Subscriber) []uuid.UUID {
	if sub == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()

	ids := make([]uuid.UUID, 0, len(sub.watched))
	for userID := range sub.watched {
		ids = append(ids, userID)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int {
		switch {
		case a.String() < b.String():
			return -1
		case a.String() > b.String():
			return 1
		default:
			return 0
		}
	})
	return ids
}

func (h *Hub) SendEvent(sub *Subscriber, event StreamEvent) {
	if sub == nil {
		return
	}
	select {
	case sub.send <- event:
		return
	default:
	}

	select {
	case <-sub.send:
	default:
	}

	select {
	case sub.send <- event:
	default:
	}
}

func (h *Hub) ImpactedSubscribers(userIDs []uuid.UUID) []*Subscriber {
	h.mu.RLock()
	defer h.mu.RUnlock()

	seen := make(map[string]*Subscriber)
	for _, userID := range userIDs {
		for id, sub := range h.watchIndex[userID] {
			seen[id] = sub
		}
		for id, sub := range h.viewerIndex[userID] {
			seen[id] = sub
		}
	}

	result := make([]*Subscriber, 0, len(seen))
	for _, sub := range seen {
		result = append(result, sub)
	}
	return result
}

func (h *Hub) ActiveSubscriberCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.subscribers)
}

func (h *Hub) WatchCount(sub *Subscriber) int {
	if sub == nil {
		return 0
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(sub.watched)
}

func (h *Hub) NewWatchIDs(sub *Subscriber, userIDs []uuid.UUID) []uuid.UUID {
	if sub == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()

	added := make([]uuid.UUID, 0, len(userIDs))
	for _, userID := range userIDs {
		if userID == uuid.Nil || userID == sub.ViewerID {
			continue
		}
		if _, exists := sub.watched[userID]; exists {
			continue
		}
		added = append(added, userID)
	}
	slices.SortFunc(added, func(a, b uuid.UUID) int {
		switch {
		case a.String() < b.String():
			return -1
		case a.String() > b.String():
			return 1
		default:
			return 0
		}
	})
	return added
}
