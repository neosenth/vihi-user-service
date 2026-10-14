package repository

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type UserRepository interface {
	Create(ctx context.Context, user *models.User) error
	GetByID(ctx context.Context, id uuid.UUID) (*models.User, error)
	GetByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]*models.User, error)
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
	ListForStaff(ctx context.Context, query, role string, banned, deletionPending *bool, limit, offset int) ([]*models.User, int64, error)
	StatsForStaff(ctx context.Context, since time.Time) (totalUsers, newUsers, bannedUsers int64, err error)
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
	GetDeletionJobByUser(ctx context.Context, userID uuid.UUID) (*models.AccountDeletionJob, error)
	ListDueDeletionJobs(ctx context.Context, now time.Time, limit int) ([]*models.AccountDeletionJob, error)
	MarkDeletionJobPurgeRequested(ctx context.Context, jobID uuid.UUID) error
	MarkDeletionTaskRunning(ctx context.Context, jobID uuid.UUID, serviceName string) error
	MarkDeletionTaskCompleted(ctx context.Context, jobID uuid.UUID, serviceName string) error
	MarkDeletionTaskFailed(ctx context.Context, jobID uuid.UUID, serviceName, message string) error
	AllDeletionTasksCompleted(ctx context.Context, jobID uuid.UUID) (bool, error)
	ListAccountDeletionMediaURLs(ctx context.Context, userID uuid.UUID) ([]string, error)
	PurgeUserLocalData(ctx context.Context, userID uuid.UUID) error
	FinalizeDeletionJob(ctx context.Context, jobID uuid.UUID) error
}

type userRepository struct {
	db *sql.DB
}

