package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"
)

// SearchImproved performs improved search using full-text search and trigram indexes
// This method provides better performance and relevance ranking compared to the basic ILIKE search
func (r *userRepository) SearchImproved(ctx context.Context, searchQuery string, limit, offset int) ([]*models.User, int64, error) {
	if len(searchQuery) < 2 {
		return nil, 0, errutil.ErrInvalidArgument
	}

	// Normalize query
	searchQuery = strings.TrimSpace(searchQuery)
	searchPattern := "%" + searchQuery + "%"

	// Prepare full-text search query
	// Replace special characters and join with AND operator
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

	// Count query using full-text search (faster and more accurate)
	countQuery := `
		SELECT COUNT(*) FROM users 
		WHERE (
			to_tsvector('english', 
				COALESCE(username, '') || ' ' || 
				COALESCE(first_name, '') || ' ' || 
				COALESCE(last_name, '') || ' ' ||
				COALESCE(bio, '')
			) @@ to_tsquery('english', $1)
			OR username ILIKE $2
			OR first_name ILIKE $2
			OR last_name ILIKE $2
		)
		AND (deletion_pending IS NULL OR deletion_pending = FALSE)
	`
	var total int64
	if err := r.db.QueryRowContext(ctx, countQuery, ftsQuery, searchPattern).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("failed to count search results: %w", err)
	}

	// Search query with relevance ranking
	// Uses full-text search for better relevance, falls back to ILIKE for partial matches
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE (
			to_tsvector('english', 
				COALESCE(username, '') || ' ' || 
				COALESCE(first_name, '') || ' ' || 
				COALESCE(last_name, '') || ' ' ||
				COALESCE(bio, '')
			) @@ to_tsquery('english', $1)
			OR username ILIKE $2
			OR first_name ILIKE $2
			OR last_name ILIKE $2
		)
		AND (deletion_pending IS NULL OR deletion_pending = FALSE)
		ORDER BY 
			-- Exact username match gets highest priority
			CASE WHEN LOWER(username) = LOWER($3) THEN 0 ELSE 1 END,
			-- Full-text search relevance
			ts_rank(to_tsvector('english', 
				COALESCE(username, '') || ' ' || 
				COALESCE(first_name, '') || ' ' || 
				COALESCE(last_name, '') || ' ' ||
				COALESCE(bio, '')
			), to_tsquery('english', $1)) DESC,
			-- Prefix match priority
			CASE WHEN username ILIKE $2 THEN 0 ELSE 1 END,
			username
		LIMIT $4 OFFSET $5
	`

	rows, err := r.db.QueryContext(ctx, query, ftsQuery, searchPattern, searchQuery, limit, offset)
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
		err := rows.Scan(
			&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
			&avatarURL, &bio,
			&firstName, &lastName, &gender, &dateOfBirth, &country,
			&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
			&user.Verified, &user.FollowerCount, &user.FollowingCount,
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
		users = append(users, user)
	}

	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("error iterating users: %w", err)
	}

	return users, total, nil
}
