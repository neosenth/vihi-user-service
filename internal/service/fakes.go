package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/models"
	"vihi-user-service/internal/repository"
	"vihi-user-service/pkg/errutil"
	"vihi-user-service/pkg/google"

	"github.com/google/uuid"
)

// DefaultTestConfig returns a minimal config for unit tests.
func DefaultTestConfig() *config.Config {
	cooldown := 10 * time.Second
	expiry := 10 * time.Minute
	return &config.Config{
		Auth: config.AuthConfig{
			JWTSecret:          "test-jwt-secret-32-chars-long!!",
			AccessTokenExpiry:  15 * time.Minute,
			RefreshTokenExpiry: 7 * 24 * time.Hour,
		},
		OTP: config.OTPConfig{
			Expiry:   expiry,
			Cooldown: cooldown,
		},
		Service: config.ServiceConfig{
			DefaultPageSize:    10,
			MaxPageSize:        100,
			MaxSessionsPerUser: 5,
		},
		Password: config.PasswordConfig{
			MinLength:        8,
			RequireUppercase: true,
			RequireLowercase: true,
			RequireNumber:    true,
			RequireSpecial:   true,
		},
		Media: config.MediaConfig{
			BucketName: "test-bucket",
			CDNDomain:  "",
			AuthSecret: "",
		},
	}
}

// MockPublisher is a no-op publisher for tests.
type MockPublisher struct{}

func (m *MockPublisher) PublishEmailOTP(ctx context.Context, email, userName, otp, templateName, subject string) error {
	return nil
}
func (m *MockPublisher) PublishSMSOTP(ctx context.Context, phone, otp, templateName, androidSmsRetrieverAppHash string) error {
	return nil
}
func (m *MockPublisher) PublishFollowEvent(
	ctx context.Context,
	eventID, aggregateKey, followerID, followingID string,
	followerCount int64,
	reciprocalFollowExists *bool,
	followerDisplayName, followerUsername, followerAvatarURL string,
) error {
	return nil
}

func (m *MockPublisher) PublishUnfollowEvent(
	ctx context.Context,
	eventID, aggregateKey, followerID, followingID string,
	reciprocalFollowExists *bool,
) error {
	return nil
}

func (m *MockPublisher) PublishAccountDeletionEvent(ctx context.Context, eventType, eventID, aggregateKey string, data map[string]any) error {
	return nil
}

func (m *MockPublisher) PublishProviderApplicationDecision(ctx context.Context, eventType, userID, reason string) error {
	return nil
}

// MockGoogleOAuth is a mock Google OAuth provider for tests (returns error by default).
type MockGoogleOAuth struct {
	VerifyIDTokenFunc         func(ctx context.Context, idToken string) (*google.GoogleTokenClaims, error)
	GetAuthURLFunc            func(redirectURI, state string) string
	ExchangeCodeAndVerifyFunc func(ctx context.Context, code, redirectURI string) (*google.GoogleTokenClaims, error)
}

func (m *MockGoogleOAuth) VerifyIDToken(ctx context.Context, idToken string) (*google.GoogleTokenClaims, error) {
	if m.VerifyIDTokenFunc != nil {
		return m.VerifyIDTokenFunc(ctx, idToken)
	}
	return nil, errors.New("mock: VerifyIDToken not configured")
}

func (m *MockGoogleOAuth) GetAuthURL(redirectURI, state string) string {
	if m.GetAuthURLFunc != nil {
		return m.GetAuthURLFunc(redirectURI, state)
	}
	return "https://accounts.google.com/o/oauth2/v2/auth?redirect_uri=" + redirectURI
}

func (m *MockGoogleOAuth) ExchangeCodeAndVerify(ctx context.Context, code, redirectURI string) (*google.GoogleTokenClaims, error) {
	if m.ExchangeCodeAndVerifyFunc != nil {
		return m.ExchangeCodeAndVerifyFunc(ctx, code, redirectURI)
	}
	return nil, errors.New("mock: ExchangeCodeAndVerify not configured")
}

// FakeUserRepo is an in-memory UserRepository for tests.
type FakeUserRepo struct {
	mu                                       sync.RWMutex
	byID                                     map[uuid.UUID]*models.User
	byEmail, byUsername, byPhone, byGoogleID map[string]*models.User
	deletionJobs                             map[uuid.UUID]*models.AccountDeletionJob
	accountDeletionMediaURLs                 map[uuid.UUID][]string
}

func NewFakeUserRepo() *FakeUserRepo {
	return &FakeUserRepo{
		byID:                     make(map[uuid.UUID]*models.User),
		byEmail:                  make(map[string]*models.User),
		byUsername:               make(map[string]*models.User),
		byPhone:                  make(map[string]*models.User),
		byGoogleID:               make(map[string]*models.User),
		deletionJobs:             make(map[uuid.UUID]*models.AccountDeletionJob),
		accountDeletionMediaURLs: make(map[uuid.UUID][]string),
	}
}

func (f *FakeUserRepo) Create(ctx context.Context, user *models.User) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byID[user.ID] = cloneUser(user)
	if user.Email != nil {
		f.byEmail[*user.Email] = f.byID[user.ID]
	}
	f.byUsername[user.Username] = f.byID[user.ID]
	if user.Phone != nil {
		f.byPhone[*user.Phone] = f.byID[user.ID]
	}
	if user.GoogleID != nil {
		f.byGoogleID[*user.GoogleID] = f.byID[user.ID]
	}
	return nil
}

func cloneUser(u *models.User) *models.User {
	if u == nil {
		return nil
	}
	cp := *u
	return &cp
}

func (f *FakeUserRepo) GetByID(ctx context.Context, id uuid.UUID) (*models.User, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	u, ok := f.byID[id]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	return cloneUser(u), nil
}

func (f *FakeUserRepo) GetByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]*models.User, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make(map[uuid.UUID]*models.User, len(ids))
	for _, id := range ids {
		if u, ok := f.byID[id]; ok {
			out[id] = cloneUser(u)
		}
	}
	return out, nil
}

func (f *FakeUserRepo) GetByEmail(ctx context.Context, email string) (*models.User, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	u, ok := f.byEmail[email]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	return cloneUser(u), nil
}

func (f *FakeUserRepo) GetByUsername(ctx context.Context, username string) (*models.User, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	u, ok := f.byUsername[username]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	return cloneUser(u), nil
}

func (f *FakeUserRepo) GetByPhone(ctx context.Context, phone string) (*models.User, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	u, ok := f.byPhone[phone]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	return cloneUser(u), nil
}

func (f *FakeUserRepo) GetByGoogleID(ctx context.Context, googleID string) (*models.User, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	u, ok := f.byGoogleID[googleID]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	return cloneUser(u), nil
}

func (f *FakeUserRepo) Update(ctx context.Context, user *models.User) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.byID[user.ID]; !ok {
		return errutil.ErrNotFound
	}
	old := f.byID[user.ID]
	if old.Email != nil {
		delete(f.byEmail, *old.Email)
	}
	delete(f.byUsername, old.Username)
	if old.Phone != nil {
		delete(f.byPhone, *old.Phone)
	}
	if old.GoogleID != nil {
		delete(f.byGoogleID, *old.GoogleID)
	}
	f.byID[user.ID] = cloneUser(user)
	if user.Email != nil {
		f.byEmail[*user.Email] = f.byID[user.ID]
	}
	f.byUsername[user.Username] = f.byID[user.ID]
	if user.Phone != nil {
		f.byPhone[*user.Phone] = f.byID[user.ID]
	}
	if user.GoogleID != nil {
		f.byGoogleID[*user.GoogleID] = f.byID[user.ID]
	}
	return nil
}

