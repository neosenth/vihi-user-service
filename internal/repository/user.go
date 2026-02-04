package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	"github.com/google/uuid"
)

type UserRepository interface {
	Create(ctx context.Context, user *models.User) error
	GetByID(ctx context.Context, id uuid.UUID) (*models.User, error)
	GetByEmail(ctx context.Context, email string) (*models.User, error)
	GetByUsername(ctx context.Context, username string) (*models.User, error)
	GetByPhone(ctx context.Context, phone string) (*models.User, error)
	GetByGoogleID(ctx context.Context, googleID string) (*models.User, error)
	Update(ctx context.Context, user *models.User) error
	UpdatePassword(ctx context.Context, userID uuid.UUID, passwordHash string) error
	UpdateRole(ctx context.Context, userID uuid.UUID, role string) error
	Delete(ctx context.Context, id uuid.UUID) error
	List(ctx context.Context, limit, offset int) ([]*models.User, error)
	Count(ctx context.Context) (int64, error)
	// New methods
	Search(ctx context.Context, query string, limit, offset int) ([]*models.User, int64, error)
	SearchImproved(ctx context.Context, query string, limit, offset int) ([]*models.User, int64, error) // Enhanced search with FTS and trigram
	ExistsEmail(ctx context.Context, email string) (bool, error)
	ExistsUsername(ctx context.Context, username string) (bool, error)
	ExistsPhone(ctx context.Context, phone string) (bool, error)
	GetByRole(ctx context.Context, role string, limit, offset int) ([]*models.User, int64, error)
	Ban(ctx context.Context, userID, bannedBy uuid.UUID, reason string, until *time.Time) error
	Unban(ctx context.Context, userID uuid.UUID) error
	UnlinkGoogle(ctx context.Context, userID uuid.UUID) error
	MarkVerified(ctx context.Context, userID uuid.UUID) error
	SetDeletionPending(ctx context.Context, userID uuid.UUID, scheduledAt time.Time) error
	CancelDeletion(ctx context.Context, userID uuid.UUID) error
}

type userRepository struct {
	db *sql.DB
}

func NewUserRepository(db *sql.DB) UserRepository {
	return &userRepository{db: db}
}

func (r *userRepository) Create(ctx context.Context, user *models.User) error {
	// Set default role if not specified
	if user.Role == "" {
		user.Role = models.RoleUser
	}

	query := `
		INSERT INTO users (id, username, email, phone, password_hash, role,
		                   avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		                   auth_provider, google_id, last_username_change, username_change_count, verified)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
	`
	_, err := r.db.ExecContext(ctx, query,
		user.ID, user.Username, user.Email, user.Phone, user.PasswordHash, user.Role,
		user.AvatarURL, user.Bio,
		user.FirstName, user.LastName, user.Gender, user.DateOfBirth, user.Country,
		user.AuthProvider, user.GoogleID, user.LastUsernameChange, user.UsernameChangeCount,
		user.Verified,
	)
	return err
}

