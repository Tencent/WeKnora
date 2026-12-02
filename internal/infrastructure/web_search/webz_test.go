package web_search

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type webzTransport func(*http.Request) (*http.Response, error)

func (f webzTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWebzSearchMapsRequestAndResults(t *testing.T) {
	provider := &WebzProvider{apiKey: "test-token", client: &http.Client{Transport: webzTransport(
		func(r *http.Request) (*http.Response, error) {
			require.Equal(t, webzSearchURL, r.URL.String())
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "Bearer test-token", r.Header.Get("Authorization"))
			require.Equal(t, "application/json", r.Header.Get("Content-Type"))
			var body webzSearchRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "renewable energy", body.Query)
			require.Equal(t, 2, body.K)
			require.Equal(t, map[string]any{
				"country": []any{"GB"}, "published_from": "2026-11-01", "published_to": "2026-11-30",
			}, body.Filters)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"results":[
			 {"article":{"title":"First","url":"https://example.com/1","summary":"Summary",
			   "published_at":"2026-11-20T07:07:00.000+03:00"},"chunk":{"text":"Relevant excerpt"}},
			 {"article":{"title":"Missing URL"}},
			 {"article":{"title":"Second","url":"https://example.com/2","summary":"Fallback",
			   "published_at":"invalid"}},
			 {"article":{"title":"Extra","url":"https://example.com/3"}}]}`))}, nil
		},
	)}}
	results, err := provider.Search(t.Context(), types.WebSearchRequest{
		Query: " renewable energy ", MaxResults: 2, IncludeDate: true,
		Filters: types.WebSearchFilters{Country: "gb", Freshness: "2026-11-01to2026-11-30"},
	})
	require.NoError(t, err)
	require.Len(t, results, 2)
	require.Equal(t, "First", results[0].Title)
	require.Equal(t, "Relevant excerpt", results[0].Snippet)
	require.Equal(t, "Relevant excerpt", results[0].Content)
	require.Equal(t, "webz", results[0].Source)
	require.NotNil(t, results[0].PublishedAt)
	require.Equal(t, "2026-11-20T04:07:00Z", results[0].PublishedAt.UTC().Format(time.RFC3339))
	require.Equal(t, "https://example.com/2", results[1].URL)
	require.Equal(t, "Fallback", results[1].Snippet)
	require.Nil(t, results[1].PublishedAt)
}

func TestWebzDefaultsResultCapAndDateOptOut(t *testing.T) {
	for _, tc := range []struct{ requested, expected int }{{0, 10}, {-1, 10}, {101, 100}} {
		provider := &WebzProvider{client: &http.Client{Transport: webzTransport(
			func(r *http.Request) (*http.Response, error) {
				var body webzSearchRequest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				require.Equal(t, tc.expected, body.K)
				require.Empty(t, body.Filters)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
					`{"results":[{"article":{"url":"https://example.com","published_at":"2026-11-01T00:00:00Z"}}]}`,
				))}, nil
			},
		)}}
		results, err := provider.Search(t.Context(), types.WebSearchRequest{
			Query: "news", MaxResults: tc.requested, Filters: types.WebSearchFilters{Country: "ALL"},
		})
		require.NoError(t, err)
		require.Len(t, results, 1)
		require.Nil(t, results[0].PublishedAt)
	}
}

func TestWebzFreshnessFilters(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ freshness, from string }{
		{"pd", "2026-12-01"}, {"pw", "2026-11-25"}, {"pm", "2026-11-02"}, {"py", "2025-12-02"},
	} {
		t.Run(tc.freshness, func(t *testing.T) {
			got := webzRequestFilters(types.WebSearchFilters{Freshness: tc.freshness}, now)
			require.Equal(t, map[string]any{"published_from": tc.from}, got)
		})
	}
}

func TestWebzRejectsInvalidRequestsBeforeSending(t *testing.T) {
	provider := &WebzProvider{client: &http.Client{Transport: webzTransport(
		func(*http.Request) (*http.Response, error) {
			t.Fatal("invalid request reached the provider")
			return nil, nil
		},
	)}}
	for _, request := range []types.WebSearchRequest{
		{Query: "  "},
		{Query: strings.Repeat("查", 751)},
		{Query: strings.Repeat("a ", 101)},
		{Query: "q", Filters: types.WebSearchFilters{Country: "invalid"}},
		{Query: "q", Filters: types.WebSearchFilters{Freshness: "2026-12-02to2026-12-01"}},
	} {
		_, err := provider.Search(t.Context(), request)
		require.Error(t, err)
	}
}

func TestWebzResponseErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"credentials", 401, "sensitive diagnostic", "HTTP 401"},
		{"credits", 402, "sensitive diagnostic", "HTTP 402"},
		{"rate limit", 429, "sensitive diagnostic", "HTTP 429"},
		{"invalid JSON", 200, "{", "decode Webz.io response"},
		{"oversized", 200, strings.Repeat(" ", maxWebzResponseBytes+1), "read Webz.io response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &WebzProvider{client: &http.Client{Transport: webzTransport(
				func(*http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)),
					}, nil
				},
			)}}
			_, err := provider.Search(t.Context(), types.WebSearchRequest{Query: "news"})
			require.ErrorContains(t, err, tc.want)
			require.NotContains(t, err.Error(), "sensitive diagnostic")
		})
	}
}

func TestWebzConstructorAndCancellation(t *testing.T) {
	_, err := NewWebzProvider(types.WebSearchProviderParameters{APIKey: " "})
	require.ErrorContains(t, err, "API token")
	searcher, err := NewWebzProvider(types.WebSearchProviderParameters{APIKey: " token "})
	require.NoError(t, err)
	provider := searcher.(*WebzProvider)
	require.Equal(t, "token", provider.apiKey)
	require.ErrorIs(t, provider.client.CheckRedirect(nil, nil), http.ErrUseLastResponse)
	provider.client = &http.Client{Transport: webzTransport(func(r *http.Request) (*http.Response, error) {
		return nil, r.Context().Err()
	})}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = provider.Search(ctx, types.WebSearchRequest{Query: "news"})
	require.ErrorIs(t, err, context.Canceled)
}