func (f *FakeUserRepo) UpdatePassword(ctx context.Context, userID uuid.UUID, passwordHash string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[userID]
	if !ok {
		return errutil.ErrNotFound
	}
	hash := passwordHash
	u.PasswordHash = &hash
	return nil
}

func (f *FakeUserRepo) UpdateRole(ctx context.Context, userID uuid.UUID, role string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[userID]
	if !ok {
		return errutil.ErrNotFound
	}
	u.Role = role
	return nil
}

func (f *FakeUserRepo) Delete(ctx context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[id]
	if !ok {
		return errutil.ErrNotFound
	}
	delete(f.byID, id)
	if u.Email != nil {
		delete(f.byEmail, *u.Email)
	}
	delete(f.byUsername, u.Username)
	if u.Phone != nil {
		delete(f.byPhone, *u.Phone)
	}
	if u.GoogleID != nil {
		delete(f.byGoogleID, *u.GoogleID)
	}
	return nil
}

func (f *FakeUserRepo) List(ctx context.Context, limit, offset int) ([]*models.User, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var list []*models.User
	for _, u := range f.byID {
		list = append(list, cloneUser(u))
	}
	if offset >= len(list) {
		return nil, nil
	}
	list = list[offset:]
	if limit < len(list) {
		list = list[:limit]
	}
	return list, nil
}

func (f *FakeUserRepo) Count(ctx context.Context) (int64, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return int64(len(f.byID)), nil
}

