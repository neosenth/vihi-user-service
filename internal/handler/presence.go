package handler

import (
	"context"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"vihi-user-service/internal/presence"
	"vihi-user-service/pkg/errutil"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
)

func presenceServiceOrError(ctx context.Context, service *presence.Service) (*presence.Service, error) {
	if service == nil {
		return nil, errutil.NewInternalError(ctx, "presence service unavailable")
	}
	return service, nil
}

func settingsToProto(settings presence.Settings) *userv1.ActivityStatusSettings {
	return &userv1.ActivityStatusSettings{
		ShowActivityStatus: settings.ShowActivityStatus,
	}
}

func presenceEntryToProto(entry presence.Entry) *userv1.PresenceEntry {
	lastActiveAtMs := int64(0)
	if !entry.LastActiveAt.IsZero() {
		lastActiveAtMs = entry.LastActiveAt.UnixMilli()
	}
	return &userv1.PresenceEntry{
		UserId:         entry.UserID.String(),
		State:          presenceStateToProto(entry.State),
		LastActiveAtMs: lastActiveAtMs,
	}
}

func presenceStateToProto(state presence.State) userv1.PresenceState {
	switch state {
	case presence.StateOnline:
		return userv1.PresenceState_PRESENCE_STATE_ONLINE
	case presence.StateOffline:
		return userv1.PresenceState_PRESENCE_STATE_OFFLINE
	default:
		return userv1.PresenceState_PRESENCE_STATE_UNKNOWN
	}
}

func streamEventToProto(event presence.StreamEvent) *userv1.PresenceEvent {
	switch {
	case event.Ready != nil:
		return &userv1.PresenceEvent{
			Event: &userv1.PresenceEvent_Ready{
				Ready: &userv1.Ready{
					SessionId:    event.Ready.SessionID,
					ServerTimeMs: event.Ready.ServerTimeMs,
				},
			},
		}
	case event.Pong != nil:
		return &userv1.PresenceEvent{
			Event: &userv1.PresenceEvent_Pong{
				Pong: &userv1.Pong{
					ServerTimeMs: event.Pong.ServerTimeMs,
					ClientTimeMs: event.Pong.ClientTimeMs,
				},
			},
		}
	case event.Delta != nil:
		upserts := make([]*userv1.PresenceEntry, 0, len(event.Delta.Upserts))
		for _, entry := range event.Delta.Upserts {
			upserts = append(upserts, presenceEntryToProto(entry))
		}
		removed := make([]string, 0, len(event.Delta.RemovedUserIDs))
		for _, userID := range event.Delta.RemovedUserIDs {
			removed = append(removed, userID.String())
		}
		return &userv1.PresenceEvent{
			Event: &userv1.PresenceEvent_Delta{
				Delta: &userv1.PresenceDelta{
					Upserts:        upserts,
					RemovedUserIds: removed,
				},
			},
		}
	default:
		entries := make([]*userv1.PresenceEntry, 0, len(event.Snapshot))
		for _, entry := range event.Snapshot {
			entries = append(entries, presenceEntryToProto(entry))
		}
		return &userv1.PresenceEvent{
			Event: &userv1.PresenceEvent_Snapshot{
				Snapshot: &userv1.PresenceSnapshot{
					Entries: entries,
				},
			},
		}
	}
}

func parsePresenceUserIDs(rawIDs []string) ([]uuid.UUID, error) {
	unique := make([]uuid.UUID, 0, len(rawIDs))
	seen := make(map[uuid.UUID]struct{}, len(rawIDs))
	for _, rawID := range rawIDs {
		if rawID == "" {
			continue
		}
		userID, err := uuid.Parse(rawID)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		if _, exists := seen[userID]; exists {
			continue
		}
		seen[userID] = struct{}{}
		unique = append(unique, userID)
	}
	return unique, nil
}
