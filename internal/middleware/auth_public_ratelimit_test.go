package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type testCleaner struct {
	hooks []types.CleanupFunc
}

func (c *testCleaner) Register(fn types.CleanupFunc)                   { c.hooks = append(c.hooks, fn) }
func (c *testCleaner) RegisterWithName(_ string, fn types.CleanupFunc) { c.hooks = append(c.hooks, fn) }
func (c *testCleaner) Promote(_ string)                                {}
func (c *testCleaner) Cleanup(_ context.Context) []error {
	var errs []error
	for i := len(c.hooks) - 1; i >= 0; i-- {
		if err := c.hooks[i](); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func newPublicRateLimitTestRouter(rdb *redis.Client, cleaner *testCleaner) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(ErrorHandler())
	rl := PublicAuthRateLimitWithRedis(rdb, cleaner)
	r.POST("/auth/invitations/lookup", rl, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.POST("/auth/register-by-invite", rl, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r
}

func TestPublicAuthRateLimitSharedAcrossReplicasViaRedis(t *testing.T) {
	mini := miniredis.RunT(t)
	rdbA := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	rdbB := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() {
		_ = rdbA.Close()
		_ = rdbB.Close()
	})

	cleanerA := &testCleaner{}
	cleanerB := &testCleaner{}
	podA := newPublicRateLimitTestRouter(rdbA, cleanerA)
	podB := newPublicRateLimitTestRouter(rdbB, cleanerB)
	t.Cleanup(func() {
		cleanerA.Cleanup(context.Background())
		cleanerB.Cleanup(context.Background())
	})

	doReq := func(engine *gin.Engine, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.RemoteAddr = "203.0.113.42:54321"
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}

	// Consume 20 requests on Pod A and 10 requests on Pod B (= 30 total budget).
	for i := 0; i < 20; i++ {
		if w := doReq(podA, "/auth/invitations/lookup"); w.Code != http.StatusOK {
			t.Fatalf("podA request %d: status = %d, want 200", i+1, w.Code)
		}
	}
	for i := 0; i < 10; i++ {
		if w := doReq(podB, "/auth/register-by-invite"); w.Code != http.StatusOK {
			t.Fatalf("podB request %d: status = %d, want 200", i+1, w.Code)
		}
	}

	// The 31st request to Pod B must be rejected via shared Redis state.
	w := doReq(podB, "/auth/invitations/lookup")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("31st request across pods: status = %d, want 429; body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Success bool `json:"success"`
		Error   struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode 429 body: %v", err)
	}
	if env.Success || env.Error.Code == 0 {
		t.Fatalf("expected AppError envelope on 429, got %s", w.Body.String())
	}

	// Cleanup hooks must be idempotent.
	if errs := cleanerA.Cleanup(context.Background()); len(errs) != 0 {
		t.Fatalf("cleanerA cleanup errors: %v", errs)
	}
	if errs := cleanerA.Cleanup(context.Background()); len(errs) != 0 {
		t.Fatalf("second cleanerA cleanup errors: %v", errs)
	}
}

func TestPublicAuthRateLimitFallsBackToLocalWhenRedisUnavailable(t *testing.T) {
	mini := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	cleaner := &testCleaner{}
	r := newPublicRateLimitTestRouter(rdb, cleaner)
	t.Cleanup(func() { cleaner.Cleanup(context.Background()) })

	// Simulate Redis outage: limiter must fall back cleanly to local window.
	mini.Close()

	for i := 0; i < publicAuthRateLimitMax; i++ {
		req := httptest.NewRequest(http.MethodPost, "/auth/invitations/lookup", nil)
		req.RemoteAddr = "198.51.100.7:12345"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("fallback request %d: status = %d, want 200", i+1, w.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/auth/invitations/lookup", nil)
	req.RemoteAddr = "198.51.100.7:12345"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("fallback request beyond limit: status = %d, want 429", w.Code)
	}
}

func TestPublicAuthRateLimitNamespaceAndEmptyIPBucket(t *testing.T) {
	mini := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	t.Setenv("WEKNORA_REDIS_NAMESPACE", "tenant-cluster-a")
	cleaner := &testCleaner{}
	r := newPublicRateLimitTestRouter(rdb, cleaner)
	t.Cleanup(func() { cleaner.Cleanup(context.Background()) })

	// Empty RemoteAddr (proxy stripped peer/XFF) must share the "_unknown_" bucket
	// under the configured namespace prefix rather than bypassing the limiter.
	for i := 0; i < publicAuthRateLimitMax; i++ {
		req := httptest.NewRequest(http.MethodPost, "/auth/invitations/lookup", nil)
		req.RemoteAddr = ""
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("empty-IP request %d: status = %d, want 200", i+1, w.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/auth/invitations/lookup", nil)
	req.RemoteAddr = ""
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("empty-IP request beyond limit: status = %d, want 429", w.Code)
	}
	if !mini.Exists("tenant-cluster-a:auth:public:ratelimit:_unknown_") {
		t.Fatalf("expected namespaced Redis key, keys=%v", mini.Keys())
	}
}
