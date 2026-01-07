package repository

import (
	"context"
	"database/sql"
	"errors"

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
	Delete(ctx context.Context, id uuid.UUID) error
	List(ctx context.Context, limit, offset int) ([]*models.User, error)
	Count(ctx context.Context) (int64, error)
}

type userRepository struct {
	db *sql.DB
}

func NewUserRepository(db *sql.DB) UserRepository {
	return &userRepository{db: db}
}

func (r *userRepository) Create(ctx context.Context, user *models.User) error {
	query := `
		INSERT INTO users (id, username, email, phone, password_hash, email_verified, phone_verified, 
		                   avatar_url, bio, auth_provider, google_id, last_username_change, username_change_count)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	`
	_, err := r.db.ExecContext(ctx, query,
		user.ID, user.Username, user.Email, user.Phone, user.PasswordHash,
		user.EmailVerified, user.PhoneVerified, user.AvatarURL, user.Bio,
		user.AuthProvider, user.GoogleID, user.LastUsernameChange, user.UsernameChangeCount,
	)
	return err
}

func (r *userRepository) GetByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, email_verified, phone_verified, 
		       avatar_url, bio, auth_provider, google_id, last_username_change, username_change_count,
		       created_at, updated_at
		FROM users
		WHERE id = $1
	`
	user := &models.User{}
	var email, phone, passwordHash, avatarURL, bio, googleID sql.NullString
	var lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&user.ID, &user.Username, &email, &phone, &passwordHash,
		&user.EmailVerified, &user.PhoneVerified, &avatarURL, &bio,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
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
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	return user, nil
}

func (r *userRepository) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, email_verified, phone_verified, 
		       avatar_url, bio, auth_provider, google_id, last_username_change, username_change_count,
		       created_at, updated_at
		FROM users
		WHERE email = $1
	`
	user := &models.User{}
	var emailVal, phone, passwordHash, avatarURL, bio, googleID sql.NullString
	var lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, email).Scan(
		&user.ID, &user.Username, &emailVal, &phone, &passwordHash,
		&user.EmailVerified, &user.PhoneVerified, &avatarURL, &bio,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	if emailVal.Valid {
		user.Email = &emailVal.String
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
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	return user, nil
}

func (r *userRepository) GetByUsername(ctx context.Context, username string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, email_verified, phone_verified, 
		       avatar_url, bio, auth_provider, google_id, last_username_change, username_change_count,
		       created_at, updated_at
		FROM users
		WHERE username = $1
	`
	user := &models.User{}
	var email, phone, passwordHash, avatarURL, bio, googleID sql.NullString
	var lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, username).Scan(
		&user.ID, &user.Username, &email, &phone, &passwordHash,
		&user.EmailVerified, &user.PhoneVerified, &avatarURL, &bio,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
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
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	return user, nil
}

func (r *userRepository) GetByPhone(ctx context.Context, phone string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, email_verified, phone_verified, 
		       avatar_url, bio, auth_provider, google_id, last_username_change, username_change_count,
		       created_at, updated_at
		FROM users
		WHERE phone = $1
	`
	user := &models.User{}
	var email, phoneVal, passwordHash, avatarURL, bio, googleID sql.NullString
	var lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, phone).Scan(
		&user.ID, &user.Username, &email, &phoneVal, &passwordHash,
		&user.EmailVerified, &user.PhoneVerified, &avatarURL, &bio,
		&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	if email.Valid {
		user.Email = &email.String
	}
	if phoneVal.Valid {
		user.Phone = &phoneVal.String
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
	if lastUsernameChange.Valid {
		user.LastUsernameChange = &lastUsernameChange.Time
	}
	return user, nil
}

func (r *userRepository) GetByGoogleID(ctx context.Context, googleID string) (*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, email_verified, phone_verified, 
		       avatar_url, bio, auth_provider, google_id, last_username_change, username_change_count,
		       created_at, updated_at
		FROM users
		WHERE google_id = $1
	`
	user := &models.User{}
	var email, phone, passwordHash, avatarURL, bio, googleIDVal sql.NullString
	var lastUsernameChange sql.NullTime
	err := r.db.QueryRowContext(ctx, query, googleID).Scan(
		&user.ID, &user.Username, &email, &phone, &passwordHash,
		&user.EmailVerified, &user.PhoneVerified, &avatarURL, &bio,
		&user.AuthProvider, &googleIDVal, &lastUsernameChange, &user.UsernameChangeCount,
		&user.CreatedAt, &user.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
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
	if googleIDVal.Valid {
		user.GoogleID = &googleIDVal.String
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
		    email_verified = $7, phone_verified = $8, auth_provider = $9, google_id = $10,
		    last_username_change = $11, username_change_count = $12, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	_, err := r.db.ExecContext(ctx, query,
		user.ID, user.Username, user.Email, user.Phone, user.AvatarURL, user.Bio,
		user.EmailVerified, user.PhoneVerified, user.AuthProvider, user.GoogleID,
		user.LastUsernameChange, user.UsernameChangeCount,
	)
	return err
}

func (r *userRepository) Delete(ctx context.Context, id uuid.UUID) error {
	query := `DELETE FROM users WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id)
	return err
}

func (r *userRepository) List(ctx context.Context, limit, offset int) ([]*models.User, error) {
	query := `
		SELECT id, username, email, phone, password_hash, email_verified, phone_verified, 
		       avatar_url, bio, auth_provider, google_id, last_username_change, username_change_count,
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
		var lastUsernameChange sql.NullTime
		err := rows.Scan(
			&user.ID, &user.Username, &email, &phone, &passwordHash,
			&user.EmailVerified, &user.PhoneVerified, &avatarURL, &bio,
			&user.AuthProvider, &googleID, &lastUsernameChange, &user.UsernameChangeCount,
			&user.CreatedAt, &user.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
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
