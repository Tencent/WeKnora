package web_search

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

type contextRoundTrip func(*http.Request) (*http.Response, error)

func (f contextRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func contextFixture(t *testing.T, status int, payload string, inspect func(*http.Request)) *ContextProvider {
	t.Helper()
	searcher, err := NewContextProvider(types.WebSearchProviderParameters{APIKey: "private-canary-'\\\"-value"})
	if err != nil {
		t.Fatal(err)
	}
	p := searcher.(*ContextProvider)
	p.client.Transport = contextRoundTrip(func(r *http.Request) (*http.Response, error) {
		if inspect != nil {
			inspect(r)
		}
		return &http.Response{
			StatusCode: status, Body: io.NopCloser(strings.NewReader(payload)), Header: http.Header{},
		}, nil
	})
	return p
}

func TestContextRequestAndHighlights(t *testing.T) {
	payload := `{"results":[{"title":"Go","url":"https://go.dev/doc/","description":"description",` +
		`"highlights":{"code":"SUCCESS","highlights":["first passage","second passage"]}},` +
		`{"title":"Other","url":"https://example.org/","description":"other"}]}`
	p := contextFixture(t, 200, payload, func(r *http.Request) {
		if r.Method != http.MethodPost || r.URL.String() != "https://api.context.dev/v1/web/search" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer private-canary-'\\\"-value" ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Error("missing request headers")
		}
		body, _ := io.ReadAll(r.Body)
		for _, expected := range []string{
			`"query":"Go language"`, `"numResults":1,`, `"highlightsOptions":{"enabled":true}`,
		} {
			if !strings.Contains(string(body), expected) {
				t.Errorf("missing request property: %s", expected)
			}
		}
		if strings.Contains(string(body), "markdown") {
			t.Error("search should not request full-page Markdown")
		}
	})
	rows, err := p.Search(context.Background(), types.WebSearchRequest{Query: "Go language", MaxResults: 1})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	if rows[0].URL != "https://go.dev/doc/" || rows[0].Source != "context" ||
		rows[0].Snippet != "first passage\nsecond passage" || rows[0].Content != "" {
		t.Fatalf("unexpected normalized result: %+v", rows[0])
	}
}

func TestContextHighlightsFallback(t *testing.T) {
	for _, highlights := range []string{
		`null`, `{"code":"SUCCESS","highlights":null}`, `{"code":"SUCCESS","highlights":[]}`,
		`{"code":"WEBSITE_NOT_FOUND","highlights":["must not use"]}`,
		`{"code":"FUTURE_STATUS","highlights":["must not use"]}`,
	} {
		t.Run(highlights, func(t *testing.T) {
			payload := `{"results":[{"title":"Go","url":"https://go.dev/",` +
				`"description":"search description","highlights":` + highlights + `}]}`
			p := contextFixture(t, 200, payload, nil)
			rows, err := p.Search(context.Background(), types.WebSearchRequest{Query: "go"})
			if err != nil || len(rows) != 1 || !strings.Contains(rows[0].Snippet, "description only") ||
				!strings.Contains(rows[0].Snippet, "search description") ||
				strings.Contains(rows[0].Snippet, "must not use") {
				t.Fatalf("rows=%+v err=%v", rows, err)
			}
		})
	}
}

func TestContextMalformedAndEmpty(t *testing.T) {
	for _, payload := range []string{
		`not-json`, `{}`, `{"results":null}`, `{"results":{}}`,
		`{"results":[{"url":"https://go.dev/","highlights":{"code":null}}]}`,
		`{"results":[{"url":"https://go.dev/","highlights":{"code":42}}]}`,
		`{"results":[{"url":"https://go.dev/","highlights":{}}]}`,
		`{"results":[{"url":"https://go.dev/","highlights":{"code":"SUCCESS","highlights":[false]}}]}`,
	} {
		t.Run(payload, func(t *testing.T) {
			p := contextFixture(t, 200, payload, nil)
			if _, err := p.Search(context.Background(), types.WebSearchRequest{Query: "go"}); err == nil {
				t.Fatal("malformed response accepted")
			}
		})
	}
	p := contextFixture(t, 200, `{"results":[]}`, nil)
	rows, err := p.Search(context.Background(), types.WebSearchRequest{Query: "go"})
	if err != nil || len(rows) != 0 {
		t.Fatalf("empty collection: %v %v", rows, err)
	}
}

