package handler

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"

	"vihi-user-service/internal/presence"
	"vihi-user-service/pkg/errutil"
)

const presenceKeepaliveInterval = 25 * time.Second

func (h *UserHandler) GetActivityStatusSettings(
	ctx context.Context,
	req *connect.Request[userv1.GetActivityStatusSettingsRequest],
) (*connect.Response[userv1.GetActivityStatusSettingsResponse], error) {
	_ = req
	presenceService, err := presenceServiceOrError(ctx, h.presenceService)
	if err != nil {
		return nil, err
	}
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := presenceService.GetActivityStatusSettings(ctx, userID)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}
	return connect.NewResponse(&userv1.GetActivityStatusSettingsResponse{
		Settings: settingsToProto(settings),
	}), nil
}

func (h *UserHandler) UpdateActivityStatusSettings(
	ctx context.Context,
	req *connect.Request[userv1.UpdateActivityStatusSettingsRequest],
) (*connect.Response[userv1.UpdateActivityStatusSettingsResponse], error) {
	presenceService, err := presenceServiceOrError(ctx, h.presenceService)
	if err != nil {
		return nil, err
	}
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return nil, err
	}
	show := true
	if req.Msg.Settings != nil {
		show = req.Msg.Settings.ShowActivityStatus
	}
	settings, err := presenceService.UpdateActivityStatusSettings(ctx, userID, show)
	if err != nil {
		return nil, errutil.NewInternalError(ctx, err.Error())
	}
	return connect.NewResponse(&userv1.UpdateActivityStatusSettingsResponse{
		Settings: settingsToProto(settings),
	}), nil
}

func (h *UserHandler) PresenceStream(
	ctx context.Context,
	stream *connect.BidiStream[userv1.PresenceCommand, userv1.PresenceEvent],
) error {
	presenceService, err := presenceServiceOrError(ctx, h.presenceService)
	if err != nil {
		return err
	}
	userID, err := authUserIDFromContext(ctx)
	if err != nil {
		return err
	}
	sessionID := uuid.NewString()
	if err := presenceService.StartSession(ctx, userID, sessionID); err != nil {
		return errutil.NewInternalError(ctx, err.Error())
	}

	sub := presenceService.RegisterSubscriber(userID, sessionID)
	presenceService.SendReady(sub, sessionID)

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
				presenceService.SendKeepalive(sub)
			}
		}
	}()

	defer func() {
		close(keepaliveStop)
		presenceService.UnregisterSubscriber(sub)
		<-done
		detachedCtx := context.WithoutCancel(ctx)
		_ = presenceService.EndSession(detachedCtx, userID, sessionID)
	}()

	for {
		command, err := stream.Receive()
		if err != nil {
			return err
		}

		switch payload := command.Command.(type) {
		case *userv1.PresenceCommand_Heartbeat:
			if heartbeatErr := presenceService.Heartbeat(ctx, userID, sessionID); heartbeatErr != nil {
				return errutil.NewInternalError(ctx, heartbeatErr.Error())
			}
			_ = payload
		case *userv1.PresenceCommand_WatchReplace:
			ids, parseErr := parsePresenceUserIDs(payload.WatchReplace.GetUserIds())
			if parseErr != nil {
				return parseErr
			}
			if replaceErr := presenceService.ReplaceWatchSet(ctx, sub, ids); replaceErr != nil {
				if errors.Is(replaceErr, presence.ErrWatchLimitExceeded) {
					return connect.NewError(connect.CodeInvalidArgument, replaceErr)
				}
				return errutil.NewInternalError(ctx, replaceErr.Error())
			}
		case *userv1.PresenceCommand_WatchAdd:
			ids, parseErr := parsePresenceUserIDs(payload.WatchAdd.GetUserIds())
			if parseErr != nil {
				return parseErr
			}
			if addErr := presenceService.AddWatched(ctx, sub, ids); addErr != nil {
				if errors.Is(addErr, presence.ErrWatchLimitExceeded) {
					return connect.NewError(connect.CodeInvalidArgument, addErr)
				}
				return errutil.NewInternalError(ctx, addErr.Error())
			}
		case *userv1.PresenceCommand_WatchRemove:
			ids, parseErr := parsePresenceUserIDs(payload.WatchRemove.GetUserIds())
			if parseErr != nil {
				return parseErr
			}
			if removeErr := presenceService.RemoveWatched(ctx, sub, ids); removeErr != nil {
				return errutil.NewInternalError(ctx, removeErr.Error())
			}
		default:
			continue
		}
	}
}
