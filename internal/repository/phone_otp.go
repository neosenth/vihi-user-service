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

type PhoneOTPRepository interface {
	Create(ctx context.Context, otp *models.PhoneLoginOTP) error
	CreateAndInvalidatePrevious(ctx context.Context, otp *models.PhoneLoginOTP) error
	GetByPhoneAndCode(ctx context.Context, phone, code string) (*models.PhoneLoginOTP, error)
	GetLatestByPhone(ctx context.Context, phone string) (*models.PhoneLoginOTP, error)
	GetRecentByPhone(ctx context.Context, phone string, within time.Duration) ([]*models.PhoneLoginOTP, error)
	CountRecentByPhone(ctx context.Context, phone string, within time.Duration) (int64, error)
	IncrementAttempts(ctx context.Context, id uuid.UUID) error
	Verify(ctx context.Context, id uuid.UUID) error
	UpdateLastSentAt(ctx context.Context, id uuid.UUID) error
	DeleteExpired(ctx context.Context) error
	DeleteByPhone(ctx context.Context, phone string) error
}

type phoneOTPRepository struct {
	db *sql.DB
}

func NewPhoneOTPRepository(db *sql.DB) PhoneOTPRepository {
	return &phoneOTPRepository{db: db}
}

func (r *phoneOTPRepository) Create(ctx context.Context, otp *models.PhoneLoginOTP) error {
	query := `
		INSERT INTO phone_login_otps (id, phone, code, attempts, expires_at, last_sent_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	_, err := r.db.ExecContext(ctx, query,
		otp.ID, otp.Phone, otp.Code, otp.Attempts, otp.ExpiresAt, otp.LastSentAt,
	)
	return err
}

// CreateAndInvalidatePrevious creates a new OTP after invalidating all previous unverified OTPs for the phone
func (r *phoneOTPRepository) CreateAndInvalidatePrevious(ctx context.Context, otp *models.PhoneLoginOTP) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Delete all previous unverified OTPs for this phone
	deleteQuery := `
		DELETE FROM phone_login_otps 
		WHERE phone = $1 AND verified_at IS NULL
	`
	if _, err := tx.ExecContext(ctx, deleteQuery, otp.Phone); err != nil {
		return err
	}

	// Create the new OTP
	insertQuery := `
		INSERT INTO phone_login_otps (id, phone, code, attempts, expires_at, last_sent_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	if _, err := tx.ExecContext(ctx, insertQuery,
		otp.ID, otp.Phone, otp.Code, otp.Attempts, otp.ExpiresAt, otp.LastSentAt,
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *phoneOTPRepository) GetByPhoneAndCode(ctx context.Context, phone, code string) (*models.PhoneLoginOTP, error) {
	query := `
		SELECT id, phone, code, attempts, expires_at, verified_at, last_sent_at, created_at
		FROM phone_login_otps
		WHERE phone = $1 AND code = $2 AND expires_at > CURRENT_TIMESTAMP
		ORDER BY created_at DESC
		LIMIT 1
	`
	otp := &models.PhoneLoginOTP{}
	var verifiedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, query, phone, code).Scan(
		&otp.ID, &otp.Phone, &otp.Code, &otp.Attempts,
		&otp.ExpiresAt, &verifiedAt, &otp.LastSentAt, &otp.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	if verifiedAt.Valid {
		otp.VerifiedAt = &verifiedAt.Time
	}
	return otp, nil
}

// GetLatestByPhone returns the latest unexpired OTP for a phone number
func (r *phoneOTPRepository) GetLatestByPhone(ctx context.Context, phone string) (*models.PhoneLoginOTP, error) {
	query := `
		SELECT id, phone, code, attempts, expires_at, verified_at, last_sent_at, created_at
		FROM phone_login_otps
		WHERE phone = $1 AND expires_at > CURRENT_TIMESTAMP
		ORDER BY created_at DESC
		LIMIT 1
	`
	otp := &models.PhoneLoginOTP{}
	var verifiedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, query, phone).Scan(
		&otp.ID, &otp.Phone, &otp.Code, &otp.Attempts,
		&otp.ExpiresAt, &verifiedAt, &otp.LastSentAt, &otp.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	if verifiedAt.Valid {
		otp.VerifiedAt = &verifiedAt.Time
	}
	return otp, nil
}

func (r *phoneOTPRepository) GetRecentByPhone(ctx context.Context, phone string, within time.Duration) ([]*models.PhoneLoginOTP, error) {
	query := `
		SELECT id, phone, code, attempts, expires_at, verified_at, last_sent_at, created_at
		FROM phone_login_otps
		WHERE phone = $1 AND created_at > $2
		ORDER BY created_at DESC
	`
	since := time.Now().Add(-within)
	rows, err := r.db.QueryContext(ctx, query, phone, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var otps []*models.PhoneLoginOTP
	for rows.Next() {
		otp := &models.PhoneLoginOTP{}
		var verifiedAt sql.NullTime
		err := rows.Scan(
			&otp.ID, &otp.Phone, &otp.Code, &otp.Attempts,
			&otp.ExpiresAt, &verifiedAt, &otp.LastSentAt, &otp.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		if verifiedAt.Valid {
			otp.VerifiedAt = &verifiedAt.Time
		}
		otps = append(otps, otp)
	}
	return otps, rows.Err()
}

// CountRecentByPhone counts OTPs created within a duration for rate limiting
func (r *phoneOTPRepository) CountRecentByPhone(ctx context.Context, phone string, within time.Duration) (int64, error) {
	query := `
		SELECT COUNT(*) FROM phone_login_otps
		WHERE phone = $1 AND created_at > $2
	`
	since := time.Now().Add(-within)
	var count int64
	err := r.db.QueryRowContext(ctx, query, phone, since).Scan(&count)
	return count, err
}

func (r *phoneOTPRepository) IncrementAttempts(ctx context.Context, id uuid.UUID) error {
	query := `
		UPDATE phone_login_otps
		SET attempts = attempts + 1
		WHERE id = $1
	`
	_, err := r.db.ExecContext(ctx, query, id)
	return err
}

func (r *phoneOTPRepository) Verify(ctx context.Context, id uuid.UUID) error {
	query := `
		UPDATE phone_login_otps
		SET verified_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, id)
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

func (r *phoneOTPRepository) UpdateLastSentAt(ctx context.Context, id uuid.UUID) error {
	query := `
		UPDATE phone_login_otps
		SET last_sent_at = CURRENT_TIMESTAMP
		WHERE id = $1
	`
	result, err := r.db.ExecContext(ctx, query, id)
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

func (r *phoneOTPRepository) DeleteExpired(ctx context.Context) error {
	query := `DELETE FROM phone_login_otps WHERE expires_at < CURRENT_TIMESTAMP`
	_, err := r.db.ExecContext(ctx, query)
	return err
}

func (r *phoneOTPRepository) DeleteByPhone(ctx context.Context, phone string) error {
	query := `DELETE FROM phone_login_otps WHERE phone = $1`
	_, err := r.db.ExecContext(ctx, query, phone)
	return err
}