func TestContextBoundaries(t *testing.T) {
	for _, query := range []string{"", "  ", strings.Repeat("界", 501)} {
		p := contextFixture(t, 200, `{"results":[]}`, func(*http.Request) { t.Fatal("invalid query sent") })
		if _, err := p.Search(context.Background(), types.WebSearchRequest{Query: query}); err == nil {
			t.Fatal("invalid query accepted")
		}
	}
	for _, count := range []int{-1, 0, 1, 10, 20, 101} {
		p := contextFixture(t, 200, `{"results":[]}`, func(r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			want := min(20, count)
			if want <= 0 {
				want = 5
			}
			if !strings.Contains(string(body), fmt.Sprintf(`"numResults":%d,`, want)) {
				t.Errorf("count %d: unexpected request", count)
			}
		})
		request := types.WebSearchRequest{Query: strings.Repeat("界", 500), MaxResults: count}
		if _, err := p.Search(context.Background(), request); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewContextProvider(types.WebSearchProviderParameters{}); err == nil {
		t.Fatal("missing key accepted")
	}
	p := contextFixture(t, 200, `{"results":[]}`, func(*http.Request) { t.Fatal("unsupported filters sent") })
	request := types.WebSearchRequest{Query: "go", Filters: types.WebSearchFilters{Country: "US"}}
	if _, err := p.Search(context.Background(), request); err == nil {
		t.Fatal("unsupported filters accepted")
	}
}

func TestContextReturnedCountLimits(t *testing.T) {
	row := `{"title":"Go","url":"https://go.dev/","highlights":{"code":"SUCCESS","highlights":["passage"]}}`
	payload := `{"results":[` + strings.TrimSuffix(strings.Repeat(row+",", 30), ",") + `]}`
	for _, test := range []struct{ input, returned int }{{0, 5}, {-1, 5}, {1, 1}, {20, 20}, {101, 20}} {
		p := contextFixture(t, 200, payload, nil)
		rows, err := p.Search(context.Background(), types.WebSearchRequest{Query: "go", MaxResults: test.input})
		if err != nil || len(rows) != test.returned {
			t.Fatalf("limit %d: returned %d, want %d; err=%v", test.input, len(rows), test.returned, err)
		}
	}
}

func TestContextSafeFailures(t *testing.T) {
	canary := "private-canary-'\\\"-value"
	for _, status := range []int{301, 400, 401, 402, 403, 429, 500} {
		p := contextFixture(t, status, canary, nil)
		_, err := p.Search(context.Background(), types.WebSearchRequest{Query: "go"})
		if err == nil || strings.Contains(fmt.Sprintf("%+v", err), "private-canary") {
			t.Fatalf("status %d: unsafe or absent error", status)
		}
	}
	p := contextFixture(t, 200, "", nil)
	p.client.Transport = contextRoundTrip(func(*http.Request) (*http.Response, error) {
		return nil, errors.New(canary)
	})
	_, err := p.Search(context.Background(), types.WebSearchRequest{Query: "go"})
	if err == nil || strings.Contains(fmt.Sprintf("%+v", err), "private-canary") || errors.Unwrap(err) != nil {
		t.Fatal("transport error is not credential-safe")
	}
	p = contextFixture(t, 200, `{"results":[]}`, nil)
	if err := p.client.CheckRedirect(&http.Request{}, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatal("redirects must be refused")
	}
	p = contextFixture(t, 200, strings.Repeat("x", (4<<20)+1), nil)
	if _, err := p.Search(context.Background(), types.WebSearchRequest{Query: "go"}); err == nil {
		t.Fatal("oversized response accepted")
	}
}

func TestContextPartialAndMissingURL(t *testing.T) {
	payload := `{"partial":true,"results":[{"title":"missing URL"},{"title":"Go","url":"https://go.dev/",` +
		`"highlights":{"code":"SUCCESS","highlights":["real passage"]}}]}`
	p := contextFixture(t, 200, payload, nil)
	rows, err := p.Search(context.Background(), types.WebSearchRequest{Query: "go"})
	if err != nil || len(rows) != 1 || !strings.Contains(rows[0].Snippet, "Partial") ||
		!strings.Contains(rows[0].Snippet, "real passage") {
		t.Fatalf("partial collection not labelled: %+v %v", rows, err)
	}
}

func TestContextCancellation(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		p := contextFixture(t, 200, "", nil)
		p.client.Transport = contextRoundTrip(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		ctx, cancel := context.WithCancel(context.Background())
		if timeout {
			ctx, cancel = context.WithTimeout(context.Background(), time.Millisecond)
		} else {
			cancel()
		}
		_, err := p.Search(ctx, types.WebSearchRequest{Query: "go"})
		cancel()
		want := context.Canceled
		if timeout {
			want = context.DeadlineExceeded
		}
		if !errors.Is(err, want) {
			t.Fatalf("cancellation lost: %v", err)
		}
	}
}