func (f *FakeUserRepo) Search(ctx context.Context, query string, limit, offset int) ([]*models.User, int64, error) {
	users, err := f.List(ctx, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	total, _ := f.Count(ctx)
	return users, total, nil
}

func (f *FakeUserRepo) SearchImproved(ctx context.Context, query string, limit, offset int) ([]*models.User, int64, error) {
	return f.Search(ctx, query, limit, offset)
}

func (f *FakeUserRepo) ListForStaff(ctx context.Context, query, role string, banned, deletionPending *bool, limit, offset int) ([]*models.User, int64, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var match []*models.User
	query = strings.ToLower(strings.TrimSpace(query))
	for _, u := range f.byID {
		if role != "" && u.Role != role {
			continue
		}
		if banned != nil && u.IsBanned != *banned {
			continue
		}
		if deletionPending != nil && u.DeletionPending != *deletionPending {
			continue
		}
		if query != "" {
			haystack := strings.ToLower(u.Username)
			if u.Email != nil {
				haystack += " " + strings.ToLower(*u.Email)
			}
			if u.Phone != nil {
				haystack += " " + strings.ToLower(*u.Phone)
			}
			if u.FirstName != nil {
				haystack += " " + strings.ToLower(*u.FirstName)
			}
			if u.LastName != nil {
				haystack += " " + strings.ToLower(*u.LastName)
			}
			if !strings.Contains(haystack, query) {
				continue
			}
		}
		match = append(match, cloneUser(u))
	}
	total := int64(len(match))
	if offset >= len(match) {
		return nil, total, nil
	}
	match = match[offset:]
	if limit < len(match) {
		match = match[:limit]
	}
	return match, total, nil
}

func (f *FakeUserRepo) StatsForStaff(ctx context.Context, since time.Time) (int64, int64, int64, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var newUsers, bannedUsers int64
	for _, u := range f.byID {
		if !u.CreatedAt.IsZero() && !u.CreatedAt.Before(since) {
			newUsers++
		}
		if u.IsBanned {
			bannedUsers++
		}
	}
	return int64(len(f.byID)), newUsers, bannedUsers, nil
}

func (f *FakeUserRepo) ExistsEmail(ctx context.Context, email string) (bool, error) {
	_, err := f.GetByEmail(ctx, email)
	return err == nil, nil
}

func (f *FakeUserRepo) ExistsUsername(ctx context.Context, username string) (bool, error) {
	_, err := f.GetByUsername(ctx, username)
	return err == nil, nil
}

func (f *FakeUserRepo) ExistsPhone(ctx context.Context, phone string) (bool, error) {
	_, err := f.GetByPhone(ctx, phone)
	return err == nil, nil
}

func (f *FakeUserRepo) GetByRole(ctx context.Context, role string, limit, offset int) ([]*models.User, int64, error) {
	f.mu.RLock()
	var match []*models.User
	for _, u := range f.byID {
		if u.Role == role {
			match = append(match, cloneUser(u))
		}
	}
	f.mu.RUnlock()
	total := int64(len(match))
	if offset >= len(match) {
		return nil, total, nil
	}
	match = match[offset:]
	if limit < len(match) {
		match = match[:limit]
	}
	return match, total, nil
}

func (f *FakeUserRepo) Ban(ctx context.Context, userID, bannedBy uuid.UUID, reason string, until *time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[userID]
	if !ok {
		return errutil.ErrNotFound
	}
	u.IsBanned = true
	u.BanReason = &reason
	u.BannedUntil = until
	u.BannedBy = &bannedBy
	t := time.Now()
	u.BannedAt = &t
	return nil
}

func (f *FakeUserRepo) Unban(ctx context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[userID]
	if !ok {
		return errutil.ErrNotFound
	}
	u.IsBanned = false
	u.BanReason = nil
	u.BannedUntil = nil
	u.BannedAt = nil
	u.BannedBy = nil
	return nil
}

func (f *FakeUserRepo) UnlinkGoogle(ctx context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[userID]
	if !ok {
		return errutil.ErrNotFound
	}
	if u.GoogleID != nil {
		delete(f.byGoogleID, *u.GoogleID)
		u.GoogleID = nil
	}
	return nil
}

func (f *FakeUserRepo) MarkVerified(ctx context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[userID]
	if !ok {
		return errutil.ErrNotFound
	}
	u.Verified = true
	return nil
}

func (f *FakeUserRepo) SetDeletionPending(ctx context.Context, userID uuid.UUID, scheduledAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[userID]
	if !ok {
		return errutil.ErrNotFound
	}
	u.DeletionPending = true
	u.DeletionScheduledAt = &scheduledAt
	t := time.Now()
	u.DeletionRequestedAt = &t
	job, ok := f.deletionJobs[userID]
	if !ok {
		job = &models.AccountDeletionJob{
			ID:        uuid.New(),
			UserID:    userID,
			CreatedAt: t,
		}
		f.deletionJobs[userID] = job
	}
	job.Status = "scheduled"
	job.ScheduledAt = scheduledAt
	job.RequestedAt = t
	job.PurgeRequestedAt = nil
	job.FinalizedAt = nil
	job.LastError = nil
	job.UpdatedAt = t
	return nil
}

func (f *FakeUserRepo) CancelDeletion(ctx context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[userID]
	if !ok {
		return errutil.ErrNotFound
	}
	u.DeletionPending = false
	u.DeletionScheduledAt = nil
	u.DeletionRequestedAt = nil
	if job, ok := f.deletionJobs[userID]; ok {
		job.Status = "cancelled"
		job.UpdatedAt = time.Now()
	}
	return nil
}

func (f *FakeUserRepo) GetDeletionJobByUser(ctx context.Context, userID uuid.UUID) (*models.AccountDeletionJob, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	job, ok := f.deletionJobs[userID]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	cp := *job
	return &cp, nil
}

func (f *FakeUserRepo) ListDueDeletionJobs(ctx context.Context, now time.Time, limit int) ([]*models.AccountDeletionJob, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var jobs []*models.AccountDeletionJob
	for _, job := range f.deletionJobs {
		if (job.Status == "scheduled" || job.Status == "purge_requested" || job.Status == "running" || job.Status == "failed") && !job.ScheduledAt.After(now) {
			cp := *job
			jobs = append(jobs, &cp)
		}
	}
	if limit > 0 && len(jobs) > limit {
		jobs = jobs[:limit]
	}
	return jobs, nil
}

func (f *FakeUserRepo) MarkDeletionJobPurgeRequested(ctx context.Context, jobID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, job := range f.deletionJobs {
		if job.ID == jobID {
			now := time.Now()
			job.Status = "purge_requested"
			job.PurgeRequestedAt = &now
			job.UpdatedAt = now
			return nil
		}
	}
	return errutil.ErrNotFound
}

func (f *FakeUserRepo) MarkDeletionTaskRunning(ctx context.Context, jobID uuid.UUID, serviceName string) error {
	return nil
}

func (f *FakeUserRepo) MarkDeletionTaskCompleted(ctx context.Context, jobID uuid.UUID, serviceName string) error {
	return nil
}

func (f *FakeUserRepo) MarkDeletionTaskFailed(ctx context.Context, jobID uuid.UUID, serviceName, message string) error {
	return nil
}

func (f *FakeUserRepo) AllDeletionTasksCompleted(ctx context.Context, jobID uuid.UUID) (bool, error) {
	return true, nil
}

func (f *FakeUserRepo) ListAccountDeletionMediaURLs(ctx context.Context, userID uuid.UUID) ([]string, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	urls := append([]string(nil), f.accountDeletionMediaURLs[userID]...)
	if u, ok := f.byID[userID]; ok && u.AvatarURL != nil && strings.TrimSpace(*u.AvatarURL) != "" {
		urls = append(urls, strings.TrimSpace(*u.AvatarURL))
	}
	return urls, nil
}

func (f *FakeUserRepo) PurgeUserLocalData(ctx context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.byID[userID]
	if !ok {
		return errutil.ErrNotFound
	}
	if u.Email != nil {
		delete(f.byEmail, *u.Email)
	}
	if u.Phone != nil {
		delete(f.byPhone, *u.Phone)
	}
	if u.GoogleID != nil {
		delete(f.byGoogleID, *u.GoogleID)
	}
	delete(f.byUsername, u.Username)
	u.Username = "deleted_" + strings.ReplaceAll(userID.String(), "-", "")
	u.Email = nil
	u.Phone = nil
	u.PasswordHash = nil
	u.AvatarURL = nil
	u.Bio = nil
	u.FirstName = nil
	u.LastName = nil
	u.Gender = nil
	u.DateOfBirth = nil
	u.Country = nil
	u.AuthProvider = "local"
	u.GoogleID = nil
	u.Verified = false
	u.DeletionPending = false
	u.DeletionScheduledAt = nil
	u.DeletionRequestedAt = nil
	f.byUsername[u.Username] = u
	return nil
}

func (f *FakeUserRepo) FinalizeDeletionJob(ctx context.Context, jobID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, job := range f.deletionJobs {
		if job.ID == jobID {
			now := time.Now()
			job.Status = "completed"
			job.FinalizedAt = &now
			job.UpdatedAt = now
			return nil
		}
	}
	return errutil.ErrNotFound
}

// FakeSessionRepo is an in-memory SessionRepository for tests.
type FakeSessionRepo struct {
	mu      sync.RWMutex
	byID    map[uuid.UUID]*models.Session
	byToken map[string]*models.Session
	byUser  map[uuid.UUID][]*models.Session
}

func NewFakeSessionRepo() *FakeSessionRepo {
	return &FakeSessionRepo{
		byID:    make(map[uuid.UUID]*models.Session),
		byToken: make(map[string]*models.Session),
		byUser:  make(map[uuid.UUID][]*models.Session),
	}
}

func (f *FakeSessionRepo) Create(ctx context.Context, session *models.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := *session
	f.byID[session.ID] = &s
	f.byToken[session.Token] = &s
	f.byToken[session.RefreshToken] = &s
	f.byUser[session.UserID] = append(f.byUser[session.UserID], &s)
	return nil
}

func (f *FakeSessionRepo) GetByToken(ctx context.Context, token string) (*models.Session, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	s, ok := f.byToken[token]
	if !ok || s.ExpiresAt.Before(time.Now()) {
		return nil, errutil.ErrNotFound
	}
	cp := *s
	return &cp, nil
}

func (f *FakeSessionRepo) GetByRefreshToken(ctx context.Context, refreshToken string) (*models.Session, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	s, ok := f.byToken[refreshToken]
	if !ok || s.ExpiresAt.Before(time.Now()) {
		return nil, errutil.ErrNotFound
	}
	cp := *s
	return &cp, nil
}

func (f *FakeSessionRepo) GetByUserID(ctx context.Context, userID uuid.UUID) ([]*models.Session, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	list := f.byUser[userID]
	out := make([]*models.Session, len(list))
	for i, s := range list {
		cp := *s
		out[i] = &cp
	}
	return out, nil
}

func (f *FakeSessionRepo) CountByUserID(ctx context.Context, userID uuid.UUID) (int, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.byUser[userID]), nil
}

func (f *FakeSessionRepo) Delete(ctx context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.byID[id]
	if !ok {
		return errutil.ErrNotFound
	}
	delete(f.byID, id)
	delete(f.byToken, s.Token)
	delete(f.byToken, s.RefreshToken)
	sl := f.byUser[s.UserID]
	for i, x := range sl {
		if x.ID == id {
			f.byUser[s.UserID] = append(sl[:i], sl[i+1:]...)
			break
		}
	}
	return nil
}

func (f *FakeSessionRepo) DeleteByRefreshToken(ctx context.Context, refreshToken string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.byToken[refreshToken]
	if !ok {
		return errutil.ErrNotFound
	}
	delete(f.byID, s.ID)
	delete(f.byToken, s.Token)
	delete(f.byToken, s.RefreshToken)
	sl := f.byUser[s.UserID]
	for i, x := range sl {
		if x.ID == s.ID {
			f.byUser[s.UserID] = append(sl[:i], sl[i+1:]...)
			break
		}
	}
	return nil
}

func (f *FakeSessionRepo) DeleteExpired(ctx context.Context) error { return nil }

func (f *FakeSessionRepo) Update(ctx context.Context, session *models.Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.byID[session.ID]; !ok {
		return errutil.ErrNotFound
	}
	delete(f.byToken, f.byID[session.ID].Token)
	delete(f.byToken, f.byID[session.ID].RefreshToken)
	s := *session
	f.byID[session.ID] = &s
	f.byToken[session.Token] = &s
	f.byToken[session.RefreshToken] = &s
	return nil
}

