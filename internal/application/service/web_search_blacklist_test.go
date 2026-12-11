package service

import (
	"context"
	"testing"

	infra "github.com/Tencent/WeKnora/internal/infrastructure/web_search"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWebBlacklistLiteralCharacters(t *testing.T) {
	for _, tc := range []struct {
		name, rule, url string
		want            bool
	}{
		{"blocked domain", "*://blocked.example.com/*", "https://blocked.example.com/a", true},
		{"dots are literal", "*://blocked.example.com/*", "https://blockedXexampleYcom/a", false},
		{"query punctuation", "https://example.com/search?q=a+b", "https://example.com/search?q=a+b", true},
		{"brackets are literal", "https://example.com/[docs]", "https://example.com/[docs]", true},
		{"explicit regex", `/example\.(net|org)/`, "https://example.org/a", true},
		{"invalid regex", `/[/`, "https://example.org/a", false},
		{"single slash", "/", "https://example.org/a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rules := compileBlacklist(t.Context(), []string{tc.rule})
			results := filterCompiledBlacklist([]*types.WebSearchResult{{URL: tc.url}}, rules)
			require.Equal(t, tc.want, len(results) == 0)
		})
	}
}

func TestWebClientBlacklistSnapshot(t *testing.T) {
	searcher := &recordingSearcher{results: []*types.WebSearchResult{
		{URL: "https://blocked.example.com/a"}, {URL: "https://blockedXexampleYcom/a"},
	}}
	registry := infra.NewRegistry()
	registry.Add(infra.Spec{Type: "plain", Search: searcherFactory(searcher)})
	service := &WebSearchService{registry: registry, providerRepo: filterProviderRepository{}}
	cfg := &types.WebSearchConfig{Blacklist: []string{"*://blocked.example.com/*"}}
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{WebSearchConfig: cfg})
	client, err := service.Resolve(ctx, "plain")
	require.NoError(t, err)
	// Resolution owns a stable policy for the run, even if the source config changes.
	cfg.Blacklist[0] = "*://blockedXexampleYcom/*"
	for range 2 {
		results, err := client.Search(ctx, types.WebSearchRequest{Query: "q"})
		require.NoError(t, err)
		require.Len(t, results, 1)
		require.Equal(t, "https://blockedXexampleYcom/a", results[0].URL)
	}
}
