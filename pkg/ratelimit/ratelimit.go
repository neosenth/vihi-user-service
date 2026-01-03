package ratelimit

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Limiter handles rate limiting logic using Redis
type Limiter struct {
	client *redis.Client
}

// NewLimiter creates a new Redis-based rate limiter
func NewLimiter(client *redis.Client) *Limiter {
	return &Limiter{client: client}
}

// Allow checks if a key (e.g., user ID or email) has exceeded the limit
// limit: number of allowed requests
// window: time duration for the limit
func (l *Limiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, error) {
	// Format: ratelimit:user_service:<key>
	redisKey := fmt.Sprintf("ratelimit:user_service:%s", key)

	// Use a pipeline to increment and set expiration in one round trip
	pipe := l.client.Pipeline()
	incr := pipe.Incr(ctx, redisKey)
	pipe.ExpireNX(ctx, redisKey, window)

	_, err := pipe.Exec(ctx)
	if err != nil {
		return false, err
	}

	count, err := incr.Result()
	if err != nil {
		return false, err
	}

	return count <= int64(limit), nil
}

// GetRemaining returns how many requests are left for a key
func (l *Limiter) GetRemaining(ctx context.Context, key string, limit int) (int, error) {
	redisKey := fmt.Sprintf("ratelimit:user_service:%s", key)
	count, err := l.client.Get(ctx, redisKey).Int64()
	if err == redis.Nil {
		return limit, nil
	}
	if err != nil {
		return 0, err
	}

	remaining := limit - int(count)
	if remaining < 0 {
		remaining = 0
	}
	return remaining, nil
}