func (f *FakeSessionRepo) DeleteOldestByUserID(ctx context.Context, userID uuid.UUID, keepCount int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	sl := f.byUser[userID]
	if len(sl) <= keepCount {
		return nil
	}
	toDel := len(sl) - keepCount
	for i := 0; i < toDel; i++ {
		s := sl[i]
		delete(f.byID, s.ID)
		delete(f.byToken, s.Token)
		delete(f.byToken, s.RefreshToken)
	}
	f.byUser[userID] = sl[toDel:]
	return nil
}

func (f *FakeSessionRepo) DeleteAllByUserID(ctx context.Context, userID uuid.UUID, excludeSessionID *uuid.UUID) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sl := f.byUser[userID]
	var kept []*models.Session
	var n int64
	for _, s := range sl {
		if excludeSessionID != nil && s.ID == *excludeSessionID {
			kept = append(kept, s)
			continue
		}
		delete(f.byID, s.ID)
		delete(f.byToken, s.Token)
		delete(f.byToken, s.RefreshToken)
		n++
	}
	f.byUser[userID] = kept
	return n, nil
}

// FakeSessionCache is an in-memory SessionCache for tests.
type FakeSessionCache struct {
	mu     sync.RWMutex
	tokens map[string]struct{}
}

func NewFakeSessionCache() *FakeSessionCache {
	return &FakeSessionCache{tokens: make(map[string]struct{})}
}

func (f *FakeSessionCache) SetAccessToken(ctx context.Context, accessToken string, ttl time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tokens[accessToken] = struct{}{}
	return nil
}

func (f *FakeSessionCache) ExistsAccessToken(ctx context.Context, accessToken string) (bool, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	_, ok := f.tokens[accessToken]
	return ok, nil
}

func (f *FakeSessionCache) DeleteByAccessToken(ctx context.Context, accessToken string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.tokens, accessToken)
	return nil
}

func (f *FakeSessionCache) DeleteByAccessTokens(ctx context.Context, accessTokens []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range accessTokens {
		delete(f.tokens, t)
	}
	return nil
}

// FakeFollowRepo is an in-memory FollowRepository for tests.
type FakeFollowRepo struct {
	mu       sync.RWMutex
	follows  []*models.Follow
	userRepo repository.UserRepository
}

func NewFakeFollowRepo(userRepo repository.UserRepository) *FakeFollowRepo {
	return &FakeFollowRepo{
		follows:  nil,
		userRepo: userRepo,
	}
}

func (f *FakeFollowRepo) Create(ctx context.Context, follow *models.Follow) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range f.follows {
		if x.FollowerID == follow.FollowerID && x.FollowingID == follow.FollowingID {
			follow.CreatedAt = x.CreatedAt
			return nil
		}
	}
	f.follows = append(f.follows, &models.Follow{
		FollowerID:  follow.FollowerID,
		FollowingID: follow.FollowingID,
		CreatedAt:   follow.CreatedAt,
	})
	return nil
}

func (f *FakeFollowRepo) Delete(ctx context.Context, followerID, followingID uuid.UUID) (*models.Follow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, x := range f.follows {
		if x.FollowerID == followerID && x.FollowingID == followingID {
			deleted := *x
			f.follows = append(f.follows[:i], f.follows[i+1:]...)
			return &deleted, nil
		}
	}
	return nil, errutil.ErrNotFound
}

func (f *FakeFollowRepo) GetFollowers(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, error) {
	f.mu.RLock()
	var ids []uuid.UUID
	for _, x := range f.follows {
		if x.FollowingID == userID {
			ids = append(ids, x.FollowerID)
		}
	}
	f.mu.RUnlock()
	if offset >= len(ids) {
		return nil, nil
	}
	ids = ids[offset:]
	if limit < len(ids) {
		ids = ids[:limit]
	}
	var out []*models.User
	for _, id := range ids {
		u, err := f.userRepo.GetByID(ctx, id)
		if err == nil {
			out = append(out, u)
		}
	}
	return out, nil
}

func (f *FakeFollowRepo) GetFollowing(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.User, error) {
	f.mu.RLock()
	var ids []uuid.UUID
	for _, x := range f.follows {
		if x.FollowerID == userID {
			ids = append(ids, x.FollowingID)
		}
	}
	f.mu.RUnlock()
	if offset >= len(ids) {
		return nil, nil
	}
	ids = ids[offset:]
	if limit < len(ids) {
		ids = ids[:limit]
	}
	var out []*models.User
	for _, id := range ids {
		u, err := f.userRepo.GetByID(ctx, id)
		if err == nil {
			out = append(out, u)
		}
	}
	return out, nil
}

func (f *FakeFollowRepo) IsFollowing(ctx context.Context, followerID, followingID uuid.UUID) (bool, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, x := range f.follows {
		if x.FollowerID == followerID && x.FollowingID == followingID {
			return true, nil
		}
	}
	return false, nil
}

func (f *FakeFollowRepo) IsFollowingBatch(ctx context.Context, followerID uuid.UUID, followingIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	result := make(map[uuid.UUID]bool, len(followingIDs))
	for _, id := range followingIDs {
		result[id] = false
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, x := range f.follows {
		if x.FollowerID == followerID {
			if _, ok := result[x.FollowingID]; ok {
				result[x.FollowingID] = true
			}
		}
	}
	return result, nil
}

func (f *FakeFollowRepo) GetRelationshipBatch(ctx context.Context, viewerID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]models.FollowRelationship, error) {
	result := make(map[uuid.UUID]models.FollowRelationship, len(targetIDs))
	for _, id := range targetIDs {
		if id == uuid.Nil {
			continue
		}
		result[id] = models.FollowRelationship{UserID: id}
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, x := range f.follows {
		if x.FollowerID == viewerID {
			if rel, ok := result[x.FollowingID]; ok {
				rel.IsFollowing = true
				result[x.FollowingID] = rel
			}
		}
		if x.FollowingID == viewerID {
			if rel, ok := result[x.FollowerID]; ok {
				rel.FollowsViewer = true
				result[x.FollowerID] = rel
			}
		}
	}
	return result, nil
}

func (f *FakeFollowRepo) CountFollowers(ctx context.Context, userID uuid.UUID) (int64, error) {
	var n int64
	f.mu.RLock()
	for _, x := range f.follows {
		if x.FollowingID == userID {
			n++
		}
	}
	f.mu.RUnlock()
	return n, nil
}

func (f *FakeFollowRepo) CountFollowing(ctx context.Context, userID uuid.UUID) (int64, error) {
	var n int64
	f.mu.RLock()
	for _, x := range f.follows {
		if x.FollowerID == userID {
			n++
		}
	}
	f.mu.RUnlock()
	return n, nil
}

// FakeOTPRepo is an in-memory OTPRepository for tests.
type FakeOTPRepo struct {
	mu   sync.RWMutex
	byID map[uuid.UUID]*models.OTP
	list []*models.OTP
}

func NewFakeOTPRepo() *FakeOTPRepo {
	return &FakeOTPRepo{
		byID: make(map[uuid.UUID]*models.OTP),
		list: nil,
	}
}

func (f *FakeOTPRepo) Create(ctx context.Context, otp *models.OTP) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o := *otp
	f.byID[otp.ID] = &o
	f.list = append(f.list, &o)
	return nil
}

