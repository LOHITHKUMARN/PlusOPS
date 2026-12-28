package security

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// RateLimiter provides Redis-backed fixed-window rate limiting.
type RateLimiter struct {
	client *redis.Client
}

// NewRateLimiter creates a RateLimiter backed by the provided Redis client (may be nil in unit tests).
func NewRateLimiter(client *redis.Client) *RateLimiter {
	return &RateLimiter{client: client}
}

// Allow increments the counter for key and returns whether the request is within limit.
func (rl *RateLimiter) Allow(ctx context.Context, key string, limit int, window time.Duration) (bool, int, time.Duration, error) {
	if rl == nil || rl.client == nil {
		return true, limit, 0, nil
	}

	pipe := rl.client.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, window)
	if _, err := pipe.Exec(ctx); err != nil {
		return true, limit, 0, err
	}

	count := int(incr.Val())
	if count > limit {
		ttl, _ := rl.client.TTL(ctx, key).Result()
		if ttl < 0 {
			ttl = window
		}
		return false, 0, ttl, nil
	}
	return true, limit - count, 0, nil
}

// RateLimitMiddleware enforces a per-IP rate limit using Redis for sensitive endpoints.
func RateLimitMiddleware(rl *RateLimiter, prefix string, limit int, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rl == nil || rl.client == nil {
			c.Next()
			return
		}

		subject := c.GetString("rate_limit_subject")
		if subject == "" {
			subject = c.ClientIP()
		}
		key := fmt.Sprintf("rl:%s:%s", prefix, subject)
		allowed, remaining, retryAfter, err := rl.Allow(c.Request.Context(), key, limit, window)
		if err != nil {
			// Fail open on transient Redis errors so auth remains available, but do not leak details.
			c.Next()
			return
		}

		c.Header("X-RateLimit-Limit", strconv.Itoa(limit))
		c.Header("X-RateLimit-Remaining", strconv.Itoa(remaining))
		if !allowed {
			c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())+1))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error":      "too many requests, please try again later",
				"code":       "rate_limited",
				"request_id": c.GetString("request_id"),
			})
			return
		}
		c.Next()
	}
}
