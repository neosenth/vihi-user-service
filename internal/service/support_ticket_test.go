package service

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"vihi-user-service/internal/config"
	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/auth"
)

func TestUserService_InitiateSupportAttachmentUpload_InvalidContentType(t *testing.T) {
	cfg := DefaultTestConfig()
	svc := mustNewUserServiceWithConfig(t, cfg)

	_, _, _, _, err := svc.InitiateSupportAttachmentUpload(
		context.Background(),
		uuid.New(),
		"proof.png",
		128,
		"application/pdf",
		models.SupportAttachmentKindImage,
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid content type")
}

func TestUserService_InitiateSupportAttachmentUpload_InvalidMediaKind(t *testing.T) {
	cfg := DefaultTestConfig()
	svc := mustNewUserServiceWithConfig(t, cfg)

	_, _, _, _, err := svc.InitiateSupportAttachmentUpload(
		context.Background(),
		uuid.New(),
		"proof.mov",
		128,
		"video/quicktime",
		"audio",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid media kind")
}

func TestUserService_InitiateSupportAttachmentUpload_Oversized(t *testing.T) {
	cfg := DefaultTestConfig()
	svc := mustNewUserServiceWithConfig(t, cfg)

	_, _, _, _, err := svc.InitiateSupportAttachmentUpload(
		context.Background(),
		uuid.New(),
		"proof.mp4",
		maxSupportAttachmentFileSize+1,
		"video/mp4",
		models.SupportAttachmentKindVideo,
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid file size")
}

func TestUserService_ConfirmSupportAttachmentUpload_MissingSession(t *testing.T) {
	cfg := DefaultTestConfig()
	svc := mustNewUserServiceWithConfig(t, cfg)

	_, err := svc.ConfirmSupportAttachmentUpload(context.Background(), uuid.New(), "missing-upload", "etag")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upload session expired or not found")
}

func TestUserService_ConfirmSupportAttachmentUpload_WrongUser(t *testing.T) {
	cfg := DefaultTestConfig()
	svc := mustNewUserServiceWithConfig(t, cfg)
	cache := svc.supportUploadCache.(*FakeSupportUploadSessionCache)
	require.NoError(t, cache.Set(context.Background(), &models.SupportAttachmentUploadSession{
		UploadID:    "upload-1",
		UserID:      uuid.NewString(),
		S3Key:       "support/tickets/2026/03/upload-1.jpg",
		S3Bucket:    cfg.Media.BucketName,
		ContentType: "image/jpeg",
		MediaKind:   models.SupportAttachmentKindImage,
		Filename:    "proof.jpg",
		FileSize:    256,
	}, time.Hour))

	_, err := svc.ConfirmSupportAttachmentUpload(context.Background(), uuid.New(), "upload-1", "etag")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "upload does not belong to this user")
}

func TestUserService_ConfirmSupportAttachmentUpload_MissingObject(t *testing.T) {
	cfg := DefaultTestConfig()
	svc := newSupportServiceWithHTTPClient(t, cfg, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Header:     make(http.Header),
			Body:       io.NopCloser(http.NoBody),
			Request:    req,
		}, nil
	}))

	userID := uuid.New()
	cache := svc.supportUploadCache.(*FakeSupportUploadSessionCache)
	require.NoError(t, cache.Set(context.Background(), &models.SupportAttachmentUploadSession{
		UploadID:    "upload-2",
		UserID:      userID.String(),
		S3Key:       "support/tickets/2026/03/upload-2.jpg",
		S3Bucket:    cfg.Media.BucketName,
		ContentType: "image/jpeg",
		MediaKind:   models.SupportAttachmentKindImage,
		Filename:    "proof.jpg",
		FileSize:    256,
	}, time.Hour))

	_, err := svc.ConfirmSupportAttachmentUpload(context.Background(), userID, "upload-2", "etag")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to verify upload")
}