var accountDeletionTaskServices = []string{
	"user",
	"content",
	"video",
	"interaction",
	"chat",
	"booking",
	"verification",
	"notification",
	"feed",
	"search",
	"link_service",
	"ai",
	"localization",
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

// userColumns is the canonical users SELECT list; column order MUST match scanUser.
const userColumns = `id, username, email, phone, password_hash, role,
	avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
	auth_provider, google_id, last_username_change, username_change_count,
	verified, is_banned, banned_until, ban_reason, banned_at, banned_by,
	deletion_pending, deletion_scheduled_at, deletion_requested_at,
	follower_count, following_count, created_at, updated_at`

type userRowScanner interface {
	Scan(dest ...any) error
}

// scanUser materialises one users row (column order must match userColumns).
func scanUser(sc userRowScanner) (*models.User, error) {
	user := &models.User{}
	var email, phone, passwordHash, avatarURL, bio, googleID sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth, lastUsernameChange sql.NullTime
	var deletionScheduledAt, deletionRequestedAt sql.NullTime
	var bannedUntil, bannedAt sql.NullTime
	var banReason, bannedBy sql.NullString
	if err := sc.Scan(
		&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.IsBanned, &bannedUntil, &banReason, &bannedAt, &bannedBy,
		&user.DeletionPending, &deletionScheduledAt, &deletionRequestedAt,
		&user.FollowerCount, &user.FollowingCount,
		&user.CreatedAt, &user.UpdatedAt,
	); err != nil {
		return nil, err
	}
	assignNullableStrings(user, email, phone, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
	assignBanFields(user, bannedUntil, bannedAt, banReason, bannedBy)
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
	return user, nil
}

func (r *userRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	user, err := scanUser(r.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	return user, nil
}

// GetByIDs batch-loads users by id in a single query (avoids N+1 in callers
// such as ListProvidersForService). Missing ids are simply absent from the map.
func (r *userRepository) GetByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]*models.User, error) {
	result := make(map[uuid.UUID]*models.User, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ANY($1::uuid[])`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		result[u.ID] = u
	}
	return result, rows.Err()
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

func assignBanFields(user *models.User, bannedUntil, bannedAt sql.NullTime, banReason sql.NullString, bannedBy sql.NullString) {
	if bannedUntil.Valid {
		user.BannedUntil = &bannedUntil.Time
	}
	if banReason.Valid {
		user.BanReason = &banReason.String
	}
	if bannedAt.Valid {
		user.BannedAt = &bannedAt.Time
	}
	if bannedBy.Valid {
		if parsed, err := uuid.Parse(bannedBy.String); err == nil {
			user.BannedBy = &parsed
		}
	}
}

func (r *userRepository) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, is_banned, banned_until, ban_reason, banned_at, banned_by,
		       deletion_pending, deletion_scheduled_at, deletion_requested_at,
		       follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE LOWER(email) = LOWER($1)
	`
	user := &models.User{}
	var emailVal, phone, passwordHash, avatarURL, bio, googleID sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth, lastUsernameChange sql.NullTime
	var deletionScheduledAt, deletionRequestedAt sql.NullTime
	var bannedUntil, bannedAt sql.NullTime
	var banReason, bannedBy sql.NullString
	err := r.db.QueryRowContext(ctx, query, email).Scan(
		&user.ID, &user.Username, &emailVal, &phone, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.IsBanned, &bannedUntil, &banReason, &bannedAt, &bannedBy,
		&user.DeletionPending, &deletionScheduledAt, &deletionRequestedAt,
		&user.FollowerCount, &user.FollowingCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	assignNullableStrings(user, emailVal, phone, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
	assignBanFields(user, bannedUntil, bannedAt, banReason, bannedBy)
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
	return user, nil
}

func (r *userRepository) GetByUsername(ctx context.Context, username string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, is_banned, banned_until, ban_reason, banned_at, banned_by,
		       deletion_pending, deletion_scheduled_at, deletion_requested_at,
		       follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE username = $1
	`
	user := &models.User{}
	var email, phone, passwordHash, avatarURL, bio, googleID sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth, lastUsernameChange sql.NullTime
	var deletionScheduledAt, deletionRequestedAt sql.NullTime
	var bannedUntil, bannedAt sql.NullTime
	var banReason, bannedBy sql.NullString
	err := r.db.QueryRowContext(ctx, query, username).Scan(
		&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.IsBanned, &bannedUntil, &banReason, &bannedAt, &bannedBy,
		&user.DeletionPending, &deletionScheduledAt, &deletionRequestedAt,
		&user.FollowerCount, &user.FollowingCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	assignNullableStrings(user, email, phone, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
	assignBanFields(user, bannedUntil, bannedAt, banReason, bannedBy)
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
	return user, nil
}

func (r *userRepository) GetByPhone(ctx context.Context, phone string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, is_banned, banned_until, ban_reason, banned_at, banned_by,
		       deletion_pending, deletion_scheduled_at, deletion_requested_at,
		       follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE phone = $1
	`
	user := &models.User{}
	var email, phoneVal, passwordHash, avatarURL, bio, googleID sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth, lastUsernameChange sql.NullTime
	var deletionScheduledAt, deletionRequestedAt sql.NullTime
	var bannedUntil, bannedAt sql.NullTime
	var banReason, bannedBy sql.NullString
	err := r.db.QueryRowContext(ctx, query, phone).Scan(
		&user.ID, &user.Username, &email, &phoneVal, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.IsBanned, &bannedUntil, &banReason, &bannedAt, &bannedBy,
		&user.DeletionPending, &deletionScheduledAt, &deletionRequestedAt,
		&user.FollowerCount, &user.FollowingCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	assignNullableStrings(user, email, phoneVal, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
	assignBanFields(user, bannedUntil, bannedAt, banReason, bannedBy)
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
	return user, nil
}

func (r *userRepository) GetByGoogleID(ctx context.Context, googleID string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, deletion_pending, deletion_scheduled_at, deletion_requested_at,
		       follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE google_id = $1
	`
	user := &models.User{}
	var email, phone, passwordHash, avatarURL, bio, googleIDVal sql.NullString
	var firstName, lastName, gender, country sql.NullString
	var dateOfBirth, lastUsernameChange sql.NullTime
	var deletionScheduledAt, deletionRequestedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, query, googleID).Scan(
		&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
		&avatarURL, &bio,
		&firstName, &lastName, &gender, &dateOfBirth, &country,
		&user.AuthProvider, &googleIDVal, &lastUsernameChange, &user.UsernameChangeCount,
		&user.Verified, &user.DeletionPending, &deletionScheduledAt, &deletionRequestedAt,
		&user.FollowerCount, &user.FollowingCount,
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
	if deletionScheduledAt.Valid {
		user.DeletionScheduledAt = &deletionScheduledAt.Time
	}
	if deletionRequestedAt.Valid {
		user.DeletionRequestedAt = &deletionRequestedAt.Time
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
		       verified, deletion_pending, deletion_scheduled_at, deletion_requested_at,
		       follower_count, following_count,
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
			return nil, err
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
		WHERE username ILIKE $1 OR first_name ILIKE $1 OR last_name ILIKE $1 OR bio ILIKE $1
	`
	var total int64
	if err := r.db.QueryRowContext(ctx, countQuery, searchPattern).Scan(&total); err != nil {
		return nil, 0, err
	}

	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, deletion_pending, deletion_scheduled_at, deletion_requested_at,
		       follower_count, following_count,
		       created_at, updated_at
		FROM users
		WHERE username ILIKE $1 OR first_name ILIKE $1 OR last_name ILIKE $1 OR bio ILIKE $1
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
			return nil, 0, err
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
	return users, total, rows.Err()
}

func (r *userRepository) ListForStaff(ctx context.Context, searchQuery, role string, banned, deletionPending *bool, limit, offset int) ([]*models.User, int64, error) {
	where := make([]string, 0, 4)
	args := make([]any, 0, 6)
	addArg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}

	if strings.TrimSpace(searchQuery) != "" {
		p := addArg("%" + strings.TrimSpace(searchQuery) + "%")
		where = append(where, "(username ILIKE "+p+" OR email ILIKE "+p+" OR phone ILIKE "+p+" OR first_name ILIKE "+p+" OR last_name ILIKE "+p+")")
	}
	if strings.TrimSpace(role) != "" {
		where = append(where, "role = "+addArg(role))
	}
	if banned != nil {
		where = append(where, "is_banned = "+addArg(*banned))
	}
	if deletionPending != nil {
		where = append(where, "deletion_pending = "+addArg(*deletionPending))
	}

	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}

	countQuery := "SELECT COUNT(*) FROM users" + whereSQL
	var total int64
	if err := r.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limitParam := addArg(limit)
	offsetParam := addArg(offset)
	query := `
		SELECT id, username, email, phone, password_hash, role,
		       avatar_url, bio, first_name, last_name, gender, date_of_birth, country,
		       auth_provider, google_id, last_username_change, username_change_count,
		       verified, is_banned, banned_until, ban_reason, banned_at, banned_by,
		       deletion_pending, deletion_scheduled_at, deletion_requested_at,
		       follower_count, following_count,
		       created_at, updated_at
		FROM users` + whereSQL + `
		ORDER BY created_at DESC
		LIMIT ` + limitParam + ` OFFSET ` + offsetParam
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	users := make([]*models.User, 0, limit)
	for rows.Next() {
		user := &models.User{}
		var email, phone, passwordHash, avatarURL, bio, googleID sql.NullString
		var firstName, lastName, gender, country sql.NullString
		var dateOfBirth, lastUsernameChange sql.NullTime
		var deletionScheduledAt, deletionRequestedAt sql.NullTime
		var bannedUntil, bannedAt sql.NullTime
		var banReason, bannedBy sql.NullString
		err := rows.Scan(
			&user.ID, &user.Username, &email, &phone, &passwordHash, &user.Role,
			&avatarURL, &bio,
			&firstName, &lastName, &gender, &dateOfBirth, &country,
			&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
			&user.Verified, &user.IsBanned, &bannedUntil, &banReason, &bannedAt, &bannedBy,
			&user.DeletionPending, &deletionScheduledAt, &deletionRequestedAt,
			&user.FollowerCount, &user.FollowingCount,
			&user.CreatedAt, &user.UpdatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		assignNullableStrings(user, email, phone, passwordHash, avatarURL, bio, googleID, firstName, lastName, gender, country)
		assignBanFields(user, bannedUntil, bannedAt, banReason, bannedBy)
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
	return users, total, rows.Err()
}

func (r *userRepository) StatsForStaff(ctx context.Context, since time.Time) (int64, int64, int64, error) {
	var totalUsers, newUsers, bannedUsers int64
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&totalUsers); err != nil {
		return 0, 0, 0, err
	}
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE created_at >= $1`, since).Scan(&newUsers); err != nil {
		return 0, 0, 0, err
	}
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_banned = TRUE`).Scan(&bannedUsers); err != nil {
		return 0, 0, 0, err
	}
	return totalUsers, newUsers, bannedUsers, nil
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
		       verified, deletion_pending, deletion_scheduled_at, deletion_requested_at,
		       follower_count, following_count,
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
			return nil, 0, err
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
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	query := `
		UPDATE users
		SET deletion_pending = TRUE, deletion_scheduled_at = $2, 
		    deletion_requested_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := tx.ExecContext(ctx, query, userID, scheduledAt)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}

	var jobID uuid.UUID
	err = tx.QueryRowContext(ctx, `
		INSERT INTO account_deletion_jobs (user_id, status, scheduled_at, requested_at, updated_at)
		VALUES ($1, 'scheduled', $2, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT (user_id) DO UPDATE
		SET status = 'scheduled',
		    scheduled_at = EXCLUDED.scheduled_at,
		    requested_at = CURRENT_TIMESTAMP,
		    purge_requested_at = NULL,
		    finalized_at = NULL,
		    last_error = NULL,
		    updated_at = CURRENT_TIMESTAMP
		RETURNING id
	`, userID, scheduledAt).Scan(&jobID)
	if err != nil {
		return err
	}

	for _, serviceName := range accountDeletionTaskServices {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO account_deletion_tasks (deletion_job_id, service_name, status, attempts, updated_at)
			VALUES ($1, $2, 'pending', 0, CURRENT_TIMESTAMP)
			ON CONFLICT (deletion_job_id, service_name) DO UPDATE
			SET status = 'pending',
			    attempts = 0,
			    last_attempt_at = NULL,
			    completed_at = NULL,
			    last_error = NULL,
			    updated_at = CURRENT_TIMESTAMP
		`, jobID, serviceName); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (r *userRepository) CancelDeletion(ctx context.Context, userID uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	query := `
		UPDATE users
		SET deletion_pending = FALSE, deletion_scheduled_at = NULL, 
		    deletion_requested_at = NULL, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := tx.ExecContext(ctx, query, userID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE account_deletion_jobs
		SET status = 'cancelled',
		    last_error = NULL,
		    updated_at = CURRENT_TIMESTAMP
		WHERE user_id = $1 AND status <> 'completed'
	`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE account_deletion_tasks
		SET status = 'cancelled',
		    updated_at = CURRENT_TIMESTAMP
		WHERE deletion_job_id IN (
			SELECT id FROM account_deletion_jobs WHERE user_id = $1
		)
		AND status <> 'completed'
	`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *userRepository) GetDeletionJobByUser(ctx context.Context, userID uuid.UUID) (*models.AccountDeletionJob, error) {
	job := &models.AccountDeletionJob{}
	var purgeRequestedAt, finalizedAt sql.NullTime
	var lastError sql.NullString
	err := r.db.QueryRowContext(ctx, `
		SELECT id, user_id, status, scheduled_at, requested_at, purge_requested_at,
		       finalized_at, last_error, created_at, updated_at
		FROM account_deletion_jobs
		WHERE user_id = $1
	`, userID).Scan(
		&job.ID,
		&job.UserID,
		&job.Status,
		&job.ScheduledAt,
		&job.RequestedAt,
		&purgeRequestedAt,
		&finalizedAt,
		&lastError,
		&job.CreatedAt,
		&job.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	if purgeRequestedAt.Valid {
		job.PurgeRequestedAt = &purgeRequestedAt.Time
	}
	if finalizedAt.Valid {
		job.FinalizedAt = &finalizedAt.Time
	}
	if lastError.Valid {
		job.LastError = &lastError.String
	}
	return job, nil
}

func (r *userRepository) ListDueDeletionJobs(ctx context.Context, now time.Time, limit int) ([]*models.AccountDeletionJob, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, user_id, status, scheduled_at, requested_at, purge_requested_at,
		       finalized_at, last_error, created_at, updated_at
		FROM account_deletion_jobs
		WHERE status IN ('scheduled', 'purge_requested', 'running', 'failed') AND scheduled_at <= $1
		ORDER BY scheduled_at ASC
		LIMIT $2
	`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []*models.AccountDeletionJob
	for rows.Next() {
		job := &models.AccountDeletionJob{}
		var purgeRequestedAt, finalizedAt sql.NullTime
		var lastError sql.NullString
		if err := rows.Scan(
			&job.ID,
			&job.UserID,
			&job.Status,
			&job.ScheduledAt,
			&job.RequestedAt,
			&purgeRequestedAt,
			&finalizedAt,
			&lastError,
			&job.CreatedAt,
			&job.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if purgeRequestedAt.Valid {
			job.PurgeRequestedAt = &purgeRequestedAt.Time
		}
		if finalizedAt.Valid {
			job.FinalizedAt = &finalizedAt.Time
		}
		if lastError.Valid {
			job.LastError = &lastError.String
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (r *userRepository) MarkDeletionJobPurgeRequested(ctx context.Context, jobID uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE account_deletion_jobs
		SET status = 'purge_requested',
		    purge_requested_at = COALESCE(purge_requested_at, CURRENT_TIMESTAMP),
		    last_error = NULL,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND status IN ('scheduled', 'purge_requested', 'running', 'failed')
	`, jobID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) MarkDeletionTaskRunning(ctx context.Context, jobID uuid.UUID, serviceName string) error {
	return r.updateDeletionTaskStatus(ctx, jobID, serviceName, "running", nil)
}

func (r *userRepository) MarkDeletionTaskCompleted(ctx context.Context, jobID uuid.UUID, serviceName string) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE account_deletion_tasks
		SET status = 'completed',
		    completed_at = COALESCE(completed_at, CURRENT_TIMESTAMP),
		    last_error = NULL,
		    updated_at = CURRENT_TIMESTAMP
		WHERE deletion_job_id = $1 AND service_name = $2
	`, jobID, serviceName)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) MarkDeletionTaskFailed(ctx context.Context, jobID uuid.UUID, serviceName, message string) error {
	return r.updateDeletionTaskStatus(ctx, jobID, serviceName, "failed", &message)
}

func (r *userRepository) updateDeletionTaskStatus(ctx context.Context, jobID uuid.UUID, serviceName, status string, message *string) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE account_deletion_tasks
		SET status = $3,
		    attempts = attempts + 1,
		    last_attempt_at = CURRENT_TIMESTAMP,
		    last_error = $4,
		    updated_at = CURRENT_TIMESTAMP
		WHERE deletion_job_id = $1 AND service_name = $2
	`, jobID, serviceName, status, message)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}
	return nil
}

func (r *userRepository) AllDeletionTasksCompleted(ctx context.Context, jobID uuid.UUID) (bool, error) {
	var pending int
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM account_deletion_tasks
		WHERE deletion_job_id = $1 AND status <> 'completed'
	`, jobID).Scan(&pending); err != nil {
		return false, err
	}
	return pending == 0, nil
}

func (r *userRepository) ListAccountDeletionMediaURLs(ctx context.Context, userID uuid.UUID) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT avatar_url AS media_url
		FROM users
		WHERE id = $1 AND COALESCE(avatar_url, '') <> ''
		UNION
		SELECT a.media_url
		FROM support_ticket_attachments a
		JOIN support_tickets t ON t.id = a.ticket_id
		WHERE t.user_id = $1 AND COALESCE(a.media_url, '') <> ''
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var urls []string
	for rows.Next() {
		var mediaURL string
		if err := rows.Scan(&mediaURL); err != nil {
			return nil, err
		}
		mediaURL = strings.TrimSpace(mediaURL)
		if mediaURL != "" {
			urls = append(urls, mediaURL)
		}
	}
	return urls, rows.Err()
}

func (r *userRepository) PurgeUserLocalData(ctx context.Context, userID uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var phone sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT phone FROM users WHERE id = $1`, userID).Scan(&phone); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errutil.ErrNotFound
		}
		return err
	}

	statements := []struct {
		query string
		args  []any
	}{
		{`DELETE FROM sessions WHERE user_id = $1`, []any{userID}},
		{`DELETE FROM professional_imports WHERE user_id = $1`, []any{userID}},
		{`DELETE FROM otps WHERE user_id = $1`, []any{userID}},
		{`DELETE FROM follows WHERE follower_id = $1 OR following_id = $1`, []any{userID}},
		{`DELETE FROM user_blocks WHERE blocker_id = $1 OR blocked_id = $1`, []any{userID}},
		{`DELETE FROM user_presence_settings WHERE user_id = $1`, []any{userID}},
		{`DELETE FROM user_presence_state WHERE user_id = $1`, []any{userID}},
		{`DELETE FROM user_discovery_settings WHERE user_id = $1`, []any{userID}},
		{`DELETE FROM support_tickets WHERE user_id = $1`, []any{userID}},
	}
	if phone.Valid && phone.String != "" {
		statements = append(statements, struct {
			query string
			args  []any
		}{`DELETE FROM phone_login_otps WHERE phone = $1`, []any{phone.String}})
	}
	for _, stmt := range statements {
		if _, err := tx.ExecContext(ctx, stmt.query, stmt.args...); err != nil {
			return err
		}
	}

	result, err := tx.ExecContext(ctx, `
		UPDATE users
		SET username = 'deleted_' || replace(id::text, '-', ''),
		    email = NULL,
		    phone = NULL,
		    password_hash = NULL,
		    avatar_url = NULL,
		    bio = NULL,
		    first_name = NULL,
		    last_name = NULL,
		    gender = NULL,
		    date_of_birth = NULL,
		    country = NULL,
		    auth_provider = 'local',
		    google_id = NULL,
		    verified = FALSE,
		    is_banned = FALSE,
		    banned_until = NULL,
		    ban_reason = NULL,
		    banned_at = NULL,
		    banned_by = NULL,
		    follower_count = 0,
		    following_count = 0,
		    deletion_pending = FALSE,
		    deletion_scheduled_at = NULL,
		    deletion_requested_at = NULL,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`, userID)
	if err != nil {
		return err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return errutil.ErrNotFound
	}

	return tx.Commit()
}

func (r *userRepository) FinalizeDeletionJob(ctx context.Context, jobID uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE account_deletion_jobs
		SET status = 'completed',
		    finalized_at = COALESCE(finalized_at, CURRENT_TIMESTAMP),
		    last_error = NULL,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`, jobID)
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
