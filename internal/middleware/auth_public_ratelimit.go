package middleware

import (
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/ratelimit"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// auth_public_ratelimit.go — sliding-window IP rate limiter for the
// unauthenticated share-link endpoints (/auth/invitations/lookup and
// /auth/register-by-invite). Both surfaces accept a plaintext token
// from the request and either reveal tenant context (lookup) or
// create an account (register-by-invite); without a limiter an
// attacker can brute-force token guesses and hammer registration.
//
// Backed by internal/ratelimit.Limiter so multi-replica deployments share one
// Redis sliding window across pods while Lite / single-node setups transparently
// fall back to the local in-memory window.

// publicAuthRateLimitWindow is the rolling window length per IP.
const publicAuthRateLimitWindow = 60 * time.Second

// publicAuthRateLimitMax is the request budget per IP per window across the
// share-link endpoints. 30/min comfortably covers a real user retrying a failed
// registration while clamping enumeration throughput to ~half a request/sec.
const publicAuthRateLimitMax = 30

const publicAuthRateLimitKeyBase = "auth:public:ratelimit:"

func publicAuthRateLimitKeyPrefix() string {
	if ns := strings.TrimSpace(os.Getenv("WEKNORA_REDIS_NAMESPACE")); ns != "" {
		return ns + ":" + publicAuthRateLimitKeyBase
	}
	return publicAuthRateLimitKeyBase
}

var (
	fallbackPublicAuthOnce    sync.Once
	fallbackPublicAuthLimiter *ratelimit.Limiter
)

func getFallbackPublicAuthLimiter() *ratelimit.Limiter {
	fallbackPublicAuthOnce.Do(func() {
		fallbackPublicAuthLimiter = ratelimit.New(
			nil, publicAuthRateLimitKeyPrefix(), publicAuthRateLimitWindow, "",
		)
		go fallbackPublicAuthLimiter.StartCleanup(make(chan struct{}))
	})
	return fallbackPublicAuthLimiter
}

// PublicAuthRateLimit returns a Gin middleware backed by a process-local
// sliding-window limiter. Prefer PublicAuthRateLimitWithRedis in production
// router wiring so the budget is shared across replicas.
func PublicAuthRateLimit() gin.HandlerFunc {
	return newPublicAuthRateLimitMiddleware(getFallbackPublicAuthLimiter())
}

// PublicAuthRateLimitWithRedis returns a Gin middleware that rate-limits the
// unauthenticated share-link endpoints by client IP using Redis when available
// (falling back to an in-process window otherwise). When cleaner is non-nil,
// local fallback eviction is stopped cleanly during graceful shutdown.
func PublicAuthRateLimitWithRedis(
	redisClient *redis.Client,
	cleaner interfaces.ResourceCleaner,
) gin.HandlerFunc {
	return AuthRateLimitWithRedis(redisClient, cleaner, "public", publicAuthRateLimitMax)
}

// AuthRateLimitWithRedis returns a scoped per-IP sliding-window rate limiter
// for unauthenticated authentication endpoints (login, register, refresh, etc.).
func AuthRateLimitWithRedis(
	redisClient *redis.Client,
	cleaner interfaces.ResourceCleaner,
	scope string,
	maxRequests int,
) gin.HandlerFunc {
	if maxRequests <= 0 {
		maxRequests = publicAuthRateLimitMax
	}
	keyBase := publicAuthRateLimitKeyBase
	if scope != "" && scope != "public" {
		keyBase = "auth:" + scope + ":ratelimit:"
	}
	prefix := keyBase
	if ns := strings.TrimSpace(os.Getenv("WEKNORA_REDIS_NAMESPACE")); ns != "" {
		prefix = ns + ":" + keyBase
	}
	limiter := ratelimit.New(
		redisClient, prefix, publicAuthRateLimitWindow, "",
	)
	if cleaner != nil {
		stopCh := make(chan struct{})
		var stopOnce sync.Once
		go limiter.StartCleanup(stopCh)
		cleaner.RegisterWithName("AuthRateLimit:"+scope, func() error {
			stopOnce.Do(func() { close(stopCh) })
			return nil
		})
	}
	return newPublicAuthRateLimitMiddlewareWithMax(limiter, maxRequests)
}

func newPublicAuthRateLimitMiddleware(limiter *ratelimit.Limiter) gin.HandlerFunc {
	return newPublicAuthRateLimitMiddlewareWithMax(limiter, publicAuthRateLimitMax)
}

func newPublicAuthRateLimitMiddlewareWithMax(limiter *ratelimit.Limiter, maxRequests int) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		if ip == "" {
			// Empty IP (proxy stripped X-Forwarded-For) maps to a shared
			// bucket rather than bypassing the limiter.
			ip = "_unknown_"
		}
		if !limiter.Allow(c.Request.Context(), ip, maxRequests) {
			c.Error(&apperrors.AppError{
				Code:     apperrors.ErrTooManyRequests,
				Message:  "too many requests; please retry shortly",
				HTTPCode: http.StatusTooManyRequests,
			})
			c.Abort()
			return
		}
		c.Next()
	}
}
