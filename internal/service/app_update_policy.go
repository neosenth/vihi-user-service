package service

import (
	"context"
	"strings"

	userv1 "git.xsenth.com/neosenth/vihi-gen-go/user/v1"

	"vihi-user-service/internal/models"
	"vihi-user-service/internal/repository"
)

// Server-side constants for the delivery/cosmetic knobs that used to be
// admin-configurable. They're no longer stored per-platform; the client gets
// these fixed values so its behavior is unchanged:
//   - Shorebird patches stay enabled and keep flowing (managed in Shorebird's
//     own console, not here).
//   - A full store update still takes precedence over a patch.
//   - StoreUrl is empty: iOS self-discovers via the App Store lookup, Android
//     deep-links by package name.
const (
	defaultShorebirdEnabled      = true
	defaultBlockShorebirdOnStore = true
	defaultCheckIntervalMinutes  = 15
	defaultPolicyVersion         = "v1"
)

// AppUpdatePolicyService owns the server-authoritative app update policy.
type AppUpdatePolicyService struct {
	repo repository.AppUpdatePolicyRepository
}

func NewAppUpdatePolicyService(repo repository.AppUpdatePolicyRepository) *AppUpdatePolicyService {
	return &AppUpdatePolicyService{repo: repo}
}

// ResolveAppConfig computes the update directive for the caller's platform+build.
// REQUIRED when force_update or build < min_build; OPTIONAL when build < latest_build;
// otherwise NONE. Unknown/unconfigured platforms resolve to NONE (fail open).
func (s *AppUpdatePolicyService) ResolveAppConfig(ctx context.Context, platform string, build int64) (*userv1.GetAppConfigResponse, error) {
	p, err := s.repo.Get(ctx, strings.ToLower(strings.TrimSpace(platform)))
	if err != nil {
		return nil, err
	}
	if p == nil {
		return appConfigResponse(userv1.AppUpdateState_APP_UPDATE_STATE_NONE), nil
	}

	state := userv1.AppUpdateState_APP_UPDATE_STATE_NONE
	switch {
	case p.ForceUpdate || (p.MinBuild > 0 && build < p.MinBuild):
		state = userv1.AppUpdateState_APP_UPDATE_STATE_REQUIRED
	case p.LatestBuild > 0 && build < p.LatestBuild:
		state = userv1.AppUpdateState_APP_UPDATE_STATE_OPTIONAL
	}

	return appConfigResponse(state), nil
}

// appConfigResponse builds the public response: the computed directive plus the
// fixed delivery/cosmetic defaults (no longer admin-configurable).
func appConfigResponse(state userv1.AppUpdateState) *userv1.GetAppConfigResponse {
	return &userv1.GetAppConfigResponse{
		UpdateState:                   state,
		ShorebirdEnabled:              defaultShorebirdEnabled,
		BlockShorebirdWhenStoreUpdate: defaultBlockShorebirdOnStore,
		CheckIntervalMinutes:          defaultCheckIntervalMinutes,
		PolicyVersion:                 defaultPolicyVersion,
	}
}

func (s *AppUpdatePolicyService) List(ctx context.Context) ([]*models.AppUpdatePolicy, error) {
	return s.repo.List(ctx)
}

func (s *AppUpdatePolicyService) Upsert(ctx context.Context, p *models.AppUpdatePolicy) (*models.AppUpdatePolicy, error) {
	return s.repo.Upsert(ctx, p)
}
