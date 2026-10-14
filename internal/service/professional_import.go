package service

import (
	"context"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"vihi-user-service/internal/repository"
	"vihi-user-service/pkg/errutil"
)

var instagramHandlePattern = regexp.MustCompile(`^[a-z0-9_][a-z0-9_.]{0,29}$`)
var importUsernamePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{2,49}$`)
var importPhonePattern = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)

// Explicitly invalid dialing prefix; these reservations cannot be OTP-claimed.
var importPlaceholderPhonePattern = regexp.MustCompile(`^\+000[0-9]{9}$`)

func (s *UserService) SetProfessionalImportRepository(repo repository.ProfessionalImportRepository) {
	s.professionalImportRepo = repo
}

func (s *UserService) PrepareProfessionalImport(ctx context.Context, in repository.ProfessionalImportInput) (uuid.UUID, bool, error) {
	in.Handle = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(in.Handle, "@")))
	in.Username = strings.TrimSpace(in.Username)
	in.ClaimPhone = strings.TrimSpace(in.ClaimPhone)
	in.ConsentReference = strings.TrimSpace(in.ConsentReference)
	if !instagramHandlePattern.MatchString(in.Handle) || !importUsernamePattern.MatchString(in.Username) || !(importPhonePattern.MatchString(in.ClaimPhone) || importPlaceholderPhonePattern.MatchString(in.ClaimPhone)) || in.StaffID == uuid.Nil || len(in.ConsentReference) == 0 || len(in.ConsentReference) > 1000 || len(in.FirstName) > 100 || len(in.LastName) > 100 || len(in.Bio) > 5000 {
		return uuid.Nil, false, errutil.NewInvalidArgumentError(ctx, "valid Instagram handle, username, E.164 claim phone, consent reference and staff actor are required", nil)
	}
	if s.professionalImportRepo == nil {
		return uuid.Nil, false, errutil.NewInternalError(ctx, "professional import storage is not configured")
	}
	return s.professionalImportRepo.Prepare(ctx, in)
}

func (s *UserService) LookupProfessionalImport(ctx context.Context, id uuid.UUID, handle string) (*repository.ProfessionalImportAccount, error) {
	handle = strings.ToLower(strings.TrimSpace(handle))
	if (id == uuid.Nil) == (handle == "") || (handle != "" && !instagramHandlePattern.MatchString(handle)) {
		return nil, errutil.NewInvalidArgumentError(ctx, "one user ID or Instagram handle is required", nil)
	}
	if s.professionalImportRepo == nil {
		return nil, errutil.NewInternalError(ctx, "professional import storage is not configured")
	}
	return s.professionalImportRepo.Lookup(ctx, id, handle)
}

func (s *UserService) SetProfessionalImportClaimPhone(ctx context.Context, id uuid.UUID, expected, phone string, staffID uuid.UUID) (*repository.ProfessionalImportAccount, error) {
	phone = strings.TrimSpace(phone)
	if id == uuid.Nil || staffID == uuid.Nil || expected == "" || !importPhonePattern.MatchString(phone) {
		return nil, errutil.NewInvalidArgumentError(ctx, "user ID, staff actor, expected claim phone and real E.164 phone are required", nil)
	}
	if s.professionalImportRepo == nil {
		return nil, errutil.NewInternalError(ctx, "professional import storage is not configured")
	}
	return s.professionalImportRepo.SetClaimPhone(ctx, id, expected, phone)
}

func (s *UserService) GetProfessionalImport(ctx context.Context, handle string) (uuid.UUID, error) {
	if s.professionalImportRepo == nil {
		return uuid.Nil, errutil.NewInternalError(ctx, "professional import storage is not configured")
	}
	return s.professionalImportRepo.GetUnclaimed(ctx, strings.ToLower(strings.TrimSpace(handle)))
}
