package web_search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// ContextProvider searches Context.dev with query-relevant Highlights.
type ContextProvider struct {
	client *http.Client
	apiKey string
}

// NewContextProvider creates a credential-scoped Context.dev search client.
func NewContextProvider(params types.WebSearchProviderParameters) (interfaces.WebSearcher, error) {
	key := strings.TrimSpace(params.APIKey)
	if key == "" {
		return nil, fmt.Errorf("API key is required for Context.dev provider")
	}
	client, err := NewSearchHTTPClient(30*time.Second, params.ProxyURL)
	if err != nil {
		return nil, fmt.Errorf("invalid Context.dev proxy configuration")
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &ContextProvider{client: client, apiKey: key}, nil
}

// Name returns the provider registry identifier.
func (p *ContextProvider) Name() string { return "context" }

// Search returns Highlights as search snippets; unavailable passages are labelled description-only.
func (p *ContextProvider) Search(
	ctx context.Context, request types.WebSearchRequest,
) ([]*types.WebSearchResult, error) {
	query := strings.TrimSpace(request.Query)
	if query == "" || utf8.RuneCountInString(query) > 500 {
		return nil, fmt.Errorf("context.dev query must contain between 1 and 500 characters")
	}
	if request.Filters != (types.WebSearchFilters{}) {
		return nil, fmt.Errorf("context.dev provider does not support country/freshness filters")
	}
	limit := request.MaxResults
	if limit <= 0 {
		limit = 5
	}
	limit = min(limit, 20)
	payload := struct {
		Query             string `json:"query"`
		NumResults        int    `json:"numResults"`
		HighlightsOptions struct {
			Enabled bool `json:"enabled"`
		} `json:"highlightsOptions"`
	}{Query: query, NumResults: max(10, limit)}
	payload.HighlightsOptions.Enabled = true
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to encode Context.dev search request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.context.dev/v1/web/search", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create Context.dev search request")
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WeKnora/1.0")
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Transport errors can include raw or escaped credential-bearing headers.
		return nil, fmt.Errorf("context.dev search request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("context.dev search returned HTTP %d", resp.StatusCode)
	}
	const maxResponse = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("failed to read bounded Context.dev search response")
	}
	var response struct {
		Partial json.RawMessage `json:"partial"`
		Results *[]struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
			Highlights  *struct {
				Code       *string  `json:"code"`
				Highlights []string `json:"highlights"`
			} `json:"highlights"`
		} `json:"results"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.Results == nil {
		return nil, fmt.Errorf("invalid Context.dev search response")
	}
	partial := string(response.Partial)
	if partial != "" && partial != "true" && partial != "false" {
		return nil, fmt.Errorf("invalid Context.dev partial-result status")
	}
	results := make([]*types.WebSearchResult, 0, min(limit, len(*response.Results)))
	for _, row := range *response.Results {
		if row.Highlights != nil && row.Highlights.Code == nil {
			return nil, fmt.Errorf("invalid Context.dev Highlights status")
		}
		parsed, err := url.Parse(row.URL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
			parsed.Hostname() == "" || parsed.User != nil {
			continue
		}
		snippet := ""
		if row.Highlights != nil && *row.Highlights.Code == "SUCCESS" {
			snippet = strings.TrimSpace(strings.Join(row.Highlights.Highlights, "\n"))
		}
		if snippet == "" {
			snippet = "[Highlights unavailable; search description only.] " + row.Description
		}
		if partial == "true" {
			snippet = "[Partial search results.] " + snippet
		}
		results = append(results, &types.WebSearchResult{
			Title: row.Title, URL: row.URL, Snippet: snippet, Source: p.Name(),
		})
		if len(results) == limit {
			break
		}
	}
	if partial == "true" && len(results) == 0 {
		return nil, fmt.Errorf("context.dev returned partial search results without usable URLs")
	}
	return results, nil
}