func (f *FakeOTPRepo) CreateAndInvalidatePrevious(ctx context.Context, otp *models.OTP) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.list) - 1; i >= 0; i-- {
		o := f.list[i]
		if o.UserID == otp.UserID && o.Type == otp.Type && o.VerifiedAt == nil {
			delete(f.byID, o.ID)
			f.list = append(f.list[:i], f.list[i+1:]...)
		}
	}
	o := *otp
	f.byID[otp.ID] = &o
	f.list = append(f.list, &o)
	return nil
}

func (f *FakeOTPRepo) GetByCode(ctx context.Context, userID uuid.UUID, code, otpType string) (*models.OTP, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for i := len(f.list) - 1; i >= 0; i-- {
		o := f.list[i]
		if o.UserID == userID && o.Code == code && o.Type == otpType && o.ExpiresAt.After(time.Now()) {
			cp := *o
			return &cp, nil
		}
	}
	return nil, errutil.ErrNotFound
}

func (f *FakeOTPRepo) GetLatestByUserAndType(ctx context.Context, userID uuid.UUID, otpType string) (*models.OTP, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for i := len(f.list) - 1; i >= 0; i-- {
		o := f.list[i]
		if o.UserID == userID && o.Type == otpType {
			cp := *o
			return &cp, nil
		}
	}
	return nil, errutil.ErrNotFound
}

func (f *FakeOTPRepo) GetRecentByUserAndType(ctx context.Context, userID uuid.UUID, otpType string, within time.Duration) ([]*models.OTP, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	cutoff := time.Now().Add(-within)
	var out []*models.OTP
	for _, o := range f.list {
		if o.UserID == userID && o.Type == otpType && o.CreatedAt.After(cutoff) {
			cp := *o
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (f *FakeOTPRepo) InvalidatePreviousOTPs(ctx context.Context, userID uuid.UUID, otpType string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.list) - 1; i >= 0; i-- {
		o := f.list[i]
		if o.UserID == userID && o.Type == otpType && o.VerifiedAt == nil {
			delete(f.byID, o.ID)
			f.list = append(f.list[:i], f.list[i+1:]...)
		}
	}
	return nil
}

func (f *FakeOTPRepo) IncrementAttempts(ctx context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.byID[id]
	if !ok {
		return errutil.ErrNotFound
	}
	o.Attempts++
	return nil
}

func (f *FakeOTPRepo) UpdateLastSentAt(ctx context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.byID[id]
	if !ok {
		return errutil.ErrNotFound
	}
	o.LastSentAt = time.Now()
	return nil
}

func (f *FakeOTPRepo) Verify(ctx context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.byID[id]
	if !ok {
		return errutil.ErrNotFound
	}
	t := time.Now()
	o.VerifiedAt = &t
	return nil
}

func (f *FakeOTPRepo) DeleteExpired(ctx context.Context) error { return nil }

func (f *FakeOTPRepo) CountRecentByUserAndType(ctx context.Context, userID uuid.UUID, otpType string, within time.Duration) (int, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	cutoff := time.Now().Add(-within)
	var n int
	for _, o := range f.list {
		if o.UserID == userID && o.Type == otpType && o.CreatedAt.After(cutoff) {
			n++
		}
	}
	return n, nil
}

// FakePhoneOTPRepo is an in-memory PhoneOTPRepository for tests.
type FakePhoneOTPRepo struct {
	mu      sync.RWMutex
	byID    map[uuid.UUID]*models.PhoneLoginOTP
	byPhone map[string][]*models.PhoneLoginOTP
}

func NewFakePhoneOTPRepo() *FakePhoneOTPRepo {
	return &FakePhoneOTPRepo{
		byID:    make(map[uuid.UUID]*models.PhoneLoginOTP),
		byPhone: make(map[string][]*models.PhoneLoginOTP),
	}
}

func (f *FakePhoneOTPRepo) Create(ctx context.Context, otp *models.PhoneLoginOTP) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o := *otp
	f.byID[otp.ID] = &o
	f.byPhone[otp.Phone] = append(f.byPhone[otp.Phone], &o)
	return nil
}

func (f *FakePhoneOTPRepo) CreateAndInvalidatePrevious(ctx context.Context, otp *models.PhoneLoginOTP) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byPhone[otp.Phone] = nil
	for id := range f.byID {
		o := f.byID[id]
		if o.Phone == otp.Phone {
			delete(f.byID, id)
		}
	}
	o := *otp
	f.byID[otp.ID] = &o
	f.byPhone[otp.Phone] = append(f.byPhone[otp.Phone], &o)
	return nil
}

func (f *FakePhoneOTPRepo) GetByPhoneAndCode(ctx context.Context, phone, code string) (*models.PhoneLoginOTP, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	list := f.byPhone[phone]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].Code == code && list[i].ExpiresAt.After(time.Now()) {
			cp := *list[i]
			return &cp, nil
		}
	}
	return nil, errutil.ErrNotFound
}

func (f *FakePhoneOTPRepo) GetLatestByPhone(ctx context.Context, phone string) (*models.PhoneLoginOTP, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	list := f.byPhone[phone]
	if len(list) == 0 {
		return nil, errutil.ErrNotFound
	}
	o := list[len(list)-1]
	cp := *o
	return &cp, nil
}

