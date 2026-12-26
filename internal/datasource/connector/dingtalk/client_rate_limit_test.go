package dingtalk

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
)

// qpsLimitBody is the body DingTalk returns when the app is throttled. It
// arrives with HTTP 403, so it must not be reported as invalid credentials.
const qpsLimitBody = `{"code":"Forbidden.AccessDenied.QpsLimitForApi","message":"qps limit"}`

func TestClientRetriesQpsLimitedForbiddenAndSucceeds(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		attempts++
		current := attempts
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if current == 1 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(qpsLimitBody))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	client := testClient(server)
	client.token = "cached"
	client.tokenExpiry = time.Now().Add(time.Hour)

	var result struct {
		OK bool `json:"ok"`
	}
	if err := client.doJSON(context.Background(), http.MethodGet, "/throttled", nil, true, &result); err != nil {
		t.Fatalf("doJSON() error = %v", err)
	}
	if !result.OK {
		t.Fatalf("doJSON() result = %+v", result)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
}

func TestClientReportsExhaustedQpsLimitAsRateLimitNotCredentials(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		attempts++
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(qpsLimitBody))
	}))
	defer server.Close()

	client := testClient(server)
	client.token = "cached"
	client.tokenExpiry = time.Now().Add(time.Hour)

	err := client.doJSON(context.Background(), http.MethodGet, "/throttled", nil, true, nil)
	if err == nil {
		t.Fatal("doJSON() error = nil")
	}
	if errors.Is(err, datasource.ErrInvalidCredentials) {
		t.Fatalf("qps-limited 403 reported as invalid credentials: %v", err)
	}
	if !errors.Is(err, datasource.ErrRateLimited) {
		t.Fatalf("qps-limited 403 error = %v, want datasource.ErrRateLimited", err)
	}
	if !strings.Contains(err.Error(), "QpsLimitForApi") {
		t.Fatalf("error does not carry the DingTalk code: %v", err)
	}
	if attempts != maxAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, maxAttempts)
	}
}

func TestClientReportsExhausted429AsRateLimit(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		attempts++
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"code":"TooManyRequests","message":"rate limit"}`))
	}))
	defer server.Close()

	client := testClient(server)
	client.token = "cached"
	client.tokenExpiry = time.Now().Add(time.Hour)

	err := client.doJSON(context.Background(), http.MethodGet, "/throttled", nil, true, nil)
	if !errors.Is(err, datasource.ErrRateLimited) {
		t.Fatalf("exhausted 429 error = %v, want datasource.ErrRateLimited", err)
	}
	if errors.Is(err, datasource.ErrInvalidCredentials) {
		t.Fatalf("exhausted 429 reported as invalid credentials: %v", err)
	}
	if attempts != maxAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, maxAttempts)
	}
}

func TestClientKeepsPermissionSemanticsForOtherForbidden(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		attempts++
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"Forbidden.AccessDenied.AccessTokenPermissionDenied"}`))
	}))
	defer server.Close()

	client := testClient(server)
	client.token = "cached"
	client.tokenExpiry = time.Now().Add(time.Hour)

	err := client.doJSON(context.Background(), http.MethodGet, "/forbidden", nil, true, nil)
	if !errors.Is(err, datasource.ErrInvalidCredentials) {
		t.Fatalf("permission 403 error = %v, want invalid credentials", err)
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1 (a permission failure must not be retried)", attempts)
	}
}
