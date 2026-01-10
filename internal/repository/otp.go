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

type OTPRepository interface {
	Create(ctx context.Context, otp *models.OTP) error
	// CreateAndInvalidatePrevious creates a new OTP and deletes all previous unverified OTPs for the same user+type
	// This ensures only ONE active OTP exists per user per type (industry standard)
	CreateAndInvalidatePrevious(ctx context.Context, otp *models.OTP) error
	GetByCode(ctx context.Context, userID uuid.UUID, code string, otpType string) (*models.OTP, error)
	GetLatestByUserAndType(ctx context.Context, userID uuid.UUID, otpType string) (*models.OTP, error)
	GetRecentByUserAndType(ctx context.Context, userID uuid.UUID, otpType string, within time.Duration) ([]*models.OTP, error)
	// InvalidatePreviousOTPs deletes all unverified OTPs for a user+type (used when creating new OTP)
	InvalidatePreviousOTPs(ctx context.Context, userID uuid.UUID, otpType string) error
	IncrementAttempts(ctx context.Context, id uuid.UUID) error
	UpdateLastSentAt(ctx context.Context, id uuid.UUID) error
	Verify(ctx context.Context, id uuid.UUID) error
	DeleteExpired(ctx context.Context) error
	// CountRecentByUserAndType counts OTPs created within a time window (for rate limiting)
	CountRecentByUserAndType(ctx context.Context, userID uuid.UUID, otpType string, within time.Duration) (int, error)
}

type otpRepository struct {
	db *sql.DB
}

func NewOTPRepository(db *sql.DB) OTPRepository {
	return &otpRepository{db: db}
}

func (r *otpRepository) Create(ctx context.Context, otp *models.OTP) error {
	query := `
		INSERT INTO otps (id, user_id, code, type, channel, metadata, attempts, expires_at, last_sent_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`
	_, err := r.db.ExecContext(ctx, query,
		otp.ID, otp.UserID, otp.Code, otp.Type, otp.Channel, otp.Metadata, otp.Attempts, otp.ExpiresAt, otp.LastSentAt,
	)
	return err
}

// CreateAndInvalidatePrevious creates a new OTP after invalidating all previous unverified OTPs
// This is the recommended method to use - ensures only ONE active OTP per user per type
func (r *otpRepository) CreateAndInvalidatePrevious(ctx context.Context, otp *models.OTP) error {
	// Start a transaction for atomicity
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Delete all previous unverified OTPs for this user+type
	deleteQuery := `
		DELETE FROM otps 
		WHERE user_id = $1 AND type = $2 AND verified_at IS NULL
	`
	if _, err := tx.ExecContext(ctx, deleteQuery, otp.UserID, otp.Type); err != nil {
		return err
	}

	// Create the new OTP
	insertQuery := `
		INSERT INTO otps (id, user_id, code, type, channel, metadata, attempts, expires_at, last_sent_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`
	if _, err := tx.ExecContext(ctx, insertQuery,
		otp.ID, otp.UserID, otp.Code, otp.Type, otp.Channel, otp.Metadata, otp.Attempts, otp.ExpiresAt, otp.LastSentAt,
	); err != nil {
		return err
	}

	return tx.Commit()
}

// InvalidatePreviousOTPs deletes all unverified OTPs for a user+type
func (r *otpRepository) InvalidatePreviousOTPs(ctx context.Context, userID uuid.UUID, otpType string) error {
	query := `
		DELETE FROM otps 
		WHERE user_id = $1 AND type = $2 AND verified_at IS NULL
	`
	_, err := r.db.ExecContext(ctx, query, userID, otpType)
	return err
}

