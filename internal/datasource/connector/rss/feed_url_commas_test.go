package rss

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestFeedURLsPreserveCommasWithinAddresses(t *testing.T) {
	for _, input := range []string{
		"https://example.com/feed?tags=go,ai",
		"https://example.com/topics/go,ai/feed",
	} {
		cfg := &Config{FeedURLs: input + ", https://other.example/feed\n" + input}
		want := []string{input, "https://other.example/feed"}
		if got := cfg.feedURLList(); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %q; want %q", got, want)
		}
	}
}

func TestValidateFeedURLWithCommaSeparatedTopics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("tags") != "go,ai" {
			t.Errorf("feed topics changed: %q", r.URL.RawQuery)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`<rss version="2.0"><channel><title>Topics</title>` +
			`<link>https://example.com</link><description>Topics</description></channel></rss>`))
	}))
	defer server.Close()
	if err := NewConnector().Validate(context.Background(), makeConfig(server.URL+"/feed?tags=go,ai", "")); err != nil {
		t.Fatal(err)
	}
}
