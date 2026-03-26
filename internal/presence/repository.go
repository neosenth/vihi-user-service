package presence

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) GetActivityStatusSettings(ctx context.Context, userID uuid.UUID) (Settings, error) {
	var show bool
	err := r.db.QueryRowContext(
		ctx,
		`SELECT show_activity_status FROM user_presence_settings WHERE user_id = $1`,
		userID,
	).Scan(&show)
	if err == sql.ErrNoRows {
		return Settings{ShowActivityStatus: true}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	return Settings{ShowActivityStatus: show}, nil
}

func (r *Repository) UpsertActivityStatusSettings(ctx context.Context, userID uuid.UUID, show bool) error {
	_, err := r.db.ExecContext(
		ctx,
		`
		INSERT INTO user_presence_settings (user_id, show_activity_status, updated_at)
		VALUES ($1, $2, CURRENT_TIMESTAMP)
		ON CONFLICT (user_id) DO UPDATE
		SET show_activity_status = EXCLUDED.show_activity_status,
		    updated_at = CURRENT_TIMESTAMP
		`,
		userID,
		show,
	)
	return err
}

func (r *Repository) GetActivityStatusSettingsBatch(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	result := make(map[uuid.UUID]bool, len(userIDs))
	for _, userID := range userIDs {
		result[userID] = true
	}
	if len(userIDs) == 0 {
		return result, nil
	}
	rows, err := r.db.QueryContext(
		ctx,
		`
		SELECT user_id, show_activity_status
		FROM user_presence_settings
		WHERE user_id = ANY($1::uuid[])
		`,
		pq.Array(userIDs),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var userID uuid.UUID
		var show bool
		if err := rows.Scan(&userID, &show); err != nil {
			return nil, err
		}
		result[userID] = show
	}
	return result, rows.Err()
}

func (r *Repository) UpsertPresenceState(ctx context.Context, userID uuid.UUID, lastActiveAt time.Time) error {
	_, err := r.db.ExecContext(
		ctx,
		`
		INSERT INTO user_presence_state (user_id, last_active_at, updated_at)
		VALUES ($1, $2, CURRENT_TIMESTAMP)
		ON CONFLICT (user_id) DO UPDATE
		SET last_active_at = EXCLUDED.last_active_at,
		    updated_at = CURRENT_TIMESTAMP
		`,
		userID,
		lastActiveAt.UTC(),
	)
	return err
}

func (r *Repository) GetPresenceStateBatch(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	result := make(map[uuid.UUID]time.Time, len(userIDs))
	if len(userIDs) == 0 {
		return result, nil
	}
	rows, err := r.db.QueryContext(
		ctx,
		`
		SELECT user_id, last_active_at
		FROM user_presence_state
		WHERE user_id = ANY($1::uuid[])
		`,
		pq.Array(userIDs),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var userID uuid.UUID
		var lastActiveAt time.Time
		if err := rows.Scan(&userID, &lastActiveAt); err != nil {
			return nil, err
		}
		result[userID] = lastActiveAt.UTC()
	}
	return result, rows.Err()
}

func (r *Repository) GetBlockedMap(ctx context.Context, viewerID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	result := make(map[uuid.UUID]bool, len(targetIDs))
	for _, userID := range targetIDs {
		result[userID] = false
	}
	if len(targetIDs) == 0 {
		return result, nil
	}
	rows, err := r.db.QueryContext(
		ctx,
		`
		SELECT DISTINCT
			CASE
				WHEN blocker_id = $1 THEN blocked_id
				ELSE blocker_id
			END AS blocked_user_id
		FROM user_blocks
		WHERE (blocker_id = $1 AND blocked_id = ANY($2::uuid[]))
		   OR (blocked_id = $1 AND blocker_id = ANY($2::uuid[]))
		`,
		viewerID,
		pq.Array(targetIDs),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var blockedID uuid.UUID
		if err := rows.Scan(&blockedID); err != nil {
			return nil, err
		}
		result[blockedID] = true
	}
	return result, rows.Err()
}

func (r *Repository) GetMutualFollowMap(ctx context.Context, viewerID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	result := make(map[uuid.UUID]bool, len(targetIDs))
	for _, userID := range targetIDs {
		result[userID] = false
	}
	if len(targetIDs) == 0 {
		return result, nil
	}
	rows, err := r.db.QueryContext(
		ctx,
		`
		SELECT candidate.user_id
		FROM unnest($2::uuid[]) AS candidate(user_id)
		WHERE EXISTS (
			SELECT 1
			FROM follows f1
			WHERE f1.follower_id = $1
			  AND f1.following_id = candidate.user_id
		)
		AND EXISTS (
			SELECT 1
			FROM follows f2
			WHERE f2.follower_id = candidate.user_id
			  AND f2.following_id = $1
		)
		`,
		viewerID,
		pq.Array(targetIDs),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var userID uuid.UUID
		if err := rows.Scan(&userID); err != nil {
			return nil, err
		}
		result[userID] = true
	}
	return result, rows.Err()
}
