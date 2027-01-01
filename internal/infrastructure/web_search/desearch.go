package web_search

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	desearchSearchURL      = "https://api.desearch.ai/web"
	desearchSearchTimeout  = 15 * time.Second
	defaultDesearchResults = 5
	maxDesearchResults     = 20
)

// DesearchProvider implements web search using the Desearch SERP API.
type DesearchProvider struct {
	client *http.Client
	apiKey string
}

// NewDesearchProvider creates a Desearch searcher using the tenant's API key and proxy settings.
func NewDesearchProvider(params types.WebSearchProviderParameters) (interfaces.WebSearcher, error) {
	apiKey := strings.TrimSpace(params.APIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("API key is required for Desearch provider")
	}
	client, err := NewSearchHTTPClient(desearchSearchTimeout, params.ProxyURL)
	if err != nil {
		return nil, err
	}
	// Restrict the credential to the fixed API endpoint.
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &DesearchProvider{client: client, apiKey: apiKey}, nil
}

// Name returns the provider type identifier.
func (p *DesearchProvider) Name() string { return string(types.WebSearchProviderTypeDesearch) }

// Search returns up to one page of results from the Desearch SERP API.
func (p *DesearchProvider) Search(
	ctx context.Context,
	request types.WebSearchRequest,
) ([]*types.WebSearchResult, error) {
	query := strings.TrimSpace(request.Query)
	if query == "" {
		return nil, fmt.Errorf("query is empty")
	}
	maxResults := request.MaxResults
	if maxResults <= 0 {
		maxResults = defaultDesearchResults
	}
	maxResults = min(maxResults, maxDesearchResults)

	params := url.Values{"query": {query}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, desearchSearchURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create Desearch request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", p.apiKey)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to execute Desearch request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// Error bodies may contain credentials or other sensitive request details.
		return nil, fmt.Errorf("desearch API returned status %d", resp.StatusCode)
	}

	body, err := readCapped(resp.Body, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to read Desearch response: %w", err)
	}
	var data desearchSearchResponse
	if err := json.Unmarshal(body, &data); err != nil || data.Data == nil {
		return nil, fmt.Errorf("invalid Desearch search response")
	}

	items := data.Data[:min(len(data.Data), maxResults)]
	results := make([]*types.WebSearchResult, 0, len(items))
	for _, item := range items {
		results = append(results, &types.WebSearchResult{
			Title:   item.Title,
			URL:     item.Link,
			Snippet: item.Snippet,
			Source:  p.Name(),
		})
	}
	return results, nil
}

type desearchSearchResponse struct {
	Data []struct {
		Title   string `json:"title"`
		Link    string `json:"link"`
		Snippet string `json:"snippet"`
	} `json:"data"`
}