func TestUserService_CreateSupportTicket_Success(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "https://cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)
	repo := svc.supportTicketRepo.(*FakeSupportTicketRepo)
	cache := svc.supportUploadCache.(*FakeSupportUploadSessionCache)
	userID := uuid.New()
	require.NoError(t, cache.SetConfirmedAttachment(context.Background(), &models.ConfirmedSupportAttachment{
		UserID:      userID.String(),
		MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof-1.jpg",
		MediaKind:   models.SupportAttachmentKindImage,
		ContentType: "image/jpeg",
		Filename:    "proof-1.jpg",
		FileSize:    1024,
	}, time.Hour))
	require.NoError(t, cache.SetConfirmedAttachment(context.Background(), &models.ConfirmedSupportAttachment{
		UserID:      userID.String(),
		MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof-2.mp4",
		MediaKind:   models.SupportAttachmentKindVideo,
		ContentType: "video/mp4",
		Filename:    "proof-2.mp4",
		FileSize:    4096,
	}, time.Hour))

	ticket, err := svc.CreateSupportTicket(
		context.Background(),
		userID,
		"Unable to upload gig video",
		"Upload stalls after 90 percent and closes.",
		[]*models.SupportAttachmentPayload{
			{
				MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof-1.jpg",
				MediaKind:   models.SupportAttachmentKindImage,
				ContentType: "image/jpeg",
				Filename:    "proof-1.jpg",
				FileSize:    1024,
			},
			{
				MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof-2.mp4",
				MediaKind:   models.SupportAttachmentKindVideo,
				ContentType: "video/mp4",
				Filename:    "proof-2.mp4",
				FileSize:    4096,
			},
		},
		"1.2.3",
		"android",
		"en-IN",
		"contact_support_report_problem",
	)
	require.NoError(t, err)
	require.NotNil(t, ticket)

	savedTicket, savedAttachments := repo.Get(ticket.ID)
	require.NotNil(t, savedTicket)
	require.Len(t, savedAttachments, 2)
	assert.Equal(t, "Unable to upload gig video", savedTicket.Title)
	assert.Equal(t, "android", *savedTicket.Platform)
	assert.Equal(t, "https://cdn.example.com/support/tickets/2026/03/proof-1.jpg", savedAttachments[0].MediaURL)
	assert.Equal(t, models.SupportAttachmentKindVideo, savedAttachments[1].MediaKind)
	_, err = cache.GetConfirmedAttachment(context.Background(), "https://cdn.example.com/support/tickets/2026/03/proof-1.jpg")
	require.Error(t, err)
}

func TestUserService_CreateSupportTicket_InvalidAttachmentURL(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "https://cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)

	_, err := svc.CreateSupportTicket(
		context.Background(),
		uuid.New(),
		"App issue",
		"Details",
		[]*models.SupportAttachmentPayload{
			{
				MediaURL:    "https://cdn.example.com/avatars/user/proof.jpg",
				MediaKind:   models.SupportAttachmentKindImage,
				ContentType: "image/jpeg",
				Filename:    "proof.jpg",
				FileSize:    1024,
			},
		},
		"",
		"",
		"",
		"",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "attachment media_url is invalid")
}

