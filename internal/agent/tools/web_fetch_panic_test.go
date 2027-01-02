package tools

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// panickingWebContentFetcher panics while reading the listed URLs, standing in
// for a parser bug triggered by an unexpected external page.
type panickingWebContentFetcher struct {
	mu        sync.Mutex
	panicURLs map[string]bool
	callCount map[string]int
}

func (fetcher *panickingWebContentFetcher) Fetch(_ context.Context, rawURL string) (*types.WebPage, error) {
	fetcher.mu.Lock()
	fetcher.callCount[rawURL]++
	shouldPanic := fetcher.panicURLs[rawURL]
	fetcher.mu.Unlock()
	if shouldPanic {
		panic("unexpected page structure")
	}
	return &types.WebPage{Content: "page " + rawURL}, nil
}

func (fetcher *panickingWebContentFetcher) calls(rawURL string) int {
	fetcher.mu.Lock()
	defer fetcher.mu.Unlock()
	return fetcher.callCount[rawURL]
}

func newPanickingWebContentFetcher(panicURLs ...string) *panickingWebContentFetcher {
	fetcher := &panickingWebContentFetcher{panicURLs: map[string]bool{}, callCount: map[string]int{}}
	for _, rawURL := range panicURLs {
		fetcher.panicURLs[rawURL] = true
	}
	return fetcher
}

// executeWithin fails the test instead of hanging when a panicked fetch leaves
// its waiters blocked.
func executeWithin(t *testing.T, timeout time.Duration, run func() (*types.ToolResult, error)) *types.ToolResult {
	t.Helper()
	type outcome struct {
		result *types.ToolResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := run()
		done <- outcome{result, err}
	}()
	select {
	case got := <-done:
		require.NoError(t, got.err)
		return got.result
	case <-time.After(timeout):
		t.Fatalf("tool did not return within %s", timeout)
		return nil
	}
}

func TestWebFetchPagePanicIsContained(t *testing.T) {
	const panicURL = "https://example.com/broken"
	const healthyURL = "https://example.com/healthy"
	fetcher := newPanickingWebContentFetcher(panicURL)
	tool := NewWebFetchTool(fetcher)

	result := executeWithin(t, 5*time.Second, func() (*types.ToolResult, error) {
		return tool.Execute(context.Background(), webFetchArgs(
			WebFetchItem{URL: panicURL},
			WebFetchItem{URL: healthyURL},
		))
	})

	require.True(t, result.Success)
	items := result.Data["results"].([]map[string]interface{})
	require.Len(t, items, 2)
	assert.Equal(t, "failed", items[0]["status"])
	assert.Equal(t, true, items[0]["retryable"])
	assert.Equal(t, "success", items[1]["status"])
	assert.Equal(t, "page "+healthyURL, items[1]["raw_content"])
}

func TestWebFetchPagePanicIsNotCachedAsPermanentFailure(t *testing.T) {
	const panicURL = "https://example.com/broken"
	fetcher := newPanickingWebContentFetcher(panicURL)
	tool := NewWebFetchTool(fetcher)

	for attempt := 1; attempt <= 2; attempt++ {
		result := executeWithin(t, 5*time.Second, func() (*types.ToolResult, error) {
			return tool.Execute(context.Background(), webFetchArgs(WebFetchItem{URL: panicURL}))
		})
		items := result.Data["results"].([]map[string]interface{})
		require.Len(t, items, 1)
		assert.Equal(t, "failed", items[0]["status"])
		assert.Equal(t, attempt, fetcher.calls(panicURL), "a panicked fetch must be retried on the next call")
	}
}

func TestWebSearchContentPagePanicIsContained(t *testing.T) {
	const panicURL = "https://example.com/broken"
	const healthyURL = "https://example.com/healthy"
	svc := &fakeWebSearchProvider{results: []*types.WebSearchResult{
		{URL: panicURL, Snippet: "broken"},
		{URL: healthyURL, Snippet: "healthy"},
	}}
	fetcher := newPanickingWebContentFetcher(panicURL)
	search := NewWebSearchTool(svc, 5).WithPageReader(NewWebFetchTool(fetcher))
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))

	result := executeWithin(t, 5*time.Second, func() (*types.ToolResult, error) {
		return search.Execute(ctx, []byte(`{"query":"q","content":true}`))
	})

	require.True(t, result.Success)
	rows := result.Data["results"].([]map[string]interface{})
	require.Len(t, rows, 2)
	assert.Equal(t, "failed", rows[0]["page_status"])
	assert.Equal(t, "success", rows[1]["page_status"])
}

func TestPanickedWebFetchResultIsRetryableFailure(t *testing.T) {
	result := panickedWebFetchResult(" https://example.com/broken ")
	assert.Equal(t, "failed", result.status)
	assert.Equal(t, "https://example.com/broken", result.data["url"])
	assert.Equal(t, true, result.data["retryable"])
}
