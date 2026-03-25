package repository

import (
	"context"
	"database/sql"
	"time"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type FollowRepository interface {
	Create(ctx context.Context, follow *models.Follow) error
	Delete(ctx context.Context, followerID, followingID uuid.UUID) (*models.Follow, error)
	GetFollowers(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, error)
	GetFollowing(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, error)
	IsFollowing(ctx context.Context, followerID, followingID uuid.UUID) (bool, error)
	IsFollowingBatch(ctx context.Context, followerID uuid.UUID, followingIDs []uuid.UUID) (map[uuid.UUID]bool, error)
	CountFollowers(ctx context.Context, userID uuid.UUID) (int64, error)
	CountFollowing(ctx context.Context, userID uuid.UUID) (int64, error)
}

type followRepository struct {
	db *sql.DB
}

func NewFollowRepository(db *sql.DB) FollowRepository {
	return &followRepository{db: db}
}

func (r *followRepository) Create(ctx context.Context, follow *models.Follow) error {
	insertQuery := `
		INSERT INTO follows (follower_id, following_id, created_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (follower_id, following_id) DO NOTHING
		RETURNING created_at
	`
	var createdAt time.Time
	err := r.db.QueryRowContext(ctx, insertQuery, follow.FollowerID, follow.FollowingID, follow.CreatedAt).Scan(&createdAt)
	if err == nil {
		follow.CreatedAt = createdAt
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}

	selectQuery := `
		SELECT created_at
		FROM follows
		WHERE follower_id = $1 AND following_id = $2
	`
	if err := r.db.QueryRowContext(ctx, selectQuery, follow.FollowerID, follow.FollowingID).Scan(&createdAt); err != nil {
		return err
	}
	follow.CreatedAt = createdAt
	return nil
}

func (r *followRepository) Delete(ctx context.Context, followerID, followingID uuid.UUID) (*models.Follow, error) {
	query := `
		DELETE FROM follows
		WHERE follower_id = $1 AND following_id = $2
		RETURNING created_at
	`
	var createdAt time.Time
	if err := r.db.QueryRowContext(ctx, query, followerID, followingID).Scan(&createdAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	return &models.Follow{
		FollowerID:  followerID,
		FollowingID: followingID,
		CreatedAt:   createdAt,
	}, nil
}

func (r *followRepository) GetFollowers(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, error) {
	query := `
		SELECT u.id, u.username, u.email, u.phone, u.password_hash, u.role,
		       u.avatar_url, u.bio, u.created_at, u.updated_at
		FROM follows f
		JOIN users u ON f.follower_id = u.id
		WHERE f.following_id = $1
		ORDER BY f.created_at DESC
		LIMIT $2 OFFSET $3
	`
	rows, err := r.db.QueryContext(ctx, query, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []*models.User
	for rows.Next() {
		user := &models.User{}
		err := rows.Scan(
			&user.ID, &user.Username, &user.Email, &user.Phone, &user.PasswordHash, &user.Role,
			&user.AvatarURL, &user.Bio,
			&user.CreatedAt, &user.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (r *followRepository) GetFollowing(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, error) {
	query := `
		SELECT u.id, u.username, u.email, u.phone, u.password_hash, u.role,
		       u.avatar_url, u.bio, u.created_at, u.updated_at
		FROM follows f
		JOIN users u ON f.following_id = u.id
		WHERE f.follower_id = $1
		ORDER BY f.created_at DESC
		LIMIT $2 OFFSET $3
	`
	rows, err := r.db.QueryContext(ctx, query, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []*models.User
	for rows.Next() {
		user := &models.User{}
		err := rows.Scan(
			&user.ID, &user.Username, &user.Email, &user.Phone, &user.PasswordHash, &user.Role,
			&user.AvatarURL, &user.Bio,
			&user.CreatedAt, &user.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (r *followRepository) IsFollowing(ctx context.Context, followerID, followingID uuid.UUID) (bool, error) {
	query := `
		SELECT EXISTS(
			SELECT 1 FROM follows 
			WHERE follower_id = $1 AND following_id = $2
		)
	`
	var exists bool
	err := r.db.QueryRowContext(ctx, query, followerID, followingID).Scan(&exists)
	return exists, err
}

func (r *followRepository) IsFollowingBatch(ctx context.Context, followerID uuid.UUID, followingIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	result := make(map[uuid.UUID]bool, len(followingIDs))
	for _, id := range followingIDs {
		result[id] = false
	}
	if len(followingIDs) == 0 {
		return result, nil
	}
	query := `
		SELECT following_id FROM follows
		WHERE follower_id = $1 AND following_id = ANY($2::uuid[])
	`
	rows, err := r.db.QueryContext(ctx, query, followerID, pq.Array(followingIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}

func (r *followRepository) CountFollowers(ctx context.Context, userID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM follows WHERE following_id = $1`
	var count int64
	err := r.db.QueryRowContext(ctx, query, userID).Scan(&count)
	return count, err
}

func (r *followRepository) CountFollowing(ctx context.Context, userID uuid.UUID) (int64, error) {
	query := `SELECT COUNT(*) FROM follows WHERE follower_id = $1`
	var count int64
	err := r.db.QueryRowContext(ctx, query, userID).Scan(&count)
	return count, err
}
