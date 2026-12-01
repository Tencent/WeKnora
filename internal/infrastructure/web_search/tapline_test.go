package web_search

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type taplineTransport func(*http.Request) (*http.Response, error)

func (f taplineTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTaplineSearchMapsRequestAndTrimsResults(t *testing.T) {
	p := &TaplineProvider{apiKey: "test-key", client: &http.Client{Transport: taplineTransport(
		func(r *http.Request) (*http.Response, error) {
			require.Equal(t, taplineSearchURL, r.URL.Scheme+"://"+r.URL.Host+r.URL.Path)
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "test-key", r.Header.Get("X-API-Key"))
			require.Equal(t, "weknora-web-search", r.Header.Get("User-Agent"))
			require.Equal(t, "rust & go", r.URL.Query().Get("query"))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{
			 "results":[
			 {"title":"One","url":"https://example.com/one","description":"Snippet","age_label":"2 days ago"},
			 {"title":"No url","description":"dropped"},
			 {"title":"Two","url":"https://example.com/two","age_label":null},
			 {"title":"Extra","url":"https://example.com/extra"}],
			 "pagination":{"next_cursor":"abc"}}`))}, nil
		},
	)}}
	results, err := p.Search(t.Context(), types.WebSearchRequest{Query: "rust & go", MaxResults: 2})
	require.NoError(t, err)
	require.Len(t, results, 2)
	require.Equal(t, "One", results[0].Title)
	require.Equal(t, "Snippet", results[0].Snippet)
	require.Equal(t, "2 days ago", results[0].Age)
	require.Nil(t, results[0].PublishedAt)
	require.Equal(t, "https://example.com/two", results[1].URL)
	require.Empty(t, results[1].Age)
	require.Equal(t, "tapline", results[1].Source)
}

func TestTaplineDefaultsLimitsAndErrors(t *testing.T) {
	for _, requested := range []int{0, 99} {
		rows := make([]string, 25)
		for i := range rows {
			rows[i] = `{"title":"T","url":"https://example.com/` + string(rune('a'+i)) + `"}`
		}
		p := &TaplineProvider{apiKey: "k", client: &http.Client{Transport: taplineTransport(
			func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
					`{"results":[` + strings.Join(rows, ",") + `]}`,
				))}, nil
			},
		)}}
		results, err := p.Search(t.Context(), types.WebSearchRequest{Query: "query", MaxResults: requested})
		require.NoError(t, err)
		if requested == 0 {
			require.Len(t, results, 5)
		} else {
			require.Len(t, results, maxTaplineResults)
		}
	}
	transport := taplineTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 401, Body: io.NopCloser(strings.NewReader(`{"detail":"secret upstream diagnostics"}`)),
		}, nil
	})
	p := &TaplineProvider{client: &http.Client{Transport: transport}}
	_, err := p.Search(context.Background(), types.WebSearchRequest{Query: "query", MaxResults: 3})
	require.ErrorContains(t, err, "HTTP 401")
	require.NotContains(t, err.Error(), "secret")
	_, err = NewTaplineProvider(types.WebSearchProviderParameters{APIKey: "  "})
	require.ErrorContains(t, err, "API key")
	provider, err := NewTaplineProvider(types.WebSearchProviderParameters{APIKey: "test"})
	require.NoError(t, err)
	require.ErrorIs(t, provider.(*TaplineProvider).client.CheckRedirect(nil, nil), http.ErrUseLastResponse)
}

func TestTaplineHandlesEmptyAndMalformedPayloads(t *testing.T) {
	for _, body := range []string{`{}`, `{"results":[]}`, `{"results":null}`} {
		p := &TaplineProvider{apiKey: "k", client: &http.Client{Transport: taplineTransport(
			func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			},
		)}}
		results, err := p.Search(t.Context(), types.WebSearchRequest{Query: "query", MaxResults: 3})
		require.NoError(t, err, body)
		require.Empty(t, results, body)
	}
	p := &TaplineProvider{apiKey: "k", client: &http.Client{Transport: taplineTransport(
		func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`<html>not json`))}, nil
		},
	)}}
	_, err := p.Search(t.Context(), types.WebSearchRequest{Query: "query", MaxResults: 3})
	require.ErrorContains(t, err, "decode Tapline response")
	_, err = p.Search(t.Context(), types.WebSearchRequest{Query: "   ", MaxResults: 3})
	require.ErrorContains(t, err, "query is empty")
}
