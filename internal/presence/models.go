package presence

import (
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

type State int

const (
	StateUnknown State = iota
	StateOnline
	StateOffline
)

type Entry struct {
	UserID       uuid.UUID
	State        State
	LastActiveAt time.Time
}

type Settings struct {
	ShowActivityStatus bool
}

type StreamEvent struct {
	Ready    *ReadyEvent
	Snapshot []Entry
	Delta    *DeltaEvent
	Pong     *PongEvent
}

type DeltaEvent struct {
	Upserts        []Entry
	RemovedUserIDs []uuid.UUID
}

type ReadyEvent struct {
	SessionID    string
	ServerTimeMs int64
}

type PongEvent struct {
	ServerTimeMs int64
	ClientTimeMs int64
}

type invalidationMessage struct {
	UserIDs []string `json:"user_ids"`
}

func sameEntry(a, b Entry) bool {
	return a.UserID == b.UserID &&
		a.State == b.State &&
		a.LastActiveAt.Equal(b.LastActiveAt)
}

type subscriberPresenceState struct {
	mu           sync.Mutex
	bootstrapped bool
	lastSent     map[uuid.UUID]Entry
}

func newSubscriberPresenceState() subscriberPresenceState {
	return subscriberPresenceState{
		lastSent: make(map[uuid.UUID]Entry),
	}
}

func (s *subscriberPresenceState) hasBootstrapped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bootstrapped
}

func (s *subscriberPresenceState) applySnapshot(entries []Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := make(map[uuid.UUID]Entry, len(entries))
	for _, entry := range entries {
		if entry.UserID == uuid.Nil {
			continue
		}
		next[entry.UserID] = entry
	}
	s.lastSent = next
	s.bootstrapped = true
}

func (s *subscriberPresenceState) applyDelta(
	upserts []Entry,
	removed []uuid.UUID,
) ([]Entry, []uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	changedUpserts := make([]Entry, 0, len(upserts))
	for _, entry := range upserts {
		if entry.UserID == uuid.Nil {
			continue
		}
		current, ok := s.lastSent[entry.UserID]
		if ok && sameEntry(current, entry) {
			continue
		}
		s.lastSent[entry.UserID] = entry
		changedUpserts = append(changedUpserts, entry)
	}

	changedRemoved := make([]uuid.UUID, 0, len(removed))
	for _, userID := range removed {
		if userID == uuid.Nil {
			continue
		}
		if _, ok := s.lastSent[userID]; !ok {
			continue
		}
		delete(s.lastSent, userID)
		changedRemoved = append(changedRemoved, userID)
	}

	if len(changedUpserts) > 0 || len(changedRemoved) > 0 {
		s.bootstrapped = true
		slices.SortFunc(changedRemoved, func(a, b uuid.UUID) int {
			switch {
			case a.String() < b.String():
				return -1
			case a.String() > b.String():
				return 1
			default:
				return 0
			}
		})
	}

	return changedUpserts, changedRemoved
}
