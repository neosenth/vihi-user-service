package repository

import (
	"context"
	"database/sql"
	"errors"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	"github.com/google/uuid"
)

type SessionRepository interface {
	Create(ctx context.Context, session *models.Session) error
	GetByToken(ctx context.Context, token string) (*models.Session, error)
	GetByRefreshToken(ctx context.Context, refreshToken string) (*models.Session, error)
	GetByUserID(ctx context.Context, userID uuid.UUID) ([]*models.Session, error)
	CountByUserID(ctx context.Context, userID uuid.UUID) (int, error)
	Delete(ctx context.Context, id uuid.UUID) error
	DeleteByRefreshToken(ctx context.Context, refreshToken string) error
	DeleteExpired(ctx context.Context) error
	Update(ctx context.Context, session *models.Session) error
	DeleteOldestByUserID(ctx context.Context, userID uuid.UUID, keepCount int) error
	DeleteAllByUserID(ctx context.Context, userID uuid.UUID, excludeSessionID *uuid.UUID) (int64, error)
}

type sessionRepository struct {
	db *sql.DB
}

func NewSessionRepository(db *sql.DB) SessionRepository {
	return &sessionRepository{db: db}
}

func (r *sessionRepository) Create(ctx context.Context, session *models.Session) error {
	query := `
		INSERT INTO sessions (id, user_id, token, refresh_token, expires_at, device_id, device_name, ip_address, user_agent)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`
	_, err := r.db.ExecContext(ctx, query,
		session.ID, session.UserID, session.Token, session.RefreshToken, session.ExpiresAt,
		session.DeviceID, session.DeviceName, session.IPAddress, session.UserAgent,
	)
	return err
}