func (r *userRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE id = $1
	`
	user := &models.User{}
	var email, phone, passwordHash, avatarURL, bio, googleID sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth sql.NullTime
	var lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.FollowerCount, &user.FollowingCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	assignNullableStrings(user, email, phone, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
	if dateOfBirth.Valid {
		user.DateOfBirth = &dateOfBirth.Time
	}
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	return user, nil
}

// Helper function to assign nullable strings to user
func assignNullableStrings(user *models.User, email, phone, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country sql.NullString) {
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
}

func (r *userRepository) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE LOWER(email) = LOWER($1)
	`
	user := &models.User{}
	var emailVal, phone, passwordHash, avatarURL, bio, googleID sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth, lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, email).Scan(
		&user.ID, &user.Username, &emailVal, &phone, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.FollowerCount, &user.FollowingCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	assignNullableStrings(user, emailVal, phone, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
	if dateOfBirth.Valid {
		user.DateOfBirth = &dateOfBirth.Time
	}
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	return user, nil
}

func (r *userRepository) GetByUsername(ctx context.Context, username string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE username = $1
	`
	user := &models.User{}
	var email, phone, passwordHash, avatarURL, bio, googleID sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth, lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, username).Scan(
		&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.FollowerCount, &user.FollowingCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	assignNullableStrings(user, email, phone, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
	if dateOfBirth.Valid {
		user.DateOfBirth = &dateOfBirth.Time
	}
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	return user, nil
}

func (r *userRepository) GetByPhone(ctx context.Context, phone string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE phone = $1
	`
	user := &models.User{}
	var email, phoneVal, passwordHash, avatarURL, bio, googleID sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth, lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, phone).Scan(
		&user.ID, &user.Username, &email, &phoneVal, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.FollowerCount, &user.FollowingCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	assignNullableStrings(user, email, phoneVal, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
	if dateOfBirth.Valid {
		user.DateOfBirth = &dateOfBirth.Time
	}
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	return user, nil
}

func (r *userRepository) GetByGoogleID(ctx context.Context, googleID string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE google_id = $1
	`
	user := &models.User{}
	var email, phone, passwordHash, avatarURL, bio, googleIDVal sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth, lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, googleID).Scan(
		&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleIDVal, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.FollowerCount, &user.FollowingCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	assignNullableStrings(user, email, phone, passwordHash, avatarURL, bio, googleIDVal, firstName, lastName, gender, country)
	if dateOfBirth.Valid {
		user.DateOfBirth = &dateOfBirth.Time
	}
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	return user, nil
}

func (r *userRepository) Update(ctx context.Context, user *models.User) error {
	query := `
		UPDATE users
		SET username = $2, email = $3, phone = $4, avatar_url = $5, bio = $6,
		    first_name = $7, last_name = $8, gender = $9, date_of_birth = $10, country = $11,
		    auth_provider = $12, google_id = $13,
		    last_username_change = $14, username_change_count = $15, verified = $16, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	_, err := r.db.ExecContext(ctx, query,
		user.ID, user.Username, user.Email, user.Phone, user.AvatarURL, user.Bio,
		user.FirstName, user.LastName, user.Gender, user.DateOfBirth, user.Country,
		user.AuthProvider, user.GoogleID,
		user.LastUsernameChange, user.UsernameChangeCount,
		user.Verified,
	)
	return err
}

func (r *userRepository) UpdatePassword(ctx context.Context, userID uuid.UUID, passwordHash string) error {
	query := `
		UPDATE users
		SET password_hash = $2, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, userID, passwordHash)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) UpdateRole(ctx context.Context, userID uuid.UUID, role string) error {
	query := `
		UPDATE users
		SET role = $2, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, userID, role)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) Delete(ctx context.Context, id uuid.UUID) error {
	query := `DELETE FROM users WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id)
	return err
}

func (r *userRepository) List(ctx context.Context, limit, offset int) ([]*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, follower_count, following_count,
		       created_at, updated_at
		FROM users
		ORDER BY created_at DESC
		LIMIT $1 OFFSET $2
	`
	rows, err := r.db.QueryContext(ctx, query, limit, offset)
	if err != nil {
		return nil, err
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
			return nil, err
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
	return users, rows.Err()
}

func (r *userRepository) Count(ctx context.Context) (int64, error) {
	query := `SELECT COUNT(*) FROM users`
	var count int64
	err := r.db.QueryRowContext(ctx, query).Scan(&count)
	return count, err
}

func (r *userRepository) Search(ctx context.Context, searchQuery string, limit, offset int) ([]*models.User, int64, error) {
	// Use ILIKE for case-insensitive search on username, first_name, last_name
	searchPattern := "%" + searchQuery + "%"

	countQuery := `
		SELECT COUNT(*) FROM users 
		WHERE username ILIKE $1 OR first_name ILIKE $1 OR last_name ILIKE $1
	`
	var total int64
	if err := r.db.QueryRowContext(ctx, countQuery, searchPattern).Scan(&total); err != nil {
		return nil, 0, err
	}

	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE username ILIKE $1 OR first_name ILIKE $1 OR last_name ILIKE $1
		ORDER BY 
			CASE WHEN username ILIKE $1 THEN 0 ELSE 1 END,
			username
		LIMIT $2 OFFSET $3
	`
	rows, err := r.db.QueryContext(ctx, query, searchPattern, limit, offset)
	if err != nil {
		return nil, 0, err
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
			return nil, 0, err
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
	return users, total, rows.Err()
}

func (r *userRepository) ExistsEmail(ctx context.Context, email string) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM users WHERE LOWER(email) = LOWER($1))`
	var exists bool
	err := r.db.QueryRowContext(ctx, query, email).Scan(&exists)
	return exists, err
}

func (r *userRepository) ExistsUsername(ctx context.Context, username string) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM users WHERE username = $1)`
	var exists bool
	err := r.db.QueryRowContext(ctx, query, username).Scan(&exists)
	return exists, err
}

func (r *userRepository) ExistsPhone(ctx context.Context, phone string) (bool, error) {
	query := `SELECT EXISTS(SELECT 1 FROM users WHERE phone = $1)`
	var exists bool
	err := r.db.QueryRowContext(ctx, query, phone).Scan(&exists)
	return exists, err
}

func (r *userRepository) GetByRole(ctx context.Context, role string, limit, offset int) ([]*models.User, int64, error) {
	countQuery := `SELECT COUNT(*) FROM users WHERE role = $1`
	var total int64
	if err := r.db.QueryRowContext(ctx, countQuery, role).Scan(&total); err != nil {
		return nil, 0, err
	}

	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE role = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`
	rows, err := r.db.QueryContext(ctx, query, role, limit, offset)
	if err != nil {
		return nil, 0, err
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
			return nil, 0, err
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
	return users, total, rows.Err()
}

func (r *userRepository) Ban(ctx context.Context, userID, bannedBy uuid.UUID, reason string, until *time.Time) error {
	query := `
		UPDATE users
		SET is_banned = TRUE, ban_reason = $2, banned_until = $3, 
		    banned_at = CURRENT_TIMESTAMP, banned_by = $4, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, userID, reason, until, bannedBy)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) Unban(ctx context.Context, userID uuid.UUID) error {
	query := `
		UPDATE users
		SET is_banned = FALSE, ban_reason = NULL, banned_until = NULL, 
		    banned_at = NULL, banned_by = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, userID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) UnlinkGoogle(ctx context.Context, userID uuid.UUID) error {
	query := `
		UPDATE users
		SET google_id = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, userID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) SetDeletionPending(ctx context.Context, userID uuid.UUID, scheduledAt time.Time) error {
	query := `
		UPDATE users
		SET deletion_pending = TRUE, deletion_scheduled_at = $2, 
		    deletion_requested_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, userID, scheduledAt)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) CancelDeletion(ctx context.Context, userID uuid.UUID) error {
	query := `
		UPDATE users
		SET deletion_pending = FALSE, deletion_scheduled_at = NULL, 
		    deletion_requested_at = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, userID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) MarkVerified(ctx context.Context, userID uuid.UUID) error {
	query := `
		UPDATE users
		SET verified = TRUE, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, userID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}
