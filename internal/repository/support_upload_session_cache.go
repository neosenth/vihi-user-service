package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"vihi-user-service/internal/models"
	"vihi-user-service/pkg/errutil"

	"github.com/redis/go-redis/v9"
)

type SupportUploadSessionCache interface {
	Set(ctx context.Context, session *models.SupportAttachmentUploadSession, ttl time.Duration) error
	Get(ctx context.Context, uploadID string) (*models.SupportAttachmentUploadSession, error)
	Delete(ctx context.Context, uploadID string) error
	SetConfirmedAttachment(ctx context.Context, attachment *models.ConfirmedSupportAttachment, ttl time.Duration) error
	GetConfirmedAttachment(ctx context.Context, mediaURL string) (*models.ConfirmedSupportAttachment, error)
	DeleteConfirmedAttachment(ctx context.Context, mediaURL string) error
}

type supportUploadSessionCache struct {
	client    *redis.Client
	keyPrefix string
}

func NewSupportUploadSessionCache(client *redis.Client, keyPrefix string) SupportUploadSessionCache {
	if keyPrefix != "" {
		keyPrefix += ":"
	}
	return &supportUploadSessionCache{
		client:    client,
		keyPrefix: keyPrefix,
	}
}

func (c *supportUploadSessionCache) key(uploadID string) string {
	return c.keyPrefix + "support_upload_session:" + uploadID
}

func (c *supportUploadSessionCache) confirmedKey(mediaURL string) string {
	sum := sha256.Sum256([]byte(mediaURL))
	return c.keyPrefix + "support_confirmed_attachment:" + hex.EncodeToString(sum[:])
}

func (c *supportUploadSessionCache) Set(ctx context.Context, session *models.SupportAttachmentUploadSession, ttl time.Duration) error {
	raw, err := json.Marshal(session)
	if err != nil {
		return err
	}
	return c.client.Set(ctx, c.key(session.UploadID), raw, ttl).Err()
}

func (c *supportUploadSessionCache) Get(ctx context.Context, uploadID string) (*models.SupportAttachmentUploadSession, error) {
	raw, err := c.client.Get(ctx, c.key(uploadID)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	var session models.SupportAttachmentUploadSession
	if err := json.Unmarshal(raw, &session); err != nil {
		return nil, err
	}
	return &session, nil
}

func (c *supportUploadSessionCache) Delete(ctx context.Context, uploadID string) error {
	return c.client.Del(ctx, c.key(uploadID)).Err()
}

func (c *supportUploadSessionCache) SetConfirmedAttachment(ctx context.Context, attachment *models.ConfirmedSupportAttachment, ttl time.Duration) error {
	raw, err := json.Marshal(attachment)
	if err != nil {
		return err
	}
	return c.client.Set(ctx, c.confirmedKey(attachment.MediaURL), raw, ttl).Err()
}

func (c *supportUploadSessionCache) GetConfirmedAttachment(ctx context.Context, mediaURL string) (*models.ConfirmedSupportAttachment, error) {
	raw, err := c.client.Get(ctx, c.confirmedKey(mediaURL)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, errutil.ErrNotFound
		}
		return nil, err
	}
	var attachment models.ConfirmedSupportAttachment
	if err := json.Unmarshal(raw, &attachment); err != nil {
		return nil, err
	}
	return &attachment, nil
}

func (c *supportUploadSessionCache) DeleteConfirmedAttachment(ctx context.Context, mediaURL string) error {
	return c.client.Del(ctx, c.confirmedKey(mediaURL)).Err()
}
