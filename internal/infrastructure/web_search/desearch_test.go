package web_search

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

const desearchCanaryKey = "desearch-test-canary"

func TestNewDesearchProvider(t *testing.T) {
	_, err := NewDesearchProvider(types.WebSearchProviderParameters{APIKey: " \t"})
	require.ErrorContains(t, err, "API key is required")

	searcher, err := NewDesearchProvider(types.WebSearchProviderParameters{APIKey: " " + desearchCanaryKey + " "})
	require.NoError(t, err)
	provider := searcher.(*DesearchProvider)
	require.Equal(t, desearchCanaryKey, provider.apiKey)
	require.Equal(t, "desearch", provider.Name())
	require.ErrorIs(t, provider.client.CheckRedirect(nil, nil), http.ErrUseLastResponse)
}

func TestDesearchSearchMapsResultsAndAppliesLimit(t *testing.T) {
	const item = `{"title":"Search result","link":"https://example.com/page","snippet":"Page excerpt"}`
	const resultCount = 21
	body := `{"data":[` + strings.Repeat(item+",", resultCount-1) + item + `]}`
	for _, tc := range []struct {
		name      string
		requested int
		want      int
	}{
		{name: "default", want: 5},
		{name: "requested count", requested: 2, want: 2},
		{name: "page limit", requested: 25, want: 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &DesearchProvider{apiKey: desearchCanaryKey, client: &http.Client{
				Transport: maxResultsTransport(func(r *http.Request) (*http.Response, error) {
					require.Equal(t, http.MethodGet, r.Method)
					require.Equal(t, "https", r.URL.Scheme)
					require.Equal(t, "api.desearch.ai", r.URL.Host)
					require.Equal(t, "/web", r.URL.Path)
					require.Equal(t, "Go + web & 搜索", r.URL.Query().Get("query"))
					require.Len(t, r.URL.Query(), 1)
					require.Equal(t, desearchCanaryKey, r.Header.Get("Authorization"))
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
				}),
			}}
			request := types.WebSearchRequest{
				Query:       " Go + web & 搜索 ",
				MaxResults:  tc.requested,
				IncludeDate: true,
			}
			results, err := provider.Search(t.Context(), request)
			require.NoError(t, err)
			require.Len(t, results, tc.want)
			require.Equal(t, &types.WebSearchResult{
				Title: "Search result", URL: "https://example.com/page", Snippet: "Page excerpt", Source: "desearch",
			}, results[0])
		})
	}
}

func TestDesearchSearchResponseFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "empty results", status: http.StatusOK, body: `{"data":[]}`},
		{
			name:   "unauthorized",
			status: http.StatusUnauthorized,
			body:   desearchCanaryKey,
			want:   "desearch API returned status 401",
		},
		{
			name:   "rate limited",
			status: http.StatusTooManyRequests,
			body:   desearchCanaryKey,
			want:   "desearch API returned status 429",
		},
		{
			name:   "malformed JSON",
			status: http.StatusOK,
			body:   desearchCanaryKey,
			want:   "invalid Desearch search response",
		},
		{name: "missing data", status: http.StatusOK, body: `{}`, want: "invalid Desearch search response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &DesearchProvider{apiKey: desearchCanaryKey, client: &http.Client{
				Transport: maxResultsTransport(func(_ *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				}),
			}}
			results, err := provider.Search(t.Context(), types.WebSearchRequest{Query: "test"})
			if tc.want == "" {
				require.NoError(t, err)
				require.Empty(t, results)
				return
			}
			require.EqualError(t, err, tc.want)
			require.NotContains(t, err.Error(), desearchCanaryKey)
			require.Nil(t, results)
		})
	}
}

func TestDesearchSearchRejectsBlankQuery(t *testing.T) {
	provider := &DesearchProvider{}
	_, err := provider.Search(t.Context(), types.WebSearchRequest{Query: " \t"})
	require.EqualError(t, err, "query is empty")
}
