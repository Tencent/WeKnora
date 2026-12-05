package metrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestModelLimiterHandler(t *testing.T) {
	stats := []limiter.RuntimeStat{
		{ModelID: "id-a", Name: "private model name", Active: 2, Waiting: 7, Limit: 3},
		{ModelID: "id-b", Active: 0, Limit: 5},
		{ModelID: "unused", Limit: 0},
	}
	handler := modelLimiterHandler(func(ctx context.Context) ([]limiter.RuntimeStat, bool, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("expected a deadline for collecting limiter stats")
		}
		return stats, true, nil
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"# TYPE weknora_model_limiter_active gauge\n",
		"weknora_model_limiter_active{model_id=\"id-a\"} 2\n",
		"weknora_model_limiter_active{model_id=\"id-b\"} 0\n",
		"# TYPE weknora_model_limiter_limit gauge\n",
		"weknora_model_limiter_limit{model_id=\"id-a\"} 3\n",
		"weknora_model_limiter_limit{model_id=\"id-b\"} 5\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in scrape:\n%s", want, body)
		}
	}
	for _, excluded := range []string{"private model name", "unused", "go_goroutines"} {
		if strings.Contains(body, excluded) {
			t.Errorf("unexpected %q in scrape:\n%s", excluded, body)
		}
	}

	stats = stats[1:2]
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "id-a") {
		t.Fatalf("unexpected scrape after a series disappeared: %d %s", rec.Code, rec.Body)
	}
}

func TestModelLimiterHandlerReadsLivePermits(t *testing.T) {
	limiter.SetGovernor(limiter.NewLocalLimiter(), 4)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })
	handler := ModelLimiterHandler()

	release := limiter.Gate(types.WithBackgroundTask(t.Context()), "local-model")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "weknora_model_limiter_active{model_id=\"local-model\"} 1\n") {
		t.Errorf("unexpected scrape with permit held: %d %s", rec.Code, rec.Body)
	}

	release()
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), "weknora_model_limiter_active{model_id=\"local-model\"} 0\n") {
		t.Errorf("unexpected scrape after permit released: %d %s", rec.Code, rec.Body)
	}
}

func TestModelLimiterHandlerUnavailableStats(t *testing.T) {
	handler := modelLimiterHandler(func(context.Context) ([]limiter.RuntimeStat, bool, error) {
		partial := []limiter.RuntimeStat{{ModelID: "partial", Active: 2, Limit: 3}}
		return partial, true, errors.New("internal Redis address")
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != "model limiter statistics unavailable\n" {
		t.Fatalf("unexpected scrape error response: %d %s", rec.Code, rec.Body)
	}
}

func TestModelLimiterHandlerWithoutGovernor(t *testing.T) {
	handler := modelLimiterHandler(func(context.Context) ([]limiter.RuntimeStat, bool, error) {
		return nil, false, nil
	})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("unexpected scrape without a governor: %d %s", rec.Code, rec.Body)
	}
}

func TestModelLimiterHandlerOnlyServesMetrics(t *testing.T) {
	handler := modelLimiterHandler(func(context.Context) ([]limiter.RuntimeStat, bool, error) {
		t.Fatal("unexpected collection of limiter stats")
		return nil, false, nil
	})
	for _, tc := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/api/v1/system/admin/runtime/queues", http.StatusNotFound},
		{http.MethodPost, "/metrics", http.StatusMethodNotAllowed},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.status {
			t.Errorf("%s %s: got %d, want %d", tc.method, tc.path, rec.Code, tc.status)
		}
	}
}
