package repository

import (
	"context"
	"database/sql"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type BlockRepository interface {
	Create(ctx context.Context, blockerID, blockedID uuid.UUID) error
	Delete(ctx context.Context, blockerID, blockedID uuid.UUID) error
	IsBlocked(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error)
	IsBlockedEither(ctx context.Context, userID1, userID2 uuid.UUID) (bool, error)
	// GetBlockedUserIDs returns a set of user IDs that are blocked (either direction) for batch filtering
	GetBlockedUserIDs(ctx context.Context, userID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error)
	GetBlockedUsers(ctx context.Context, blockerID uuid.UUID, limit, offset int) ([]*models.User, error)
	CountBlocked(ctx context.Context, blockerID uuid.UUID) (int64, error)
}

type blockRepository struct {
	db *sql.DB
}

func NewBlockRepository(db *sql.DB) BlockRepository {
	return &blockRepository{db: db}
}

func (r *blockRepository) Create(ctx context.Context, blockerID, blockedID uuid.UUID) error {
	query := `
		INSERT INTO user_blocks (blocker_id, blocked_id)
		VALUES ($1, $2)
		ON CONFLICT (blocker_id, blocked_id) DO NOTHING
	`
	_, err := r.db.ExecContext(ctx, query, blockerID, blockedID)
	return err
}

func (r *blockRepository) Delete(ctx context.Context, blockerID, blockedID uuid.UUID) error {
	query := `DELETE FROM user_blocks WHERE blocker_id = $1 AND blocked_id = $2`
	result, err := r.db.ExecContext(ctx, query, blockerID, blockedID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *blockRepository) IsBlocked(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM user_blocks WHERE blocker_id = $1 AND blocked_id = $2)`
	var exists bool
	err := r.db.QueryRowContext(ctx, query, blockerID, blockedID).Scan(&exists)
	return exists, err
}

// IsBlockedEither checks if either user has blocked the other
func (r *blockRepository) IsBlockedEither(ctx context.Context, userID1, userID2 uuid.UUID) (bool, error) {
	query := `
		SELECT EXISTS(
			SELECT 1 FROM user_blocks 
			WHERE (blocker_id = $1 AND blocked_id = $2) 
			   OR (blocker_id = $2 AND blocked_id = $1)
		)
	`
	var exists bool
	err := r.db.QueryRowContext(ctx, query, userID1, userID2).Scan(&exists)
	return exists, err
}

// GetBlockedUserIDs returns a map of user IDs that are blocked (either direction) for batch filtering
// This is optimized for filtering search results - single query instead of N queries
func (r *blockRepository) GetBlockedUserIDs(ctx context.Context, userID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	if len(targetIDs) == 0 {
		return make(map[uuid.UUID]bool), nil
	}

	// Build the query with ANY for efficient batch lookup
	query := `
		SELECT DISTINCT 
			CASE 
				WHEN blocker_id = $1 THEN blocked_id 
				ELSE blocker_id 
			END as blocked_user_id
		FROM user_blocks 
		WHERE (blocker_id = $1 AND blocked_id = ANY($2::uuid[]))
		   OR (blocked_id = $1 AND blocker_id = ANY($2::uuid[]))
	`

	rows, err := r.db.QueryContext(ctx, query, userID, pq.Array(targetIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	blockedMap := make(map[uuid.UUID]bool)
	for rows.Next() {
		var blockedID uuid.UUID
		if err := rows.Scan(&blockedID); err != nil {
			return nil, err
		}
		blockedMap[blockedID] = true
	}

	return blockedMap, rows.Err()
}

func (r *blockRepository) GetBlockedUsers(ctx context.Context, blockerID uuid.UUID, limit, offset int) ([]*models.User, error) {
	query := `
		SELECT u.id, u.username, u.email, u.phone, u.password_hash, u.role,
		       u.avatar_url, u.bio, u.first_name, u.last_name, u.gender, u.date_of_birth, u.country,
		       u.auth_provider, u.google_id, u.last_username_change, u.username_change_count,
		       u.is_banned, u.banned_until, u.ban_reason, u.banned_at, u.banned_by,
		       u.deletion_pending, u.deletion_scheduled_at, u.deletion_requested_at,
		       u.created_at, u.updated_at
		FROM user_blocks b
		JOIN users u ON b.blocked_id = u.id
		WHERE b.blocker_id = $1
		ORDER BY b.created_at DESC
		LIMIT $2 OFFSET $3
	`
	rows, err := r.db.QueryContext(ctx, query, blockerID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []*models.User
	for rows.Next() {
		user := &models.User{}
		var email, phone, passwordHash, avatarURL, bio, googleID sql.NullString
		var firstName, lastName, gender, country, banReason sql.NullString
		var dateOfBirth, lastUsernameChange, bannedUntil, bannedAt sql.NullTime
		var deletionScheduledAt, deletionRequestedAt sql.NullTime
		var bannedBy sql.NullString

		err := rows.Scan(
			&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
			&avatarURL, &bio, &firstName, &lastName, &gender, &dateOfBirth, &country,
			&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
			&user.IsBanned, &bannedUntil, &banReason, &bannedAt, &bannedBy,
			&user.DeletionPending, &deletionScheduledAt, &deletionRequestedAt,
			&user.CreatedAt, &user.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}

		assignNullableUserFields(user, email, phone, passwordHash, avatarURL, bio, googleID,
			firstName, lastName, gender, country, banReason, bannedBy,
			dateOfBirth, lastUsernameChange, bannedUntil, bannedAt,
			deletionScheduledAt, deletionRequestedAt)
		users = append(users, user)
	}
	return users, rows.Err()
}

func (r *blockRepository) CountBlocked(ctx context.Context, blockerID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM user_blocks WHERE blocker_id = $1`
	var count int64
	err := r.db.QueryRowContext(ctx, query, blockerID).Scan(&count)
	return count, err
}

// Helper function for nullable fields
func assignNullableUserFields(user *models.User,
	email, phone, passwordHash, avatarURL, bio, googleID sql.NullString,
	firstName, lastName, gender, country, banReason, bannedBy sql.NullString,
	dateOfBirth, lastUsernameChange, bannedUntil, bannedAt sql.NullTime,
	deletionScheduledAt, deletionRequestedAt sql.NullTime) {

	if email.Valid {
		user.Email = &email.String
	}
	if phone.Valid {
		user.Phone = &phone.String
	}
	if passwordHash.Valid {
		user.PasswordHash = &passwordHash.String
	}
	if avatarURL.Valid {
		user.AvatarURL = &avatarURL.String
	}
	if bio.Valid {
		user.Bio = &bio.String
	}
	if googleID.Valid {
		user.GoogleID = &googleID.String
	}
	if firstName.Valid {
		user.FirstName = &firstName.String
	}
	if lastName.Valid {
		user.LastName = &lastName.String
	}
	if gender.Valid {
		user.Gender = &gender.String
	}
	if country.Valid {
		user.Country = &country.String
	}
	if banReason.Valid {
		user.BanReason = &banReason.String
	}
	if bannedBy.Valid {
		id, err := uuid.Parse(bannedBy.String)
		if err == nil {
			user.BannedBy = &id
		}
	}
	if dateOfBirth.Valid {
		user.DateOfBirth = &dateOfBirth.Time
	}
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	if bannedUntil.Valid {
		user.BannedUntil = &bannedUntil.Time
	}
	if bannedAt.Valid {
		user.BannedAt = &bannedAt.Time
	}
	if deletionScheduledAt.Valid {
		user.DeletionScheduledAt = &deletionScheduledAt.Time
	}
	if deletionRequestedAt.Valid {
		user.DeletionRequestedAt = &deletionRequestedAt.Time
	}
}
