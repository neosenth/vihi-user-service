package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/redis/go-redis/v9"
)

// SessionCache stores access token validity in Redis for fast ValidateToken lookups.
// Keys are set with TTL so expired tokens disappear automatically.
type SessionCache interface {
	SetAccessToken(ctx context.Context, accessToken string, ttl time.Duration) error
	ExistsAccessToken(ctx context.Context, accessToken string) (bool, error)
	DeleteByAccessToken(ctx context.Context, accessToken string) error
	DeleteByAccessTokens(ctx context.Context, accessTokens []string) error
}

type sessionCache struct {
	client    *redis.Client
	keyPrefix string
}

// NewSessionCache creates a Redis-backed session cache for access tokens.
func NewSessionCache(client *redis.Client, keyPrefix string) SessionCache {
	if keyPrefix != "" {
		keyPrefix = keyPrefix + ":"
	}
	return &sessionCache{client: client, keyPrefix: keyPrefix}
}

func sessionAccessKey(prefix, accessToken string) string {
	h := sha256.Sum256([]byte(accessToken))
	return prefix + "session:access:" + hex.EncodeToString(h[:])
}

func (c *sessionCache) SetAccessToken(ctx context.Context, accessToken string, ttl time.Duration) error {
	key := sessionAccessKey(c.keyPrefix, accessToken)
	return c.client.Set(ctx, key, "1", ttl).Err()
}

func (c *sessionCache) ExistsAccessToken(ctx context.Context, accessToken string) (bool, error) {
	key := sessionAccessKey(c.keyPrefix, accessToken)
	n, err := c.client.Exists(ctx, key).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (c *sessionCache) DeleteByAccessToken(ctx context.Context, accessToken string) error {
	key := sessionAccessKey(c.keyPrefix, accessToken)
	return c.client.Del(ctx, key).Err()
}

func (c *sessionCache) DeleteByAccessTokens(ctx context.Context, accessTokens []string) error {
	if len(accessTokens) == 0 {
		return nil
	}
	keys := make([]string, len(accessTokens))
	for i, t := range accessTokens {
		keys[i] = sessionAccessKey(c.keyPrefix, t)
	}
	return c.client.Del(ctx, keys...).Err()
}

var _ SessionCache = (*sessionCache)(nil)