func TestUserService_CreateSupportTicket_TooManyAttachments(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "https://cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)

	attachments := make([]*models.SupportAttachmentPayload, 0, 4)
	for i := 0; i < 4; i++ {
		attachments = append(attachments, &models.SupportAttachmentPayload{
			MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof.jpg",
			MediaKind:   models.SupportAttachmentKindImage,
			ContentType: "image/jpeg",
			Filename:    "proof.jpg",
			FileSize:    1024,
		})
	}

	_, err := svc.CreateSupportTicket(
		context.Background(),
		uuid.New(),
		"App issue",
		"Details",
		attachments,
		"",
		"",
		"",
		"",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too many attachments")
}

func TestUserService_CreateSupportTicket_RejectsUnconfirmedAttachment(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "https://cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)

	_, err := svc.CreateSupportTicket(
		context.Background(),
		uuid.New(),
		"App issue",
		"Details",
		[]*models.SupportAttachmentPayload{
			{
				MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof.jpg",
				MediaKind:   models.SupportAttachmentKindImage,
				ContentType: "image/jpeg",
				Filename:    "proof.jpg",
				FileSize:    1024,
			},
		},
		"",
		"",
		"",
		"",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "attachment was not confirmed")
}

func TestUserService_CreateSupportTicket_RejectsForeignConfirmedAttachment(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "https://cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)
	cache := svc.supportUploadCache.(*FakeSupportUploadSessionCache)
	require.NoError(t, cache.SetConfirmedAttachment(context.Background(), &models.ConfirmedSupportAttachment{
		UserID:      uuid.NewString(),
		MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof.jpg",
		MediaKind:   models.SupportAttachmentKindImage,
		ContentType: "image/jpeg",
		Filename:    "proof.jpg",
		FileSize:    1024,
	}, time.Hour))

	_, err := svc.CreateSupportTicket(
		context.Background(),
		uuid.New(),
		"App issue",
		"Details",
		[]*models.SupportAttachmentPayload{
			{
				MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof.jpg",
				MediaKind:   models.SupportAttachmentKindImage,
				ContentType: "image/jpeg",
				Filename:    "proof.jpg",
				FileSize:    1024,
			},
		},
		"",
		"",
		"",
		"",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "attachment was not confirmed")
}

func TestUserService_CreateSupportTicket_RejectsDuplicateAttachment(t *testing.T) {
	cfg := DefaultTestConfig()
	cfg.Media.CDNDomain = "https://cdn.example.com"
	svc := mustNewUserServiceWithConfig(t, cfg)
	cache := svc.supportUploadCache.(*FakeSupportUploadSessionCache)
	userID := uuid.New()
	require.NoError(t, cache.SetConfirmedAttachment(context.Background(), &models.ConfirmedSupportAttachment{
		UserID:      userID.String(),
		MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof.jpg",
		MediaKind:   models.SupportAttachmentKindImage,
		ContentType: "image/jpeg",
		Filename:    "proof.jpg",
		FileSize:    1024,
	}, time.Hour))

	_, err := svc.CreateSupportTicket(
		context.Background(),
		userID,
		"App issue",
		"Details",
		[]*models.SupportAttachmentPayload{
			{
				MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof.jpg",
				MediaKind:   models.SupportAttachmentKindImage,
				ContentType: "image/jpeg",
				Filename:    "proof.jpg",
				FileSize:    1024,
			},
			{
				MediaURL:    "https://cdn.example.com/support/tickets/2026/03/proof.jpg",
				MediaKind:   models.SupportAttachmentKindImage,
				ContentType: "image/jpeg",
				Filename:    "proof.jpg",
				FileSize:    1024,
			},
		},
		"",
		"",
		"",
		"",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate attachments")
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newSupportServiceWithHTTPClient(t *testing.T, cfg *config.Config, transport http.RoundTripper) *UserService {
	t.Helper()
	userRepo := NewFakeUserRepo()
	sessionRepo := NewFakeSessionRepo()
	sessionCache := NewFakeSessionCache()
	followRepo := NewFakeFollowRepo(userRepo)
	otpRepo := NewFakeOTPRepo()
	phoneOTPRepo := NewFakePhoneOTPRepo()
	blockRepo := NewFakeBlockRepo(userRepo)
	jwtManager := auth.NewJWTManager("test-jwt-secret-32-chars-long!!", 15*time.Minute, 7*24*time.Hour)
	s3Client := s3.New(s3.Options{
		Region:       "us-east-1",
		Credentials:  credentials.NewStaticCredentialsProvider("test", "test", ""),
		BaseEndpoint: aws.String("https://s3.example.com"),
		UsePathStyle: true,
		HTTPClient:   &http.Client{Transport: transport},
	})
	svc := NewUserService(
		userRepo, sessionRepo, sessionCache, followRepo, otpRepo, phoneOTPRepo, blockRepo,
		jwtManager, &MockGoogleOAuth{}, &MockPublisher{}, s3Client, nil, cfg,
	)
	svc.SetSupportTicketDependencies(NewFakeSupportTicketRepo(), NewFakeSupportUploadSessionCache())
	return svc
}
