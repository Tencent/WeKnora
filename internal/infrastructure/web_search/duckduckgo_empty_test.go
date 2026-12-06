package web_search

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestDuckDuckGoEmptyFallback(t *testing.T) {
	for _, tc := range []struct {
		name       string
		htmlStatus int
		apiStatus  int
		wantError  string
	}{
		{"both empty", http.StatusOK, http.StatusOK, ""},
		{"HTML failed", http.StatusBadGateway, http.StatusOK, "HTML search failed"},
		{"API failed", http.StatusOK, http.StatusBadGateway, "API search failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hosts []string
			transport := ddgRedirectTransport(func(r *http.Request) (*http.Response, error) {
				hosts = append(hosts, r.URL.Host)
				status, body := tc.htmlStatus, "<html></html>"
				if r.URL.Host == "api.duckduckgo.com" {
					status, body = tc.apiStatus, "{}"
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			provider := &DuckDuckGoProvider{client: &http.Client{Transport: transport}}
			results, err := provider.Search(t.Context(), types.WebSearchRequest{Query: "no matches"})
			require.Equal(t, []string{"html.duckduckgo.com", "api.duckduckgo.com"}, hosts)
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			require.Empty(t, results)
		})
	}
}