func (r *otpRepository) GetByCode(ctx context.Context, userID uuid.UUID, code string, otpType string) (*models.OTP, error) {
	query := `
		SELECT id, user_id, code, type, channel, metadata, attempts, expires_at, verified_at, last_sent_at, created_at
		FROM otps
		WHERE user_id = $1 AND code = $2 AND type = $3 AND expires_at > CURRENT_TIMESTAMP
		ORDER BY created_at DESC
		LIMIT 1
	`
	otp := &models.OTP{}
	var verifiedAt sql.NullTime
	var lastSentAt sql.NullTime
	var metadata sql.NullString
	err := r.db.QueryRowContext(ctx, query, userID, code, otpType).Scan(
		&otp.ID, &otp.UserID, &otp.Code, &otp.Type, &otp.Channel,
		&metadata, &otp.Attempts, &otp.ExpiresAt, &verifiedAt, &lastSentAt, &otp.CreatedAt,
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
	if lastSentAt.Valid {
		otp.LastSentAt = lastSentAt.Time
	}
	if metadata.Valid {
		otp.Metadata = &metadata.String
	}
	return otp, nil
}

func (r *otpRepository) GetLatestByUserAndType(ctx context.Context, userID uuid.UUID, otpType string) (*models.OTP, error) {
	query := `
		SELECT id, user_id, code, type, channel, metadata, attempts, expires_at, verified_at, last_sent_at, created_at
		FROM otps
		WHERE user_id = $1 AND type = $2 AND expires_at > CURRENT_TIMESTAMP
		ORDER BY created_at DESC
		LIMIT 1
	`
	otp := &models.OTP{}
	var verifiedAt sql.NullTime
	var lastSentAt sql.NullTime
	var metadata sql.NullString
	err := r.db.QueryRowContext(ctx, query, userID, otpType).Scan(
		&otp.ID, &otp.UserID, &otp.Code, &otp.Type, &otp.Channel,
		&metadata, &otp.Attempts, &otp.ExpiresAt, &verifiedAt, &lastSentAt, &otp.CreatedAt,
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
	if lastSentAt.Valid {
		otp.LastSentAt = lastSentAt.Time
	}
	if metadata.Valid {
		otp.Metadata = &metadata.String
	}
	return otp, nil
}

func (r *otpRepository) GetRecentByUserAndType(ctx context.Context, userID uuid.UUID, otpType string, within time.Duration) ([]*models.OTP, error) {
	query := `
		SELECT id, user_id, code, type, channel, metadata, attempts, expires_at, verified_at, last_sent_at, created_at
		FROM otps
		WHERE user_id = $1 AND type = $2 AND created_at > $3
		ORDER BY created_at DESC
	`
	since := time.Now().Add(-within)
	rows, err := r.db.QueryContext(ctx, query, userID, otpType, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var otps []*models.OTP
	for rows.Next() {
		otp := &models.OTP{}
		var verifiedAt sql.NullTime
		var lastSentAt sql.NullTime
		var metadata sql.NullString
		err := rows.Scan(
			&otp.ID, &otp.UserID, &otp.Code, &otp.Type, &otp.Channel,
			&metadata, &otp.Attempts, &otp.ExpiresAt, &verifiedAt, &lastSentAt, &otp.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		if verifiedAt.Valid {
			otp.VerifiedAt = &verifiedAt.Time
		}
		if lastSentAt.Valid {
			otp.LastSentAt = lastSentAt.Time
		}
		if metadata.Valid {
			otp.Metadata = &metadata.String
		}
		otps = append(otps, otp)
	}
	return otps, rows.Err()
}

func (r *otpRepository) IncrementAttempts(ctx context.Context, id uuid.UUID) error {
	query := `
		UPDATE otps
		SET attempts = attempts + 1
		WHERE id = $1
	`
	_, err := r.db.ExecContext(ctx, query, id)
	return err
}

func (r *otpRepository) UpdateLastSentAt(ctx context.Context, id uuid.UUID) error {
	query := `
		UPDATE otps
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

func (r *otpRepository) Verify(ctx context.Context, id uuid.UUID) error {
	query := `
		UPDATE otps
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

func (r *otpRepository) DeleteExpired(ctx context.Context) error {
	query := `DELETE FROM otps WHERE expires_at < CURRENT_TIMESTAMP`
	_, err := r.db.ExecContext(ctx, query)
	return err
}

// CountRecentByUserAndType counts OTPs created within a time window (for rate limiting)
// This counts ALL OTPs (including verified ones) to prevent abuse
func (r *otpRepository) CountRecentByUserAndType(ctx context.Context, userID uuid.UUID, otpType string, within time.Duration) (int, error) {
	query := `
		SELECT COUNT(*) 
		FROM otps 
		WHERE user_id = $1 AND type = $2 AND created_at > $3
	`
	since := time.Now().Add(-within)
	var count int
	err := r.db.QueryRowContext(ctx, query, userID, otpType, since).Scan(&count)
	return count, err
}
