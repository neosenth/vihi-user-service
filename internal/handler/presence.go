package handler

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"vihi-user-service/internal/presence"
	"vihi-user-service/pkg/errutil"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"
	"git.xsenth.com/neosenth/vihi-gen-go/user/v1/userv1connect"
)

const presenceKeepaliveInterval = 25 * time.Second

type PresenceHandler struct {
	userv1connect.UnimplementedPresenceServiceHandler
	service *presence.Service
}

func NewPresenceHandler(service *presence.Service) *PresenceHandler {
	return &PresenceHandler{service: service}
}

func (h *PresenceHandler) GetActivityStatusSettings(
	ctx context.Context,
	req *connect.Request[userv1.GetActivityStatusSettingsRequest],
) (*connect.Response[userv1.GetActivityStatusSettingsResponse], error) {
	_ = req
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := h.service.GetActivityStatusSettings(ctx, userID)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}
	return connect.NewResponse(&userv1.GetActivityStatusSettingsResponse{
		Settings: settingsToProto(settings),
	}), nil
}

func (h *PresenceHandler) UpdateActivityStatusSettings(
	ctx context.Context,
	req *connect.Request[userv1.UpdateActivityStatusSettingsRequest],
) (*connect.Response[userv1.UpdateActivityStatusSettingsResponse], error) {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	show := true
	if req.Msg.Settings != nil {
		show = req.Msg.Settings.ShowActivityStatus
	}
	settings, err := h.service.UpdateActivityStatusSettings(ctx, userID, show)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}
	return connect.NewResponse(&userv1.UpdateActivityStatusSettingsResponse{
		Settings: settingsToProto(settings),
	}), nil
}

func (h *PresenceHandler) PresenceStream(
	ctx context.Context,
	stream *connect.BidiStream[userv1.PresenceCommand, userv1.PresenceEvent],
) error {
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return err
	}
	sessionID := uuid.NewString()
	if err := h.service.StartSession(ctx, userID, sessionID); err != nil {
		return errutil.NewInternalError(ctx, err.Error())
	}

	sub := h.service.RegisterSubscriber(userID, sessionID)
	h.service.SendReady(sub, sessionID)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for event := range sub.Send() {
			if err := stream.Send(streamEventToProto(event)); err != nil {
				return
			}
		}
	}()

	keepaliveTicker := time.NewTicker(presenceKeepaliveInterval)
	keepaliveStop := make(chan struct{})
	go func() {
		defer keepaliveTicker.Stop()
		for {
			select {
			case <-keepaliveStop:
				return
			case <-keepaliveTicker.C:
				h.service.SendKeepalive(sub)
			}
		}
	}()

	defer func() {
		close(keepaliveStop)
		h.service.UnregisterSubscriber(sub)
		<-done
		detachedCtx := context.WithoutCancel(ctx)
		_ = h.service.EndSession(detachedCtx, userID, sessionID)
	}()

	for {
		command, err := stream.Receive()
		if err != nil {
			return err
		}

		switch payload := command.Command.(type) {
		case *userv1.PresenceCommand_Heartbeat:
			if heartbeatErr := h.service.Heartbeat(ctx, userID, sessionID); heartbeatErr != nil {
				return errutil.NewInternalError(ctx, heartbeatErr.Error())
			}
			_ = payload
		case *userv1.PresenceCommand_WatchReplace:
			ids, parseErr := parsePresenceUserIDs(payload.WatchReplace.GetUserIds())
			if parseErr != nil {
				return parseErr
			}
			if replaceErr := h.service.ReplaceWatchSet(ctx, sub, ids); replaceErr != nil {
				return errutil.NewInternalError(ctx, replaceErr.Error())
			}
		case *userv1.PresenceCommand_WatchAdd:
			ids, parseErr := parsePresenceUserIDs(payload.WatchAdd.GetUserIds())
			if parseErr != nil {
				return parseErr
			}
			if addErr := h.service.AddWatched(ctx, sub, ids); addErr != nil {
				return errutil.NewInternalError(ctx, addErr.Error())
			}
		case *userv1.PresenceCommand_WatchRemove:
			ids, parseErr := parsePresenceUserIDs(payload.WatchRemove.GetUserIds())
			if parseErr != nil {
				return parseErr
			}
			if removeErr := h.service.RemoveWatched(ctx, sub, ids); removeErr != nil {
				return errutil.NewInternalError(ctx, removeErr.Error())
			}
		default:
			continue
		}
	}
}

type InternalPresenceHandler struct {
	userv1connect.UnimplementedInternalPresenceServiceHandler
	service *presence.Service
}

func NewInternalPresenceHandler(service *presence.Service) *InternalPresenceHandler {
	return &InternalPresenceHandler{service: service}
}

func (h *InternalPresenceHandler) GetPresenceEntries(
	ctx context.Context,
	req *connect.Request[userv1.GetPresenceEntriesRequest],
) (*connect.Response[userv1.GetPresenceEntriesResponse], error) {
	userIDs, err := parsePresenceUserIDs(req.Msg.GetUserIds())
	if err != nil {
		return nil, err
	}
	entries, err := h.service.GetRawPresenceEntries(ctx, userIDs)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}

	protoEntries := make([]*userv1.PresenceEntry, 0, len(entries))
	for _, entry := range entries {
		protoEntries = append(protoEntries, presenceEntryToProto(entry))
	}
	return connect.NewResponse(&userv1.GetPresenceEntriesResponse{
		Entries: protoEntries,
	}), nil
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
	case event.Keepalive != nil:
		return &userv1.PresenceEvent{
			Event: &userv1.PresenceEvent_Keepalive{
				Keepalive: &userv1.Keepalive{
					ServerTimeMs: event.Keepalive.ServerTimeMs,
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