func (r *sessionRepository) GetByToken(ctx context.Context, token string) (*models.Session, error) {
	query := `
		SELECT id, user_id, token, refresh_token, expires_at, device_id, device_name, ip_address, user_agent, created_at, updated_at
		FROM sessions
		WHERE token = $1 AND expires_at > CURRENT_TIMESTAMP
	`
	session := &models.Session{}
	var deviceID, deviceName, ipAddress, userAgent sql.NullString
	err := r.db.QueryRowContext(ctx, query, token).Scan(
		&session.ID, &session.UserID, &session.Token, &session.RefreshToken,
		&session.ExpiresAt, &deviceID, &deviceName, &ipAddress, &userAgent,
		&session.CreatedAt, &session.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	if deviceID.Valid {
		session.DeviceID = &deviceID.String
	}
	if deviceName.Valid {
		session.DeviceName = &deviceName.String
	}
	if ipAddress.Valid {
		session.IPAddress = &ipAddress.String
	}
	if userAgent.Valid {
		session.UserAgent = &userAgent.String
	}
	return session, nil
}

func (r *sessionRepository) GetByRefreshToken(ctx context.Context, refreshToken string) (*models.Session, error) {
	query := `
		SELECT id, user_id, token, refresh_token, expires_at, device_id, device_name, ip_address, user_agent, created_at, updated_at
		FROM sessions
		WHERE refresh_token = $1 AND expires_at > CURRENT_TIMESTAMP
	`
	session := &models.Session{}
	var deviceID, deviceName, ipAddress, userAgent sql.NullString
	err := r.db.QueryRowContext(ctx, query, refreshToken).Scan(
		&session.ID, &session.UserID, &session.Token, &session.RefreshToken,
		&session.ExpiresAt, &deviceID, &deviceName, &ipAddress, &userAgent,
		&session.CreatedAt, &session.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	if deviceID.Valid {
		session.DeviceID = &deviceID.String
	}
	if deviceName.Valid {
		session.DeviceName = &deviceName.String
	}
	if ipAddress.Valid {
		session.IPAddress = &ipAddress.String
	}
	if userAgent.Valid {
		session.UserAgent = &userAgent.String
	}
	return session, nil
}

func (r *sessionRepository) GetByUserID(ctx context.Context, userID uuid.UUID) ([]*models.Session, error) {
	query := `
		SELECT id, user_id, token, refresh_token, expires_at, device_id, device_name, ip_address, user_agent, created_at, updated_at
		FROM sessions
		WHERE user_id = $1 AND expires_at > CURRENT_TIMESTAMP
		ORDER BY created_at DESC
	`
	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sessions []*models.Session
	for rows.Next() {
		session := &models.Session{}
		var deviceID, deviceName, ipAddress, userAgent sql.NullString
		err := rows.Scan(
			&session.ID, &session.UserID, &session.Token, &session.RefreshToken,
			&session.ExpiresAt, &deviceID, &deviceName, &ipAddress, &userAgent,
			&session.CreatedAt, &session.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		if deviceID.Valid {
			session.DeviceID = &deviceID.String
		}
		if deviceName.Valid {
			session.DeviceName = &deviceName.String
		}
		if ipAddress.Valid {
			session.IPAddress = &ipAddress.String
		}
		if userAgent.Valid {
			session.UserAgent = &userAgent.String
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

func (r *sessionRepository) CountByUserID(ctx context.Context, userID uuid.UUID) (int, error) {
	query := `
		SELECT COUNT(*)
		FROM sessions
		WHERE user_id = $1 AND expires_at > CURRENT_TIMESTAMP
	`
	var count int
	err := r.db.QueryRowContext(ctx, query, userID).Scan(&count)
	return count, err
}

func (r *sessionRepository) DeleteOldestByUserID(ctx context.Context, userID uuid.UUID, keepCount int) error {
	query := `
		DELETE FROM sessions
		WHERE id IN (
			SELECT id FROM sessions
			WHERE user_id = $1 AND expires_at > CURRENT_TIMESTAMP
			ORDER BY created_at ASC
			OFFSET $2
		)
	`
	_, err := r.db.ExecContext(ctx, query, userID, keepCount)
	return err
}

func (r *sessionRepository) Delete(ctx context.Context, id uuid.UUID) error {
	query := `DELETE FROM sessions WHERE id = $1`
	_, err := r.db.ExecContext(ctx, query, id)
	return err
}

func (r *sessionRepository) DeleteByRefreshToken(ctx context.Context, refreshToken string) error {
	query := `DELETE FROM sessions WHERE refresh_token = $1`
	_, err := r.db.ExecContext(ctx, query, refreshToken)
	return err
}

func (r *sessionRepository) DeleteExpired(ctx context.Context) error {
	query := `DELETE FROM sessions WHERE expires_at < CURRENT_TIMESTAMP`
	_, err := r.db.ExecContext(ctx, query)
	return err
}

func (r *sessionRepository) Update(ctx context.Context, session *models.Session) error {
	query := `
		UPDATE sessions
		SET token = $2, refresh_token = $3, expires_at = $4, device_id = $5, device_name = $6, ip_address = $7, user_agent = $8, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	_, err := r.db.ExecContext(ctx, query,
		session.ID, session.Token, session.RefreshToken, session.ExpiresAt,
		session.DeviceID, session.DeviceName, session.IPAddress, session.UserAgent,
	)
	return err
}

func (r *sessionRepository) DeleteAllByUserID(ctx context.Context, userID uuid.UUID, excludeSessionID *uuid.UUID) (int64, error) {
	var query string
	var result sql.Result
	var err error

	if excludeSessionID != nil {
		query = `DELETE FROM sessions WHERE user_id = $1 AND id != $2`
		result, err = r.db.ExecContext(ctx, query, userID, *excludeSessionID)
	} else {
		query = `DELETE FROM sessions WHERE user_id = $1`
		result, err = r.db.ExecContext(ctx, query, userID)
	}

	if err != nil {
		return 0, err
	}

	rows, _ := result.RowsAffected()
	return rows, nil
}
