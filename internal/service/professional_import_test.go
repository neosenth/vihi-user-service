package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/repository"
	"vihi-user-service/pkg/errutil"
)

type claimTestRepository struct {
	user  *models.User
	calls int
	err   error
}

func (r *claimTestRepository) Prepare(context.Context, repository.ProfessionalImportInput) (uuid.UUID, bool, error) {
	return uuid.Nil, false, nil
}
func (r *claimTestRepository) GetUnclaimed(context.Context, string) (uuid.UUID, error) {
	return uuid.Nil, errutil.ErrNotFound
}
func (r *claimTestRepository) Lookup(context.Context, uuid.UUID, string) (*repository.ProfessionalImportAccount, error) {
	return nil, errutil.ErrNotFound
}
func (r *claimTestRepository) SetClaimPhone(context.Context, uuid.UUID, string, string) (*repository.ProfessionalImportAccount, error) {
	return nil, errutil.ErrNotFound
}
func (r *claimTestRepository) ClaimPending(_ context.Context, phone string) (*models.User, error) {
	r.calls++
	if r.user != nil {
		r.user.Phone = &phone
		r.user.Verified = true
	}
	return r.user, r.err
}

func TestImportedProfessionalClaimRequiresOTPAndPreservesIdentity(t *testing.T) {
	for _, test := range []struct {
		name, code string
		wantClaim  bool
	}{{"wrong OTP", "000000", false}, {"valid OTP", "123456", true}} {
		t.Run(test.name, func(t *testing.T) {
			svc := mustNewUserService(t)
			ctx := context.Background()
			user := seedUser(t, svc, "imported_professional")
			user.Verified = false
			repo := &claimTestRepository{user: user}
			svc.SetProfessionalImportRepository(repo)
			phone := "+15551234567"
			require.NoError(t, svc.phoneOTPRepo.Create(ctx, &models.PhoneLoginOTP{ID: uuid.New(), Phone: phone, Code: "123456", ExpiresAt: time.Now().Add(time.Minute)}))
			got, access, _, _, isNew, err := svc.VerifyPhoneLoginOTP(ctx, phone, test.code, "claim-device", "test")
			if !test.wantClaim {
				require.Error(t, err)
				require.Zero(t, repo.calls)
				require.Nil(t, user.Phone)
				return
			}
			require.NoError(t, err)
			require.Equal(t, user.ID, got.ID)
			require.False(t, isNew)
			require.Equal(t, 1, repo.calls)
			require.NotEmpty(t, access)
			id, _, _, _, _, _, err := svc.ValidateToken(ctx, access)
			require.NoError(t, err)
			require.Equal(t, user.ID, id)
		})
	}
}

func TestImportedProfessionalClaimConflictDoesNotCreateAccount(t *testing.T) {
	svc := mustNewUserService(t)
	ctx := context.Background()
	repo := &claimTestRepository{err: errutil.ErrAlreadyExists}
	svc.SetProfessionalImportRepository(repo)
	phone := "+15551234568"
	require.NoError(t, svc.phoneOTPRepo.Create(ctx, &models.PhoneLoginOTP{ID: uuid.New(), Phone: phone, Code: "123456", ExpiresAt: time.Now().Add(time.Minute)}))
	_, _, _, _, _, err := svc.VerifyPhoneLoginOTP(ctx, phone, "123456", "claim-device", "test")
	require.ErrorIs(t, err, errutil.ErrAlreadyExists)
	_, err = svc.userRepo.GetByPhone(ctx, phone)
	require.ErrorIs(t, err, errutil.ErrNotFound)
}
