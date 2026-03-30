package handler

import (
	"context"
	"errors"
	"log"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"

	"vihi-user-service/internal/middleware"
	"vihi-user-service/internal/presence"
	"vihi-user-service/pkg/errutil"
)

const presenceSessionRefreshInterval = 20 * time.Second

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
	streamSessionID := middleware.GetStreamSessionIDFromContext(ctx)
	start := time.Now()
	var streamErr error

	log.Printf("[presence-stream] open user=%s stream_session=%s", userID, streamSessionID)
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
				log.Printf(
					"[presence-stream] send loop exiting user=%s session=%s stream_session=%s err=%v",
					userID,
					sessionID,
					streamSessionID,
					err,
				)
				return
			}
		}
	}()

	sessionRefreshTicker := time.NewTicker(presenceSessionRefreshInterval)
	sessionRefreshStop := make(chan struct{})
	go func() {
		defer sessionRefreshTicker.Stop()
		for {
			select {
			case <-sessionRefreshStop:
				return
			case <-ctx.Done():
				return
			case <-sessionRefreshTicker.C:
				if touchErr := presenceService.TouchSession(ctx, userID, sessionID); touchErr != nil {
					log.Printf(
						"[presence-stream] session refresh failed user=%s session=%s stream_session=%s err=%v",
						userID,
						sessionID,
						streamSessionID,
						touchErr,
					)
				}
			}
		}
	}()

	defer func() {
		close(sessionRefreshStop)
		presenceService.UnregisterSubscriber(sub)
		<-done
		detachedCtx := context.WithoutCancel(ctx)
		_ = presenceService.EndSession(detachedCtx, userID, sessionID)
		log.Printf(
			"[presence-stream] close user=%s session=%s stream_session=%s duration=%s reason=%s",
			userID,
			sessionID,
			streamSessionID,
			time.Since(start).Round(time.Millisecond),
			presenceStreamCloseReason(streamErr, ctx.Err()),
		)
	}()

	for {
		command, err := stream.Receive()
		if err != nil {
			streamErr = err
			log.Printf(
				"[presence-stream] receive loop exiting user=%s session=%s stream_session=%s reason=%s err=%v",
				userID,
				sessionID,
				streamSessionID,
				presenceStreamCloseReason(err, ctx.Err()),
				err,
			)
			return err
		}

		switch payload := command.Command.(type) {
		case *userv1.PresenceCommand_Ping:
			if pingErr := presenceService.Ping(ctx, userID, sessionID); pingErr != nil {
				return errutil.NewInternalError(ctx, pingErr.Error())
			}
			presenceService.SendPong(sub, payload.Ping.GetClientTimeMs())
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

func presenceStreamCloseReason(streamErr, ctxErr error) string {
	switch {
	case errors.Is(streamErr, context.Canceled), errors.Is(ctxErr, context.Canceled):
		return "context_canceled"
	case errors.Is(streamErr, context.DeadlineExceeded), errors.Is(ctxErr, context.DeadlineExceeded):
		return "context_deadline_exceeded"
	case streamErr != nil:
		return "stream_error"
	default:
		return "completed"
	}
}
