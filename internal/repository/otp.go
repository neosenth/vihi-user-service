package repository

import (
	"context"
	"database/sql"
	"errors"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	"github.com/google/uuid"
)

type OTPRepository interface {
	Create(ctx context.Context, otp *models.OTP) error
	GetByCode(ctx context.Context, userID uuid.UUID, code string, otpType string) (*models.OTP, error)
	Verify(ctx context.Context, id uuid.UUID) error
	DeleteExpired(ctx context.Context) error
}

type otpRepository struct {
	db *sql.DB
}

func NewOTPRepository(db *sql.DB) OTPRepository {
	return &otpRepository{db: db}
}

func (r *otpRepository) Create(ctx context.Context, otp *models.OTP) error {
	query := `
		INSERT INTO otps (id, user_id, code, type, channel, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`
	_, err := r.db.ExecContext(ctx, query,
		otp.ID, otp.UserID, otp.Code, otp.Type, otp.Channel, otp.ExpiresAt,
	)
	return err
}

func (r *otpRepository) GetByCode(ctx context.Context, userID uuid.UUID, code string, otpType string) (*models.OTP, error) {
	query := `
		SELECT id, user_id, code, type, channel, expires_at, verified_at, created_at
		FROM otps
		WHERE user_id = $1 AND code = $2 AND type = $3 AND expires_at > CURRENT_TIMESTAMP
		ORDER BY created_at DESC
		LIMIT 1
	`
	otp := &models.OTP{}
	var verifiedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, query, userID, code, otpType).Scan(
		&otp.ID, &otp.UserID, &otp.Code, &otp.Type, &otp.Channel,
		&otp.ExpiresAt, &verifiedAt, &otp.CreatedAt,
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
