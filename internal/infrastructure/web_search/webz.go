package web_search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	webzSearchURL        = "https://api.webz.io/api/news/context"
	maxWebzResults       = 100
	maxWebzResponseBytes = 4 << 20
)

// WebzProvider searches Webz.io's rolling news index through the REST API used by its MCP server.
type WebzProvider struct {
	client *http.Client
	apiKey string
}

// NewWebzProvider builds a credential-scoped client for the fixed HTTPS endpoint.
func NewWebzProvider(params types.WebSearchProviderParameters) (interfaces.WebSearcher, error) {
	if strings.TrimSpace(params.APIKey) == "" {
		return nil, fmt.Errorf("API token is required for Webz.io provider")
	}
	client, err := NewSearchHTTPClient(30*time.Second, params.ProxyURL)
	if err != nil {
		return nil, err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &WebzProvider{client: client, apiKey: strings.TrimSpace(params.APIKey)}, nil
}

// Name returns the registered provider identifier.
func (p *WebzProvider) Name() string { return "webz" }

// Search maps the shared country and freshness filters to Webz.io's source-country and date filters.
// API contract: https://docs.webz.io/docs/webz/news-search-api-parameters
func (p *WebzProvider) Search(
	ctx context.Context, request types.WebSearchRequest,
) ([]*types.WebSearchResult, error) {
	query := strings.TrimSpace(request.Query)
	if query == "" {
		return nil, fmt.Errorf("query is empty")
	}
	if utf8.RuneCountInString(query) > 750 || len(strings.Fields(query)) > 100 {
		return nil, fmt.Errorf("webz.io query must not exceed 750 characters or 100 words")
	}
	if err := request.Filters.Validate(); err != nil {
		return nil, err
	}
	maxResults := request.MaxResults
	if maxResults <= 0 {
		maxResults = types.DefaultWebSearchMaxResults
	}
	maxResults = min(maxResults, maxWebzResults)
	payload, err := json.Marshal(webzSearchRequest{
		Query: query, K: maxResults, Filters: webzRequestFilters(request.Filters, time.Now().UTC()),
	})
	if err != nil {
		return nil, fmt.Errorf("encode Webz.io request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webzSearchURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("webz.io search request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("webz.io search returned HTTP %d", resp.StatusCode)
	}
	body, err := readCapped(resp.Body, maxWebzResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("read Webz.io response: %w", err)
	}
	var response webzSearchResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("decode Webz.io response: %w", err)
	}
	results := make([]*types.WebSearchResult, 0, min(maxResults, len(response.Results)))
	for _, item := range response.Results {
		if strings.TrimSpace(item.Article.URL) == "" {
			continue
		}
		snippet := item.Chunk.Text
		if strings.TrimSpace(snippet) == "" {
			snippet = item.Article.Summary
		}
		result := &types.WebSearchResult{
			Title: item.Article.Title, URL: item.Article.URL, Snippet: snippet,
			Content: item.Chunk.Text, Source: p.Name(),
		}
		if request.IncludeDate {
			if publishedAt, err := time.Parse(time.RFC3339, item.Article.PublishedAt); err == nil {
				result.PublishedAt = &publishedAt
			}
		}
		results = append(results, result)
		if len(results) >= maxResults {
			break
		}
	}
	return results, nil
}

func webzRequestFilters(filters types.WebSearchFilters, now time.Time) map[string]any {
	result := make(map[string]any)
	if country := strings.ToUpper(filters.Country); country != "" && country != "ALL" {
		result["country"] = []string{country}
	}
	var from time.Time
	switch filters.Freshness {
	case "pd":
		from = now.AddDate(0, 0, -1)
	case "pw":
		from = now.AddDate(0, 0, -7)
	case "pm":
		from = now.AddDate(0, -1, 0)
	case "py":
		from = now.AddDate(-1, 0, 0)
	case "":
		return result
	default:
		start, end, _ := strings.Cut(filters.Freshness, "to")
		result["published_from"], result["published_to"] = start, end
		return result
	}
	result["published_from"] = from.Format(time.DateOnly)
	return result
}

type webzSearchRequest struct {
	Query   string         `json:"query"`
	K       int            `json:"k"`
	Filters map[string]any `json:"filters,omitempty"`
}

type webzSearchResponse struct {
	Results []struct {
		Article struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Summary     string `json:"summary"`
			PublishedAt string `json:"published_at"`
		} `json:"article"`
		Chunk struct {
			Text string `json:"text"`
		} `json:"chunk"`
	} `json:"results"`
}