func (f *FakePhoneOTPRepo) GetRecentByPhone(ctx context.Context, phone string, within time.Duration) ([]*models.PhoneLoginOTP, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	cutoff := time.Now().Add(-within)
	var out []*models.PhoneLoginOTP
	for _, o := range f.byPhone[phone] {
		if o.CreatedAt.After(cutoff) {
			cp := *o
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (f *FakePhoneOTPRepo) CountRecentByPhone(ctx context.Context, phone string, within time.Duration) (int64, error) {
	list, _ := f.GetRecentByPhone(ctx, phone, within)
	return int64(len(list)), nil
}

func (f *FakePhoneOTPRepo) IncrementAttempts(ctx context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.byID[id]
	if !ok {
		return errutil.ErrNotFound
	}
	o.Attempts++
	return nil
}

func (f *FakePhoneOTPRepo) Verify(ctx context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.byID[id]
	if !ok {
		return errutil.ErrNotFound
	}
	t := time.Now()
	o.VerifiedAt = &t
	return nil
}

func (f *FakePhoneOTPRepo) UpdateLastSentAt(ctx context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.byID[id]
	if !ok {
		return errutil.ErrNotFound
	}
	o.LastSentAt = time.Now()
	return nil
}

func (f *FakePhoneOTPRepo) DeleteExpired(ctx context.Context) error { return nil }

func (f *FakePhoneOTPRepo) DeleteByPhone(ctx context.Context, phone string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.byPhone[phone] {
		delete(f.byID, o.ID)
	}
	delete(f.byPhone, phone)
	return nil
}

// FakeBlockRepo is an in-memory BlockRepository for tests.
type FakeBlockRepo struct {
	mu       sync.RWMutex
	pairs    map[string]struct{}
	blocker  map[uuid.UUID][]uuid.UUID
	userRepo repository.UserRepository
}

func NewFakeBlockRepo(userRepo repository.UserRepository) *FakeBlockRepo {
	return &FakeBlockRepo{
		pairs:    make(map[string]struct{}),
		blocker:  make(map[uuid.UUID][]uuid.UUID),
		userRepo: userRepo,
	}
}

func (f *FakeBlockRepo) Create(ctx context.Context, blockerID, blockedID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pairs[blockerID.String()+","+blockedID.String()] = struct{}{}
	f.blocker[blockerID] = append(f.blocker[blockerID], blockedID)
	return nil
}

func (f *FakeBlockRepo) Delete(ctx context.Context, blockerID, blockedID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := blockerID.String() + "," + blockedID.String()
	if _, ok := f.pairs[k]; !ok {
		return errutil.ErrNotFound
	}
	delete(f.pairs, k)
	sl := f.blocker[blockerID]
	for i, id := range sl {
		if id == blockedID {
			f.blocker[blockerID] = append(sl[:i], sl[i+1:]...)
			break
		}
	}
	return nil
}

func (f *FakeBlockRepo) IsBlocked(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	_, ok := f.pairs[blockerID.String()+","+blockedID.String()]
	return ok, nil
}

func (f *FakeBlockRepo) IsBlockedEither(ctx context.Context, userID1, userID2 uuid.UUID) (bool, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	_, a := f.pairs[userID1.String()+","+userID2.String()]
	_, b := f.pairs[userID2.String()+","+userID1.String()]
	return a || b, nil
}

func (f *FakeBlockRepo) GetBlockedUserIDs(ctx context.Context, userID uuid.UUID, targetIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make(map[uuid.UUID]bool)
	for _, tid := range targetIDs {
		_, ok1 := f.pairs[userID.String()+","+tid.String()]
		_, ok2 := f.pairs[tid.String()+","+userID.String()]
		if ok1 || ok2 {
			out[tid] = true
		}
	}
	return out, nil
}

func (f *FakeBlockRepo) GetBlockedUsers(ctx context.Context, blockerID uuid.UUID, limit, offset int) ([]*models.User, error) {
	f.mu.RLock()
	blockedIDs := append([]uuid.UUID(nil), f.blocker[blockerID]...)
	f.mu.RUnlock()
	if offset >= len(blockedIDs) {
		return nil, nil
	}
	blockedIDs = blockedIDs[offset:]
	if limit < len(blockedIDs) {
		blockedIDs = blockedIDs[:limit]
	}
	var out []*models.User
	for _, id := range blockedIDs {
		u, err := f.userRepo.GetByID(ctx, id)
		if err == nil {
			out = append(out, u)
		}
	}
	return out, nil
}

func (f *FakeBlockRepo) CountBlocked(ctx context.Context, blockerID uuid.UUID) (int64, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return int64(len(f.blocker[blockerID])), nil
}

type FakeSupportTicketRepo struct {
	mu          sync.RWMutex
	tickets     map[uuid.UUID]*models.SupportTicket
	attachments map[uuid.UUID][]*models.SupportTicketAttachment
}

func NewFakeSupportTicketRepo() *FakeSupportTicketRepo {
	return &FakeSupportTicketRepo{
		tickets:     make(map[uuid.UUID]*models.SupportTicket),
		attachments: make(map[uuid.UUID][]*models.SupportTicketAttachment),
	}
}

func (f *FakeSupportTicketRepo) Create(ctx context.Context, ticket *models.SupportTicket, attachments []*models.SupportTicketAttachment) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	ticketCopy := *ticket
	f.tickets[ticket.ID] = &ticketCopy

	cloned := make([]*models.SupportTicketAttachment, 0, len(attachments))
	for _, attachment := range attachments {
		if attachment == nil {
			continue
		}
		copyAttachment := *attachment
		cloned = append(cloned, &copyAttachment)
	}
	f.attachments[ticket.ID] = cloned
	return nil
}

func (f *FakeSupportTicketRepo) Get(ticketID uuid.UUID) (*models.SupportTicket, []*models.SupportTicketAttachment) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	ticket := f.tickets[ticketID]
	if ticket == nil {
		return nil, nil
	}
	ticketCopy := *ticket
	attachments := f.attachments[ticketID]
	attachmentCopies := make([]*models.SupportTicketAttachment, 0, len(attachments))
	for _, attachment := range attachments {
		if attachment == nil {
			continue
		}
		copyAttachment := *attachment
		attachmentCopies = append(attachmentCopies, &copyAttachment)
	}
	return &ticketCopy, attachmentCopies
}

type FakeSupportUploadSessionCache struct {
	mu                   sync.RWMutex
	sessions             map[string]*models.SupportAttachmentUploadSession
	confirmedAttachments map[string]*models.ConfirmedSupportAttachment
}

func NewFakeSupportUploadSessionCache() *FakeSupportUploadSessionCache {
	return &FakeSupportUploadSessionCache{
		sessions:             make(map[string]*models.SupportAttachmentUploadSession),
		confirmedAttachments: make(map[string]*models.ConfirmedSupportAttachment),
	}
}

func (f *FakeSupportUploadSessionCache) Set(ctx context.Context, session *models.SupportAttachmentUploadSession, ttl time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	copySession := *session
	f.sessions[session.UploadID] = &copySession
	return nil
}

func (f *FakeSupportUploadSessionCache) Get(ctx context.Context, uploadID string) (*models.SupportAttachmentUploadSession, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	session, ok := f.sessions[uploadID]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	copySession := *session
	return &copySession, nil
}

func (f *FakeSupportUploadSessionCache) Delete(ctx context.Context, uploadID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, uploadID)
	return nil
}

func (f *FakeSupportUploadSessionCache) SetConfirmedAttachment(ctx context.Context, attachment *models.ConfirmedSupportAttachment, ttl time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	copyAttachment := *attachment
	f.confirmedAttachments[attachment.MediaURL] = &copyAttachment
	return nil
}

func (f *FakeSupportUploadSessionCache) GetConfirmedAttachment(ctx context.Context, mediaURL string) (*models.ConfirmedSupportAttachment, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	attachment, ok := f.confirmedAttachments[mediaURL]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	copyAttachment := *attachment
	return &copyAttachment, nil
}

func (f *FakeSupportUploadSessionCache) DeleteConfirmedAttachment(ctx context.Context, mediaURL string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.confirmedAttachments, mediaURL)
	return nil
}

// FakeProviderProfileRepo is an in-memory ProviderProfileRepository for tests.
type FakeProviderProfileRepo struct {
	mu       sync.RWMutex
	profiles map[uuid.UUID]*models.ProviderProfile
}

func NewFakeProviderProfileRepo() *FakeProviderProfileRepo {
	return &FakeProviderProfileRepo{profiles: make(map[uuid.UUID]*models.ProviderProfile)}
}

func cloneProviderProfile(p *models.ProviderProfile) *models.ProviderProfile {
	if p == nil {
		return nil
	}
	cp := *p
	cp.CategoryIDs = append([]string(nil), p.CategoryIDs...)
	return &cp
}

func (f *FakeProviderProfileRepo) Upsert(ctx context.Context, profile *models.ProviderProfile) (*models.ProviderProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	stored := cloneProviderProfile(profile)
	if existing, ok := f.profiles[profile.UserID]; ok {
		stored.CreatedAt = existing.CreatedAt
	} else {
		stored.CreatedAt = now
	}
	stored.UpdatedAt = now
	f.profiles[profile.UserID] = stored
	return cloneProviderProfile(stored), nil
}

func (f *FakeProviderProfileRepo) GetByUserID(ctx context.Context, userID uuid.UUID) (*models.ProviderProfile, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	p, ok := f.profiles[userID]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	return cloneProviderProfile(p), nil
}

