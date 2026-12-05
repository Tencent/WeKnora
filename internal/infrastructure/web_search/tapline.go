package web_search

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	taplineSearchURL = "https://api.tapline.sh/v1/brave-search/search"
	taplineUserAgent = "weknora-web-search"
)

// Tapline returns one page of 20 Brave web results and has no page-size parameter.
const maxTaplineResults = 20

// TaplineProvider queries Brave web results through the Tapline API.
type TaplineProvider struct {
	client *http.Client
	apiKey string
}

// NewTaplineProvider creates a guarded, credential-scoped Tapline search client.
func NewTaplineProvider(params types.WebSearchProviderParameters) (interfaces.WebSearcher, error) {
	if strings.TrimSpace(params.APIKey) == "" {
		return nil, fmt.Errorf("API key is required for Tapline provider")
	}
	client, err := NewSearchHTTPClient(30*time.Second, params.ProxyURL)
	if err != nil {
		return nil, err
	}
	// The official endpoint does not need redirects. Never forward the API key
	// to a redirect destination, even another public host.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &TaplineProvider{client: client, apiKey: strings.TrimSpace(params.APIKey)}, nil
}

// Name returns the provider registry identifier.
func (p *TaplineProvider) Name() string { return "tapline" }

// Search sends the query to the official Tapline Brave search endpoint and trims the page to maxResults.
func (p *TaplineProvider) Search(
	ctx context.Context, request types.WebSearchRequest,
) ([]*types.WebSearchResult, error) {
	query, maxResults := request.Query, request.MaxResults
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("query is empty")
	}
	if maxResults <= 0 {
		maxResults = 5
	}
	maxResults = min(maxResults, maxTaplineResults)
	params := url.Values{"query": {query}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, taplineSearchURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", taplineUserAgent)
	req.Header.Set("X-API-Key", p.apiKey)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tapline search request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("tapline search returned HTTP %d", resp.StatusCode)
	}
	const maxResponse = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("read Tapline response: %w", err)
	}
	if len(body) > maxResponse {
		return nil, fmt.Errorf("tapline response exceeds %d bytes", maxResponse)
	}
	var response struct {
		Results []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
			AgeLabel    string `json:"age_label"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("decode Tapline response: %w", err)
	}
	results := make([]*types.WebSearchResult, 0, min(maxResults, len(response.Results)))
	for _, row := range response.Results {
		if row.URL == "" {
			continue
		}
		results = append(results, &types.WebSearchResult{
			Title: row.Title, URL: row.URL, Snippet: row.Description, Source: p.Name(), Age: row.AgeLabel,
		})
		if len(results) == maxResults {
			break
		}
	}
	return results, nil
}
