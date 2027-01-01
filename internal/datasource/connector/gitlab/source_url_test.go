package gitlab

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestSyncedFileHasDurableSourceURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "document body")
	}))
	defer server.Close()
	c := &Connector{
		client:        &client{baseURL: server.URL, http: server.Client(), rawLimit: 1024},
		canonicalBase: server.URL,
	}
	project := &project{ID: 1, Name: "docs", WebURL: "https://gitlab.test/group/docs"}
	for _, file := range []string{"README.md", "docs/100% #1?.md"} {
		item, err := c.item(context.Background(), project,
			"release/v1", file)
		if err != nil {
			t.Fatal(err)
		}
		if item.URL == "" {
			t.Fatal("ingestion cannot preserve source_url without the item URL")
		}
		u, err := url.Parse(item.URL)
		if err != nil {
			t.Fatal(err)
		}
		if u.Path != "/group/docs/-/blob/release/v1/"+file || u.RawQuery != "" || u.Fragment != "" {
			t.Fatalf("source URL changed the ref/path: %s", item.URL)
		}
		if item.Metadata["gitlab_url"] != item.URL {
			t.Fatal("source links disagree")
		}
		if string(item.Content) != "document body" {
			t.Fatal("document body changed")
		}
	}
}