func (f *FakeProviderProfileRepo) GetByUserIDs(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]*models.ProviderProfile, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	result := make(map[uuid.UUID]*models.ProviderProfile, len(userIDs))
	for _, id := range userIDs {
		if p, ok := f.profiles[id]; ok {
			result[id] = cloneProviderProfile(p)
		}
	}
	return result, nil
}

func (f *FakeProviderProfileRepo) SetAcceptingBookings(ctx context.Context, userID uuid.UUID, accepting bool) (*models.ProviderProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.profiles[userID]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	p.AcceptingBookings = accepting
	p.UpdatedAt = time.Now()
	return cloneProviderProfile(p), nil
}

func (f *FakeProviderProfileRepo) UpdateStatus(ctx context.Context, userID uuid.UUID, status, reason string) (*models.ProviderProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.profiles[userID]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	p.Status = status
	if strings.TrimSpace(reason) != "" {
		r := strings.TrimSpace(reason)
		p.StatusReason = &r
	}
	now := time.Now()
	p.ModeratedAt = &now
	p.UpdatedAt = now
	return cloneProviderProfile(p), nil
}

func (f *FakeProviderProfileRepo) SubmitForReview(ctx context.Context, userID uuid.UUID) (*models.ProviderProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.profiles[userID]
	if !ok || p.Status == models.ProviderStatusBlocked {
		return nil, errutil.ErrNotFound
	}
	p.Status = models.ProviderStatusPendingReview
	p.StatusReason = nil
	p.UpdatedAt = time.Now()
	return cloneProviderProfile(p), nil
}

func (f *FakeProviderProfileRepo) RejectApplication(ctx context.Context, userID uuid.UUID, reason string) (*models.ProviderProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.profiles[userID]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	p.Status = models.ProviderStatusRejected
	if strings.TrimSpace(reason) != "" {
		r := strings.TrimSpace(reason)
		p.StatusReason = &r
	}
	p.RejectionCount++
	now := time.Now()
	p.ModeratedAt = &now
	p.UpdatedAt = now
	return cloneProviderProfile(p), nil
}

func (f *FakeProviderProfileRepo) ListForStaff(ctx context.Context, query, statusFilter string, limit, offset int) ([]repository.StaffProviderRow, int64, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	q := strings.ToLower(query)
	var matched []*models.ProviderProfile
	for _, p := range f.profiles {
		if statusFilter != "" && p.Status != statusFilter {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(p.Headline), q) {
			continue
		}
		matched = append(matched, p)
	}
	// Stable order by user id so paging is deterministic in tests.
	sort.Slice(matched, func(i, j int) bool { return matched[i].UserID.String() < matched[j].UserID.String() })
	total := int64(len(matched))
	if offset < 0 {
		offset = 0
	}
	if offset > len(matched) {
		offset = len(matched)
	}
	end := len(matched)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	out := make([]repository.StaffProviderRow, 0, end-offset)
	for _, p := range matched[offset:end] {
		out = append(out, repository.StaffProviderRow{Profile: cloneProviderProfile(p)})
	}
	return out, total, nil
}

func (f *FakeProviderProfileRepo) GetForStaff(ctx context.Context, userID uuid.UUID) (*repository.StaffProviderRow, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	p, ok := f.profiles[userID]
	if !ok {
		return nil, errutil.ErrNotFound
	}
	return &repository.StaffProviderRow{Profile: cloneProviderProfile(p)}, nil
}

func (f *FakeProviderProfileRepo) DeleteByUserID(ctx context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.profiles, userID)
	return nil
}

// FakeServedAreaRepo is an in-memory ServedAreaRepository for tests.
type FakeServedAreaRepo struct {
	mu    sync.RWMutex
	areas []*models.ServedArea
}

func NewFakeServedAreaRepo(areas ...*models.ServedArea) *FakeServedAreaRepo {
	return &FakeServedAreaRepo{areas: areas}
}

// NewFakeServedAreaRepoBengaluru seeds the launch served area (Bengaluru, 30km)
// so tests can exercise serviceability without importing models/uuid.
func NewFakeServedAreaRepoBengaluru() *FakeServedAreaRepo {
	return NewFakeServedAreaRepo(&models.ServedArea{
		ID:        uuid.New(),
		City:      "Bengaluru",
		CenterLat: 12.9716,
		CenterLng: 77.5946,
		RadiusKm:  30,
		Active:    true,
	})
}

