package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"
)

// SearchImproved performs improved search using full-text search, ILIKE, and pg_trgm similarity.
// Trigram similarity provides fuzzy/typo-tolerant matching (e.g. "jhon" matches "john").
const similarityThreshold = 0.2

func (r *userRepository) SearchImproved(ctx context.Context, searchQuery string, limit, offset int) ([]*models.User, int64, error) {
	if len(searchQuery) < 2 {
		return nil, 0, errutil.ErrInvalidArgument
	}

	// Normalize query
	searchQuery = strings.TrimSpace(searchQuery)
	searchPattern := "%" + searchQuery + "%"

	// Prepare full-text search query (skip FTS when empty after sanitization to avoid to_tsquery errors)
	replacer := strings.NewReplacer(
		"&", "",
		"|", "",
		"!", "",
		"(", "",
		")", "",
		":", "",
		"*", "",
		"'", "",
	)
	sanitized := replacer.Replace(searchQuery)
	ftsQuery := strings.Join(strings.Fields(sanitized), " & ")

	// WHERE: (FTS when query has tokens) OR ILIKE OR trigram similarity for fuzzy match
	countQuery := `
		SELECT COUNT(*) FROM users 
		WHERE (
			( LENGTH($1) > 0 AND to_tsvector('english', 
				COALESCE(username, '') || ' ' || 
				COALESCE(first_name, '') || ' ' || 
				COALESCE(last_name, '') || ' ' ||
				COALESCE(bio, '')
			) @@ to_tsquery('english', $1) )
			OR username ILIKE $2
			OR first_name ILIKE $2
			OR last_name ILIKE $2
			OR bio ILIKE $2
			OR similarity(username, $3) > $4
			OR similarity(COALESCE(first_name, ''), $3) > $4
			OR similarity(COALESCE(last_name, ''), $3) > $4
		)
		AND (deletion_pending IS NULL OR deletion_pending = FALSE)
	`
	var total int64
	if err := r.db.QueryRowContext(ctx, countQuery, ftsQuery, searchPattern, searchQuery, similarityThreshold).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count search results: %w", err)
	}

	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, deletion_pending, deletion_scheduled_at, deletion_requested_at,
		       follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE (
			( LENGTH($1) > 0 AND to_tsvector('english', 
				COALESCE(username, '') || ' ' || 
				COALESCE(first_name, '') || ' ' || 
				COALESCE(last_name, '') || ' ' ||
				COALESCE(bio, '')
			) @@ to_tsquery('english', $1) )
			OR username ILIKE $2
			OR first_name ILIKE $2
			OR last_name ILIKE $2
			OR bio ILIKE $2
			OR similarity(username, $3) > $4
			OR similarity(COALESCE(first_name, ''), $3) > $4
			OR similarity(COALESCE(last_name, ''), $3) > $4
		)
		AND (deletion_pending IS NULL OR deletion_pending = FALSE)
		ORDER BY 
			CASE WHEN LOWER(username) = LOWER($3) THEN 0 ELSE 1 END,
			GREATEST(
				COALESCE(similarity(username, $3), 0),
				COALESCE(similarity(COALESCE(first_name, ''), $3), 0),
				COALESCE(similarity(COALESCE(last_name, ''), $3), 0)
			) DESC NULLS LAST,
			CASE WHEN LENGTH($1) > 0 THEN ts_rank(to_tsvector('english', 
				COALESCE(username, '') || ' ' || 
				COALESCE(first_name, '') || ' ' || 
				COALESCE(last_name, '') || ' ' ||
				COALESCE(bio, '')
			), to_tsquery('english', $1)) ELSE 0 END DESC NULLS LAST,
			-- Name/handle matches rank above bio-only mentions.
			CASE
				WHEN username ILIKE $2 OR first_name ILIKE $2 OR last_name ILIKE $2 THEN 0
				WHEN bio ILIKE $2 THEN 1
				ELSE 2
			END,
			CASE WHEN username ILIKE $2 THEN 0 ELSE 1 END,
			username
		LIMIT $5 OFFSET $6
	`

	rows, err := r.db.QueryContext(ctx, query, ftsQuery, searchPattern, searchQuery, similarityThreshold, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to search users: %w", err)
	}
	defer rows.Close()

	var users []*models.User
	for rows.Next() {
		user := &models.User{}
		var email, phone, passwordHash, avatarURL, bio, googleID sql.NullString
		var firstName, lastName, gender, country sql.NullString
		var dateOfBirth, lastUsernameChange sql.NullTime
		var deletionScheduledAt, deletionRequestedAt sql.NullTime
		err := rows.Scan(
			&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
			&avatarURL, &bio,
			&firstName, &lastName, &gender, &dateOfBirth, &country,
			&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
			&user.Verified, &user.DeletionPending, &deletionScheduledAt, &deletionRequestedAt,
			&user.FollowerCount, &user.FollowingCount,
			&user.CreatedAt, &user.UpdatedAt,
		)
		if err != nil {
			return nil, 0, fmt.Errorf("failed to scan user: %w", err)
		}
		assignNullableStrings(user, email, phone, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
		if dateOfBirth.Valid {
			user.DateOfBirth = &dateOfBirth.Time
		}
		if lastUsernameChange.Valid {
			user.LastUsernameChange = &lastUsernameChange.Time
		}
		if deletionScheduledAt.Valid {
			user.DeletionScheduledAt = &deletionScheduledAt.Time
		}
		if deletionRequestedAt.Valid {
			user.DeletionRequestedAt = &deletionRequestedAt.Time
		}
		users = append(users, user)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating users: %w", err)
	}

	return users, total, nil
}
