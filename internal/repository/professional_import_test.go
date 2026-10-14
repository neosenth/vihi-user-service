package repository

import (
	"context"
	"database/sql/driver"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"vihi-user-service/pkg/errutil"
)

func TestImportPrepareRejectsExistingIdentityWithoutWrites(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewProfessionalImportRepository(db)
	mock.ExpectBegin()
	mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT p.user_id`).WillReturnRows(sqlmock.NewRows([]string{"user_id", "claim_phone", "username", "claimed_at"}))
	mock.ExpectQuery(`SELECT EXISTS`).WithArgs("+15551234567", "existing_user").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()
	_, _, err = repo.Prepare(context.Background(), ProfessionalImportInput{Handle: "example", Username: "existing_user", ClaimPhone: "+15551234567", StaffID: uuid.New()})
	require.ErrorIs(t, err, errutil.ErrAlreadyExists)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestImportClaimPhoneChangesFailClosed(t *testing.T) {
	for _, test := range []struct {
		name, stored string
		exists, used bool
		want         error
	}{
		{"claimed account", "", false, false, errutil.ErrNotFound},
		{"stale reservation", "+919999999999", true, false, errutil.ErrAlreadyExists},
		{"phone already owned", "+000123456789", true, true, errutil.ErrAlreadyExists},
		{"replace placeholder", "+000123456789", true, false, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			id := uuid.New()
			mock.ExpectBegin()
			rows := sqlmock.NewRows([]string{"user_id", "instagram_handle", "username", "claim_phone"})
			if test.exists {
				rows.AddRow(id, "example", "example_pro", test.stored)
			}
			mock.ExpectQuery(`SELECT p.user_id`).WithArgs(id).WillReturnRows(rows)
			if test.exists && test.stored == "+000123456789" {
				mock.ExpectQuery(`SELECT EXISTS`).WithArgs("+919980118729", id).WillReturnRows(sqlmock.NewRows([]string{"used"}).AddRow(test.used))
			}
			if test.want == nil {
				mock.ExpectExec(`UPDATE professional_imports SET claim_phone`).WithArgs("+919980118729", id).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			out, err := NewProfessionalImportRepository(db).SetClaimPhone(context.Background(), id, "+000123456789", "+919980118729")
			if test.want != nil {
				require.ErrorIs(t, err, test.want)
				require.Nil(t, out)
			} else {
				require.NoError(t, err)
				require.Equal(t, id, out.UserID)
				require.Equal(t, "+919980118729", out.ClaimPhone)
				require.False(t, out.Claimed)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestImportPrepareRollsBackUserIfReservationConflicts(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := NewProfessionalImportRepository(db)
	mock.ExpectBegin()
	mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT p.user_id`).WillReturnRows(sqlmock.NewRows([]string{"user_id", "claim_phone", "username", "claimed_at"}))
	mock.ExpectQuery(`SELECT EXISTS`).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectExec(`INSERT INTO users`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO professional_imports`).WillReturnError(&pq.Error{Code: "23505"})
	mock.ExpectRollback()
	_, _, err = repo.Prepare(context.Background(), ProfessionalImportInput{Handle: "example", Username: "example_pro", ClaimPhone: "+15551234567", StaffID: uuid.New()})
	require.ErrorIs(t, err, errutil.ErrAlreadyExists)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestImportClaimRejectsPhoneAlreadyOwnedByAnotherAccount(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	id := uuid.New()
	phone := "+15551234567"
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT user_id FROM professional_imports`).WithArgs(phone).WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(id))
	mock.ExpectQuery(`SELECT EXISTS`).WithArgs(phone, id).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()
	_, err = NewProfessionalImportRepository(db).ClaimPending(context.Background(), phone)
	require.ErrorIs(t, err, errutil.ErrAlreadyExists)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestImportClaimIsAtomicAndPreservesUserID(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	id := uuid.New()
	phone := "+15551234567"
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT user_id FROM professional_imports`).WithArgs(phone).WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(id))
	mock.ExpectQuery(`SELECT EXISTS`).WithArgs(phone, id).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectExec(`UPDATE users SET phone`).WithArgs(phone, id).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE professional_imports SET claimed_at`).WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
	columns := strings.Split(userColumns, ",")
	values := make([]driver.Value, len(columns))
	for i, c := range columns {
		columns[i] = strings.TrimSpace(c)
		switch columns[i] {
		case "id":
			values[i] = id.String()
		case "username":
			values[i] = "example_pro"
		case "phone":
			values[i] = phone
		case "role":
			values[i] = "user"
		case "auth_provider":
			values[i] = "phone"
		case "verified":
			values[i] = true
		case "is_banned", "deletion_pending":
			values[i] = false
		case "username_change_count", "follower_count", "following_count":
			values[i] = int64(0)
		case "created_at", "updated_at":
			values[i] = time.Now()
		}
	}
	mock.ExpectQuery(`SELECT .* FROM users WHERE id`).WithArgs(id).WillReturnRows(sqlmock.NewRows(columns).AddRow(values...))
	mock.ExpectCommit()
	user, err := NewProfessionalImportRepository(db).ClaimPending(context.Background(), phone)
	require.NoError(t, err)
	require.Equal(t, id, user.ID)
	require.True(t, user.Verified)
	require.Equal(t, phone, *user.Phone)
	require.Nil(t, user.PasswordHash)
	require.NoError(t, mock.ExpectationsWereMet())
}
