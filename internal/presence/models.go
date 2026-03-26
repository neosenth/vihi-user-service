package presence

import (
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
	Ready     *ReadyEvent
	Snapshot  []Entry
	Keepalive *KeepaliveEvent
}

type ReadyEvent struct {
	SessionID    string
	ServerTimeMs int64
}

type KeepaliveEvent struct {
	ServerTimeMs int64
}

type invalidationMessage struct {
	UserIDs []string `json:"user_ids"`
}
