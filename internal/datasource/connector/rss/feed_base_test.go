package rss

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFeedArticleLinksUseRetrievalBase(t *testing.T) {
	for _, mode := range []string{
		"relative", "redirect", "xml-base", "unresolved-xml-base", "cross-origin", "guidless", "empty-link",
	} {
		t.Run(mode, func(t *testing.T) {
			var articleReads atomic.Int32
			var leakedAuth atomic.Bool
			article := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				articleReads.Add(1)
				if r.Header.Get("Authorization") != "" || r.Header.Get("X-Feed-Auth") != "" {
					leakedAuth.Store(true)
				}
				writeRetryArticle(w)
			})
			other := httptest.NewServer(article)
			defer other.Close()
			link := "../article"
			switch mode {
			case "cross-origin":
				link = strings.TrimPrefix(other.URL, "http:") + "/article"
			case "xml-base", "unresolved-xml-base":
				link = "article"
			case "empty-link":
				link = ""
			}
			feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/start":
					http.Redirect(w, r, "/catalog/posts/feed.xml", http.StatusFound)
				case "/catalog/posts/feed.xml":
					if r.Header.Get("X-Feed-Auth") != "feed-only" {
						t.Error("feed request lost its configured authentication header")
					}
					w.Header().Set("Content-Type", "application/atom+xml")
					base, id, itemLink := "", "<id>urn:article</id>", ""
					if mode == "unresolved-xml-base" {
						// gofeed currently loses this inherited base after parsing
						// the author. Never substitute the document base for it.
						base = fmt.Sprintf(` xml:base="http://%s/explicit/"`, r.Host)
					}
					if mode == "guidless" {
						// Preserve the identity of existing entries parsed without an ID.
						id = ""
					}
					if link != "" {
						itemLink = fmt.Sprintf(`<link href="%s"/>`, link)
						if mode == "xml-base" {
							itemLink = fmt.Sprintf(`<link xml:base="http://%s/explicit/" href="%s"/>`, r.Host, link)
						}
					}
					_, _ = fmt.Fprintf(w, `<feed xmlns="http://www.w3.org/2005/Atom"%s>
<title>Feed</title><id>urn:feed</id><updated>2026-11-21T00:00:00Z</updated>
<author><name>Fixture author</name></author><link rel="alternate" href="http://%s/unrelated/"/>
<entry>%s<title>Article</title><updated>2026-11-21T00:00:00Z</updated>%s
<summary>Feed summary</summary></entry></feed>`, base, r.Host, id, itemLink)
				case "/catalog/article", "/explicit/article":
					article.ServeHTTP(w, r)
				default:
					t.Errorf("unexpected request path %q", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer feed.Close()
			feedURL := feed.URL + "/catalog/posts/feed.xml"
			if mode == "redirect" {
				feedURL = feed.URL + "/start"
			}
			cfg := makeConfig(feedURL, "X-Feed-Auth: feed-only\nAuthorization: Bearer fixture-token")
			connector := NewConnector()
			items, cursor, err := connector.FetchIncremental(context.Background(), cfg, nil)
			require.NoError(t, err)
			require.Len(t, items, 1)
			id := "urn:article"
			if mode == "guidless" {
				id = link
			}
			require.Equal(t, itemExternalID(feedURL, id), items[0].ExternalID)
			require.Equal(t, feedURL, items[0].SourceResourceID)
			if mode == "empty-link" || mode == "unresolved-xml-base" {
				require.Equal(t, "Feed summary", string(items[0].Content))
				require.Zero(t, articleReads.Load())
			} else {
				require.Contains(t, string(items[0].Content), "reasonably long article")
				require.EqualValues(t, 1, articleReads.Load())
				expectedURL := feed.URL + "/catalog/article"
				switch mode {
				case "xml-base":
					expectedURL = feed.URL + "/explicit/article"
				case "cross-origin":
					expectedURL = other.URL + "/article"
				}
				require.Equal(t, expectedURL, items[0].URL)
			}
			require.False(t, leakedAuth.Load(), "article requests must not carry feed credentials")
			reads := articleReads.Load()
			items, _, err = connector.FetchIncremental(context.Background(), cfg, cursor)
			require.NoError(t, err)
			require.Empty(t, items, "unchanged entries must retain their original cursor identity")
			require.Equal(t, reads, articleReads.Load(), "unchanged entries should not refetch articles")
		})
	}
}