func (f *FakeServedAreaRepo) ListActive(ctx context.Context) ([]*models.ServedArea, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []*models.ServedArea
	for _, a := range f.areas {
		if a.Active {
			cp := *a
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (f *FakeServedAreaRepo) ListAll(ctx context.Context) ([]*models.ServedArea, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]*models.ServedArea, 0, len(f.areas))
	for _, a := range f.areas {
		cp := *a
		out = append(out, &cp)
	}
	return out, nil
}

func (f *FakeServedAreaRepo) Upsert(ctx context.Context, area *models.ServedArea) (*models.ServedArea, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if area.ID == uuid.Nil {
		area.ID = uuid.New()
	}
	for i, a := range f.areas {
		if a.ID == area.ID {
			cp := *area
			f.areas[i] = &cp
			return area, nil
		}
	}
	cp := *area
	f.areas = append(f.areas, &cp)
	return area, nil
}

func (f *FakeServedAreaRepo) Deactivate(ctx context.Context, id uuid.UUID) (*models.ServedArea, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.areas {
		if a.ID == id {
			a.Active = false
			cp := *a
			return &cp, nil
		}
	}
	return nil, errutil.ErrNotFound
}

// FakeServicePackageRepo is an in-memory ServicePackageRepository for tests.
type FakeServicePackageRepo struct {
	mu       sync.RWMutex
	packages map[uuid.UUID]*models.ServicePackage
	// Profiles, when non-nil, gates ListProvidersForSubcategory to LIVE
	// providers (otherwise every active package is offerable). Non-accepting
	// pros stay listed (soft pause) — they just sort last, like the SQL.
	Profiles map[uuid.UUID]*models.ProviderProfile
}

func NewFakeServicePackageRepo() *FakeServicePackageRepo {
	return &FakeServicePackageRepo{packages: make(map[uuid.UUID]*models.ServicePackage)}
}

func cloneServicePackage(p *models.ServicePackage) *models.ServicePackage {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}

func (f *FakeServicePackageRepo) Upsert(ctx context.Context, pkg *models.ServicePackage) (*models.ServicePackage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	stored := cloneServicePackage(pkg)
	if existing, ok := f.packages[pkg.ID]; ok {
		if existing.ProviderID != pkg.ProviderID {
			return nil, errutil.ErrNotFound
		}
		stored.CreatedAt = existing.CreatedAt
	} else {
		stored.CreatedAt = now
	}
	stored.UpdatedAt = now
	f.packages[pkg.ID] = stored
	return cloneServicePackage(stored), nil
}

func (f *FakeServicePackageRepo) ListByProvider(ctx context.Context, providerID uuid.UUID) ([]*models.ServicePackage, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []*models.ServicePackage
	for _, p := range f.packages {
		if p.ProviderID == providerID {
			out = append(out, cloneServicePackage(p))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (f *FakeServicePackageRepo) ListProvidersForSubcategory(ctx context.Context, subcategoryID string, capLimit int) ([]repository.ProviderOfferRow, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []repository.ProviderOfferRow
	for _, p := range f.packages {
		if p.SubcategoryID != subcategoryID || !p.Active {
			continue
		}
		var profile *models.ProviderProfile
		if f.Profiles != nil {
			profile = f.Profiles[p.ProviderID]
			if profile == nil || profile.Status != models.ProviderStatusLive {
				continue
			}
		} else {
			profile = &models.ProviderProfile{UserID: p.ProviderID, Status: models.ProviderStatusLive, AcceptingBookings: true}
		}
		out = append(out, repository.ProviderOfferRow{Profile: profile, Package: cloneServicePackage(p)})
		if capLimit > 0 && len(out) >= capLimit {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Profile.AcceptingBookings != out[j].Profile.AcceptingBookings {
			return out[i].Profile.AcceptingBookings
		}
		return out[i].Package.PriceMinor < out[j].Package.PriceMinor
	})
	return out, nil
}

func (f *FakeServicePackageRepo) ListLiveProvidersWithServices(ctx context.Context, capLimit int) ([]repository.NearbyProviderRow, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	byProvider := map[uuid.UUID]*repository.NearbyProviderRow{}
	order := []uuid.UUID{}
	for _, p := range f.packages {
		if !p.Active {
			continue
		}
		var profile *models.ProviderProfile
		if f.Profiles != nil {
			profile = f.Profiles[p.ProviderID]
			if profile == nil || profile.Status != models.ProviderStatusLive {
				continue
			}
		} else {
			profile = &models.ProviderProfile{UserID: p.ProviderID, Status: models.ProviderStatusLive, AcceptingBookings: true}
		}
		row, ok := byProvider[p.ProviderID]
		if !ok {
			row = &repository.NearbyProviderRow{Profile: profile}
			byProvider[p.ProviderID] = row
			order = append(order, p.ProviderID)
		}
		if p.Title != "" {
			row.ServiceTitles = append(row.ServiceTitles, p.Title)
		}
		if p.SubcategoryID != "" {
			row.SubcategoryIDs = append(row.SubcategoryIDs, p.SubcategoryID)
		}
	}
	var out []repository.NearbyProviderRow
	for _, id := range order {
		out = append(out, *byProvider[id])
		if capLimit > 0 && len(out) >= capLimit {
			break
		}
	}
	return out, nil
}

func (f *FakeServicePackageRepo) Delete(ctx context.Context, providerID, packageID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.packages[packageID]
	if !ok || p.ProviderID != providerID {
		return errutil.ErrNotFound
	}
	delete(f.packages, packageID)
	return nil
}

func (f *FakeServicePackageRepo) DeleteByProvider(ctx context.Context, providerID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, p := range f.packages {
		if p.ProviderID == providerID {
			delete(f.packages, id)
		}
	}
	return nil
}

// FakeSavedProviderRepo is an in-memory SavedProviderRepository for tests.
type FakeSavedProviderRepo struct {
	mu    sync.RWMutex
	saved []*models.SavedProvider
}

func NewFakeSavedProviderRepo() *FakeSavedProviderRepo {
	return &FakeSavedProviderRepo{}
}

func (f *FakeSavedProviderRepo) Save(ctx context.Context, userID, providerID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.saved {
		if s.UserID == userID && s.ProviderID == providerID {
			return nil
		}
	}
	f.saved = append(f.saved, &models.SavedProvider{
		UserID:     userID,
		ProviderID: providerID,
		CreatedAt:  time.Now(),
	})
	return nil
}

func (f *FakeSavedProviderRepo) Unsave(ctx context.Context, userID, providerID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, s := range f.saved {
		if s.UserID == userID && s.ProviderID == providerID {
			f.saved = append(f.saved[:i], f.saved[i+1:]...)
			return nil
		}
	}
	return nil
}

func (f *FakeSavedProviderRepo) List(ctx context.Context, userID uuid.UUID, limit, offset int) ([]*models.SavedProvider, error) {
	f.mu.RLock()
	var all []*models.SavedProvider
	for _, s := range f.saved {
		if s.UserID == userID {
			cp := *s
			all = append(all, &cp)
		}
	}
	f.mu.RUnlock()
	sort.Slice(all, func(i, j int) bool {
		return all[i].CreatedAt.After(all[j].CreatedAt)
	})
	if offset >= len(all) {
		return nil, nil
	}
	all = all[offset:]
	if limit > 0 && limit < len(all) {
		all = all[:limit]
	}
	return all, nil
}

func (f *FakeSavedProviderRepo) Count(ctx context.Context, userID uuid.UUID) (int64, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var n int64
	for _, s := range f.saved {
		if s.UserID == userID {
			n++
		}
	}
	return n, nil
}

func (f *FakeSavedProviderRepo) DeleteAllForUser(ctx context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var kept []*models.SavedProvider
	for _, s := range f.saved {
		if s.UserID == userID || s.ProviderID == userID {
			continue
		}
		kept = append(kept, s)
	}
	f.saved = kept
	return nil
}

// FakeClientAddressRepo is an in-memory ClientAddressRepository for tests.
type FakeClientAddressRepo struct {
	mu        sync.RWMutex
	addresses map[uuid.UUID]*models.ClientAddress
}

func NewFakeClientAddressRepo() *FakeClientAddressRepo {
	return &FakeClientAddressRepo{addresses: make(map[uuid.UUID]*models.ClientAddress)}
}

func cloneClientAddress(a *models.ClientAddress) *models.ClientAddress {
	if a == nil {
		return nil
	}
	cp := *a
	return &cp
}

func (f *FakeClientAddressRepo) Upsert(ctx context.Context, address *models.ClientAddress) (*models.ClientAddress, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	stored := cloneClientAddress(address)
	if existing, ok := f.addresses[address.ID]; ok {
		if existing.UserID != address.UserID {
			return nil, errutil.ErrNotFound
		}
		stored.CreatedAt = existing.CreatedAt
	} else {
		stored.CreatedAt = now
	}
	stored.UpdatedAt = now
	if stored.IsDefault {
		for _, other := range f.addresses {
			if other.UserID == stored.UserID && other.ID != stored.ID {
				other.IsDefault = false
			}
		}
	}
	f.addresses[address.ID] = stored
	return cloneClientAddress(stored), nil
}

func (f *FakeClientAddressRepo) ListByUser(ctx context.Context, userID uuid.UUID) ([]*models.ClientAddress, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []*models.ClientAddress
	for _, a := range f.addresses {
		if a.UserID == userID {
			out = append(out, cloneClientAddress(a))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDefault != out[j].IsDefault {
			return out[i].IsDefault
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (f *FakeClientAddressRepo) GetByIDForUser(ctx context.Context, userID, addressID uuid.UUID) (*models.ClientAddress, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	a, ok := f.addresses[addressID]
	if !ok || a.UserID != userID {
		return nil, nil
	}
	return cloneClientAddress(a), nil
}

func (f *FakeClientAddressRepo) Delete(ctx context.Context, userID, addressID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.addresses[addressID]
	if !ok || a.UserID != userID {
		return errutil.ErrNotFound
	}
	delete(f.addresses, addressID)
	return nil
}

func (f *FakeClientAddressRepo) DeleteByUser(ctx context.Context, userID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, a := range f.addresses {
		if a.UserID == userID {
			delete(f.addresses, id)
		}
	}
	return nil
}
