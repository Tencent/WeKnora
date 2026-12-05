package rss

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmcdole/gofeed"
	"github.com/stretchr/testify/require"
)

func TestFetchFeedHonorsShortRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		retryAfter string
		alwaysFail bool
		calls      int32
		wantOK     bool
	}{
		{name: "rate limited", status: 429, retryAfter: "0", calls: 2, wantOK: true},
		{name: "temporary outage", status: 503, retryAfter: "0", calls: 2, wantOK: true},
		{name: "server asks for longer delay", status: 429, retryAfter: "60", calls: 1},
		{name: "no retry hint", status: 503, calls: 1},
		{name: "permanent failure", status: 404, retryAfter: "0", calls: 1},
		{name: "second failure ends the request", status: 503, retryAfter: "0", alwaysFail: true, calls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 || tc.alwaysFail {
					if tc.retryAfter != "" {
						w.Header().Set("Retry-After", tc.retryAfter)
					}
					w.WriteHeader(tc.status)
					return
				}
				_, _ = io.WriteString(w, "example feed")
			}))
			defer server.Close()
			body, err := newClient(nil).fetchFeed(context.Background(), server.URL)
			if tc.wantOK {
				require.NoError(t, err)
				require.Equal(t, "example feed", string(body))
			} else {
				require.Error(t, err)
			}
			require.Equal(t, tc.calls, calls.Load())
		})
	}
}

func TestFeedRetryAfterHTTPDate(t *testing.T) {
	now := time.Date(2026, time.December, 3, 0, 0, 0, 0, time.UTC)
	within := now.Add(3 * time.Second).Format(http.TimeFormat)
	delay, retry := feedRetryDelay(http.StatusServiceUnavailable, within, now)
	require.True(t, retry)
	require.Equal(t, 3*time.Second, delay)
	long := now.Add(30 * time.Second).Format(http.TimeFormat)
	_, retry = feedRetryDelay(http.StatusServiceUnavailable, long, now)
	require.False(t, retry)
}

func TestFeedRetryUsesRequestContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/feed", nil)
	require.NoError(t, err)
	cancel()
	resp := &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Header:     http.Header{"Retry-After": {"3"}},
		Body:       io.NopCloser(strings.NewReader("busy")),
	}
	_, err = (&client{}).retryFeedResponse(req, resp)
	require.ErrorIs(t, err, context.Canceled)
}

func TestArticleDoesNotUseFeedRetry(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	_, _, err := newClient(nil).extractArticle(context.Background(), server.URL)
	require.Error(t, err)
	require.Equal(t, int32(1), calls.Load())
}

func TestFetchResponseSizeLimit(t *testing.T) {
	const limit = 16
	for _, chunked := range []bool{false, true} {
		for _, size := range []int{limit - 1, limit, limit + 1} {
			name := strconv.Itoa(size) + "/chunked=" + strconv.FormatBool(chunked)
			t.Run(name, func(t *testing.T) {
				body := strings.Repeat("x", size)
				server := serveResponseBody(t, body, chunked)
				got, err := newClient(nil).fetch(context.Background(), server.URL, limit, false)
				if size > limit {
					if err == nil {
						t.Fatalf("expected oversized response error, got %d bytes and no error", len(got))
					}
					if got != nil {
						t.Fatal("oversized response must not return a truncated body")
					}
					return
				}
				if err != nil {
					t.Fatalf("fetch within limit: %v", err)
				}
				if string(got) != body {
					t.Fatalf("expected %q, got %q", body, got)
				}
			})
		}
	}
}

func TestResolveItemOversizedArticleUsesFeedContent(t *testing.T) {
	const feedContent = "Complete feed fallback content"
	body := "<html><body><article>" + longArticleBody +
		strings.Repeat(" ", maxArticleSize) + "<p>Final paragraph</p></article></body></html>"
	server := serveResponseBody(t, body, true)
	item := &gofeed.Item{Title: "Article", Link: server.URL}
	resolved := NewConnector().resolveItem(context.Background(), newClient(nil),
		&gofeed.Feed{Title: "Feed"}, item, server.URL+"/feed", "item-1", feedContent)
	if string(resolved.item.Content) != feedContent {
		t.Fatalf("expected feed fallback %q, got %q", feedContent, resolved.item.Content)
	}
}

func serveResponseBody(t *testing.T, body string, chunked bool) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if chunked {
			w.(http.Flusher).Flush()
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}
