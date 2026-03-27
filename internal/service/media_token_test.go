package service

import (
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"vihi-user-service/internal/config"
	"vihi-user-service/pkg/auth"
)

func TestUserService_GenerateMediaToken_NoSecret(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.AuthSecret = ""
	svc := mustNewUserServiceWithConfig(t, cfg)
	token, err := svc.GenerateMediaToken()
	require.NoError(t, err)
	assert.Empty(t, token)
}

func TestUserService_GenerateMediaToken_WithSecret(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.AuthSecret = "test-media-secret-at-least-32-chars!!"
	svc := mustNewUserServiceWithConfig(t, cfg)
	token, err := svc.GenerateMediaToken()
	require.NoError(t, err)
	assert.NotEmpty(t, token)
}

func TestUserService_GetCDNURL_EmptyDomain(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = ""
	svc := mustNewUserServiceWithConfig(t, cfg)
	url := svc.GetCDNURL("avatars/user123/1_photo.jpg", "")
	assert.Empty(t, url)
}

func TestUserService_GetCDNURL_WithDomain(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "https://cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)
	url := svc.GetCDNURL("avatars/user123/1_photo.jpg", "")
	assert.Equal(t, "https://cdn.example.com/avatars/user123/1_photo.jpg", url)
}

func TestUserService_GetCDNURL_WithToken(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "https://cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)
	url := svc.GetCDNURL("avatars/user123/1_photo.jpg", "jwt-token-here")
	assert.Contains(t, url, "https://cdn.example.com/avatars/user123/1_photo.jpg")
	assert.Contains(t, url, "token=jwt-token-here")
}

func TestUserService_GetCDNURL_DomainWithoutScheme(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)
	url := svc.GetCDNURL("key", "")
	assert.Equal(t, "https://cdn.example.com/key", url)
}

func TestUserService_GetCDNURL_KeyWithLeadingSlash(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "https://cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)
	url := svc.GetCDNURL("/avatars/1/x.jpg", "")
	assert.Equal(t, "https://cdn.example.com/avatars/1/x.jpg", url)
}

func mustNewUserServiceWithConfig(t *testing.T, cfg *config.Config) *UserService {
	t.Helper()
	userRepo := NewFakeUserRepo()
	sessionRepo := NewFakeSessionRepo()
	sessionCache := NewFakeSessionCache()
	followRepo := NewFakeFollowRepo(userRepo)
	otpRepo := NewFakeOTPRepo()
	phoneOTPRepo := NewFakePhoneOTPRepo()
	blockRepo := NewFakeBlockRepo(userRepo)
	jwtManager := auth.NewJWTManager("test-jwt-secret-32-chars-long!!", 15*time.Minute, 7*24*time.Hour)
	s3Client := s3.New(s3.Options{Region: "us-east-1"})
	svc := NewUserService(
		userRepo, sessionRepo, sessionCache, followRepo, otpRepo, phoneOTPRepo, blockRepo,
		jwtManager, &MockGoogleOAuth{}, &MockPublisher{}, s3Client, nil, cfg,
	)
	svc.SetSupportTicketDependencies(NewFakeSupportTicketRepo(), NewFakeSupportUploadSessionCache())
	return svc
}
