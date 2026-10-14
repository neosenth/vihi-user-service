package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"
)

type ProfessionalImportInput struct {
	Handle, Username, ClaimPhone, FirstName, LastName, Bio, ConsentReference string
	StaffID                                                                  uuid.UUID
}

type ProfessionalImportRepository interface {
	Prepare(context.Context, ProfessionalImportInput) (uuid.UUID, bool, error)
	GetUnclaimed(context.Context, string) (uuid.UUID, error)
	ClaimPending(context.Context, string) (*models.User, error)
	Lookup(context.Context, uuid.UUID, string) (*ProfessionalImportAccount, error)
	SetClaimPhone(context.Context, uuid.UUID, string, string) (*ProfessionalImportAccount, error)
}

type ProfessionalImportAccount struct {
	UserID          uuid.UUID `json:"userId"`
	InstagramHandle string    `json:"instagramHandle"`
	Username        string    `json:"username"`
	ClaimPhone      string    `json:"claimPhone"`
	Claimed         bool      `json:"claimed"`
}

type professionalImportRepository struct{ db *sql.DB }

func NewProfessionalImportRepository(db *sql.DB) ProfessionalImportRepository {
	return &professionalImportRepository{db: db}
}

func importConflict(err error) error {
	var pg *pq.Error
	if errors.As(err, &pg) && pg.Code == "23505" {
		return errutil.ErrAlreadyExists
	}
	return err
}

func (r *professionalImportRepository) Prepare(ctx context.Context, in ProfessionalImportInput) (uuid.UUID, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return uuid.Nil, false, err
	}
	defer tx.Rollback()
	// Serialize imports for the same source even before its first row exists.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "instagram:"+in.Handle); err != nil {
		return uuid.Nil, false, err
	}
	var id uuid.UUID
	var phone, username string
	var claimed sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT p.user_id, p.claim_phone, u.username, p.claimed_at FROM professional_imports p JOIN users u ON u.id=p.user_id WHERE instagram_handle=$1 FOR UPDATE OF p,u`, in.Handle).Scan(&id, &phone, &username, &claimed)
	if err == nil {
		if claimed.Valid || phone != in.ClaimPhone || username != in.Username {
			return uuid.Nil, false, errutil.ErrAlreadyExists
		}
		return id, false, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, false, err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE phone=$1 OR username=$2)`, in.ClaimPhone, in.Username).Scan(&exists); err != nil {
		return uuid.Nil, false, err
	}
	if exists {
		return uuid.Nil, false, errutil.ErrAlreadyExists
	}
	id = uuid.New()
	_, err = tx.ExecContext(ctx, `INSERT INTO users (id,username,first_name,last_name,bio,role,auth_provider,verified) VALUES ($1,$2,$3,$4,$5,'user','local',false)`, id, in.Username, in.FirstName, in.LastName, in.Bio)
	if err != nil {
		return uuid.Nil, false, importConflict(err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO professional_imports (instagram_handle,user_id,claim_phone,consent_reference,created_by_staff_id) VALUES ($1,$2,$3,$4,$5)`, in.Handle, id, in.ClaimPhone, in.ConsentReference, in.StaffID)
	if err != nil {
		return uuid.Nil, false, importConflict(err)
	}
	return id, true, tx.Commit()
}

func (r *professionalImportRepository) GetUnclaimed(ctx context.Context, handle string) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.db.QueryRowContext(ctx, `SELECT p.user_id FROM professional_imports p JOIN users u ON u.id=p.user_id WHERE p.instagram_handle=$1 AND p.claimed_at IS NULL AND NOT u.verified AND u.phone IS NULL AND u.email IS NULL AND u.password_hash IS NULL AND NOT u.is_banned AND NOT u.deletion_pending`, handle).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, errutil.ErrNotFound
	}
	return id, err
}

// ClaimPending is called ONLY after a valid OTP has been consumed. Returning
// nil,nil means this phone has no pending import; normal registration continues.
func (r *professionalImportRepository) ClaimPending(ctx context.Context, phone string) (*models.User, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id uuid.UUID
	err = tx.QueryRowContext(ctx, `SELECT user_id FROM professional_imports WHERE claim_phone=$1 AND claim_phone NOT LIKE '+000%' AND claimed_at IS NULL FOR UPDATE`, phone).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// A phone already attached to another account is a conflict, never a merge.
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE phone=$1 AND id<>$2)`, phone, id).Scan(&exists); err != nil {
		return nil, err
	}
	if exists {
		return nil, errutil.ErrAlreadyExists
	}
	result, err := tx.ExecContext(ctx, `UPDATE users SET phone=$1,verified=true,auth_provider='phone',updated_at=now() WHERE id=$2 AND phone IS NULL AND email IS NULL AND password_hash IS NULL AND NOT verified AND NOT is_banned AND NOT deletion_pending`, phone, id)
	if err != nil {
		return nil, importConflict(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, errutil.ErrAlreadyExists
	}
	if _, err = tx.ExecContext(ctx, `UPDATE professional_imports SET claimed_at=now() WHERE user_id=$1`, id); err != nil {
		return nil, err
	}
	user, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id=$1`, id))
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return user, nil
}

func (r *professionalImportRepository) Lookup(ctx context.Context, id uuid.UUID, handle string) (*ProfessionalImportAccount, error) {
	var out ProfessionalImportAccount
	err := r.db.QueryRowContext(ctx, `SELECT p.user_id,p.instagram_handle,u.username,p.claim_phone,p.claimed_at IS NOT NULL FROM professional_imports p JOIN users u ON u.id=p.user_id WHERE p.user_id=$1 OR p.instagram_handle=$2`, id, handle).Scan(&out.UserID, &out.InstagramHandle, &out.Username, &out.ClaimPhone, &out.Claimed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errutil.ErrNotFound
	}
	return &out, err
}

// SetClaimPhone changes a reservation, never an account credential. Locking
// the same row as OTP claim prevents a race with the professional claiming it.
func (r *professionalImportRepository) SetClaimPhone(ctx context.Context, id uuid.UUID, expected, phone string) (*ProfessionalImportAccount, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var out ProfessionalImportAccount
	err = tx.QueryRowContext(ctx, `SELECT p.user_id,p.instagram_handle,u.username,p.claim_phone FROM professional_imports p JOIN users u ON u.id=p.user_id WHERE p.user_id=$1 AND p.claimed_at IS NULL AND NOT u.verified AND u.phone IS NULL AND u.email IS NULL AND u.password_hash IS NULL AND NOT u.is_banned AND NOT u.deletion_pending FOR UPDATE OF p,u`, id).Scan(&out.UserID, &out.InstagramHandle, &out.Username, &out.ClaimPhone)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errutil.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if out.ClaimPhone != expected {
		return nil, errutil.ErrAlreadyExists
	}
	var used bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE phone=$1) OR EXISTS(SELECT 1 FROM professional_imports WHERE claim_phone=$1 AND user_id<>$2)`, phone, id).Scan(&used)
	if err != nil {
		return nil, err
	}
	if used {
		return nil, errutil.ErrAlreadyExists
	}
	_, err = tx.ExecContext(ctx, `UPDATE professional_imports SET claim_phone=$1 WHERE user_id=$2 AND claimed_at IS NULL`, phone, id)
	if err != nil {
		return nil, importConflict(err)
	}
	out.ClaimPhone = phone
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &out, nil
}
