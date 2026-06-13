package repository

import (
	"context"
	"database/sql"
	"errors"

	"vihi-user-service/internal/models"
)

type AppUpdatePolicyRepository interface {
	Get(ctx context.Context, platform string) (*models.AppUpdatePolicy, error)
	List(ctx context.Context) ([]*models.AppUpdatePolicy, error)
	Upsert(ctx context.Context, p *models.AppUpdatePolicy) (*models.AppUpdatePolicy, error)
}

type appUpdatePolicyRepository struct {
	db *sql.DB
}

func NewAppUpdatePolicyRepository(db *sql.DB) AppUpdatePolicyRepository {
	return &appUpdatePolicyRepository{db: db}
}

const appUpdatePolicyColumns = `platform, min_build, latest_build, latest_version_label, ` +
	`store_url, message, force_update, shorebird_enabled, block_shorebird_when_store_update, ` +
	`patch_beta_rollout_percent, check_interval_minutes, updated_at, updated_by`

type rowScanner interface {
	Scan(dest ...interface{}) error
}

func scanAppUpdatePolicy(s rowScanner) (*models.AppUpdatePolicy, error) {
	var p models.AppUpdatePolicy
	if err := s.Scan(
		&p.Platform,
		&p.MinBuild,
		&p.LatestBuild,
		&p.LatestVersionLabel,
		&p.StoreURL,
		&p.Message,
		&p.ForceUpdate,
		&p.ShorebirdEnabled,
		&p.BlockShorebirdWhenStoreUpdate,
		&p.PatchBetaRolloutPercent,
		&p.CheckIntervalMinutes,
		&p.UpdatedAt,
		&p.UpdatedBy,
	); err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *appUpdatePolicyRepository) Get(ctx context.Context, platform string) (*models.AppUpdatePolicy, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+appUpdatePolicyColumns+` FROM app_update_policies WHERE platform = $1`, platform)
	p, err := scanAppUpdatePolicy(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (r *appUpdatePolicyRepository) List(ctx context.Context) ([]*models.AppUpdatePolicy, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+appUpdatePolicyColumns+` FROM app_update_policies ORDER BY platform`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*models.AppUpdatePolicy
	for rows.Next() {
		p, err := scanAppUpdatePolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *appUpdatePolicyRepository) Upsert(ctx context.Context, p *models.AppUpdatePolicy) (*models.AppUpdatePolicy, error) {
	const q = `
		INSERT INTO app_update_policies (
			platform, min_build, latest_build, latest_version_label, store_url, message,
			force_update, shorebird_enabled, block_shorebird_when_store_update,
			patch_beta_rollout_percent, check_interval_minutes, updated_at, updated_by
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NOW(), $12)
		ON CONFLICT (platform) DO UPDATE SET
			min_build = EXCLUDED.min_build,
			latest_build = EXCLUDED.latest_build,
			latest_version_label = EXCLUDED.latest_version_label,
			store_url = EXCLUDED.store_url,
			message = EXCLUDED.message,
			force_update = EXCLUDED.force_update,
			shorebird_enabled = EXCLUDED.shorebird_enabled,
			block_shorebird_when_store_update = EXCLUDED.block_shorebird_when_store_update,
			patch_beta_rollout_percent = EXCLUDED.patch_beta_rollout_percent,
			check_interval_minutes = EXCLUDED.check_interval_minutes,
			updated_at = NOW(),
			updated_by = EXCLUDED.updated_by
		RETURNING ` + appUpdatePolicyColumns
	row := r.db.QueryRowContext(ctx, q,
		p.Platform, p.MinBuild, p.LatestBuild, p.LatestVersionLabel, p.StoreURL, p.Message,
		p.ForceUpdate, p.ShorebirdEnabled, p.BlockShorebirdWhenStoreUpdate,
		p.PatchBetaRolloutPercent, p.CheckIntervalMinutes, p.UpdatedBy,
	)
	return scanAppUpdatePolicy(row)
}
