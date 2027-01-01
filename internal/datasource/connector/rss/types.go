// Package rss implements the RSS/Atom data source connector for WeKnora.
//
// It syncs articles from one or more RSS/Atom/JSON feeds into a WeKnora
// knowledge base. Each configured feed URL is treated as a selectable
// resource; each feed item becomes a knowledge entry whose body is the
// article's full text rendered as Markdown.
//
// Capabilities:
//   - Private feeds: optional custom HTTP headers (e.g. "Authorization: Bearer …")
//     are attached only to feed fetches, never to third-party article pages.
//   - Full text: when an item exposes a link, the article page is fetched and
//     run through a readability extractor; the cleaned HTML is converted to
//     Markdown. Feed-provided content (content:encoded / description) is used
//     as a fallback.
//   - Incremental: feed-level signals skip full-text article fetches when a feed
//     entry is unchanged; item fingerprints detect title, link and body changes.
//     Article-only edits without feed updates may be missed until the feed entry changes.
//     Deletions are NOT synced — feeds routinely drop old items.
//
// All outbound requests go through the SSRF-safe HTTP client so a malicious
// feed cannot redirect WeKnora to internal services.
package rss

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mmcdole/gofeed"
)

// Config holds RSS-specific configuration.
//
// FeedURLs are stored in DataSourceConfig.Settings (non-secret, editable in
// the UI without replacing credentials). AuthHeaders live in Credentials
// because they may carry secrets that must be encrypted at rest. Credentials
// may still carry feed_urls for backward compatibility with older rows.
type Config struct {
	// FeedURLs is a newline- or comma-separated list of feed URLs.
	FeedURLs string `json:"feed_urls"`

	// AuthHeaders is an optional newline-separated list of custom request
	// headers in "Name: Value" form, applied only to feed fetches.
	AuthHeaders string `json:"auth_headers,omitempty"`
}

// parseConfig extracts and validates RSS configuration.
func parseConfig(config *types.DataSourceConfig) (*Config, error) {
	if config == nil {
		return nil, fmt.Errorf("%w: config is nil", datasource.ErrInvalidConfig)
	}
	credBytes, err := json.Marshal(config.Credentials)
	if err != nil {
		return nil, fmt.Errorf("marshal credentials: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(credBytes, &cfg); err != nil {
		return nil, fmt.Errorf("parse rss credentials: %w", err)
	}
	if urls := feedURLsFromSettings(config.Settings); urls != "" {
		cfg.FeedURLs = urls
	}
	if len(cfg.feedURLList()) == 0 {
		return nil, fmt.Errorf("%w: feed_urls is required", datasource.ErrInvalidCredentials)
	}
	return &cfg, nil
}

func feedURLsFromSettings(settings map[string]interface{}) string {
	if len(settings) == 0 {
		return ""
	}
	raw, ok := settings["feed_urls"]
	if !ok {
		return ""
	}
	s, ok := raw.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

// CanReuseHeaders checks the destinations before validating or saving an
// edited source. Older rows can still store feed_urls with the headers.
func CanReuseHeaders(stored, edited *types.DataSourceConfig) bool {
	before, err := parseConfig(stored)
	if err != nil {
		return false
	}
	after, err := parseConfig(edited)
	return err == nil && before.allowsOrigins(after.feedURLList())
}

func (c *Config) allowsOrigins(feeds []string) bool {
	origin := func(raw string) string {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return ""
		}
		host := strings.ToLower(u.Host)
		if u.Scheme == "https" {
			host = strings.TrimSuffix(host, ":443")
		} else {
			host = strings.TrimSuffix(host, ":80")
		}
		return u.Scheme + "://" + host
	}
	allowed := map[string]bool{}
	for _, raw := range c.feedURLList() {
		if key := origin(raw); key != "" {
			allowed[key] = true
		}
	}
	for _, raw := range feeds {
		if !allowed[origin(raw)] {
			return false
		}
	}
	return true
}

// feedURLList splits FeedURLs on newlines and commas, trims, dedupes (order
// preserved), and drops blanks.
func (c *Config) feedURLList() []string {
	if c == nil {
		return nil
	}
	raw := strings.FieldsFunc(c.FeedURLs, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ','
	})
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, u := range raw {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	return out
}

// parseHeaders turns the newline-separated "Name: Value" AuthHeaders blob into
// a map. Header names are case-insensitive, and the last value wins.
// Lines without a colon, or with an empty name, are skipped.
func (c *Config) parseHeaders() map[string]string {
	if c == nil || strings.TrimSpace(c.AuthHeaders) == "" {
		return nil
	}
	headers := make(map[string]string)
	for _, line := range strings.Split(c.AuthHeaders, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		idx := strings.Index(line, ":")
		if idx <= 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		value := strings.TrimSpace(line[idx+1:])
		if name == "" {
			continue
		}
		headers[http.CanonicalHeaderKey(name)] = value
	}
	if len(headers) == 0 {
		return nil
	}
	return headers
}

// rssCursor stores incremental sync state.
//
// FeedItems maps feedURL → itemID → fingerprint, where fingerprint is a
// "i:<sha256-prefix>" hash of the resolved title, link and Markdown body.
// Legacy "h:" body-only fingerprints are upgraded in place when the body is
// unchanged; only a changed body is re-ingested.
// FeedSignals maps feedURL → itemID → feed-only signal used to skip full-text
// article fetches when the feed entry itself has not changed.
type rssCursor struct {
	LastSyncTime time.Time                    `json:"last_sync_time"`
	FeedItems    map[string]map[string]string `json:"feed_items,omitempty"`
	FeedSignals  map[string]map[string]string `json:"feed_signals,omitempty"`
}

const itemFingerprintPrefix = "i:"

// isLegacyFingerprint reports a body-only "h:" cursor entry written before
// item fingerprints existed.
func isLegacyFingerprint(fp string) bool {
	return fp != "" && !strings.HasPrefix(fp, itemFingerprintPrefix)
}

// legacyContentFingerprint is the body-only fingerprint older cursors stored.
// It is kept only to recognise unchanged bodies when upgrading those cursors.
func legacyContentFingerprint(markdown string) string {
	sum := sha256.Sum256([]byte(markdown))
	return "h:" + hex.EncodeToString(sum[:])[:16]
}

// itemFingerprint includes the document identity without timestamps, so date-only
// feed changes still resolve articles without needlessly re-ingesting them.
func itemFingerprint(title, link, markdown string) string {
	// A string array cannot fail to marshal and preserves field boundaries.
	data, _ := json.Marshal([3]string{title, link, markdown})
	sum := sha256.Sum256(data)
	return itemFingerprintPrefix + hex.EncodeToString(sum[:])[:16]
}

// feedSignalFingerprint hashes feed-visible fields so incremental sync can skip
// article-page fetches when the entry has not changed in the feed.
func feedSignalFingerprint(item *gofeed.Item, feedContent string, jsonFeed bool) string {
	if item == nil {
		return ""
	}
	var b strings.Builder
	prefix := "s:"
	if jsonFeed {
		// Older JSON Feed signals do not distinguish plain text from HTML.
		prefix = "js:"
		b.WriteString(item.Custom["content_type"])
		b.WriteByte('\n')
	}
	b.WriteString(item.GUID)
	b.WriteByte('\n')
	b.WriteString(item.Link)
	b.WriteByte('\n')
	b.WriteString(item.Title)
	b.WriteByte('\n')
	if item.UpdatedParsed != nil && !item.UpdatedParsed.IsZero() {
		b.WriteString(item.UpdatedParsed.UTC().Format(time.RFC3339))
	}
	b.WriteByte('\n')
	if item.PublishedParsed != nil && !item.PublishedParsed.IsZero() {
		b.WriteString(item.PublishedParsed.UTC().Format(time.RFC3339))
	}
	b.WriteByte('\n')
	b.WriteString(feedContent)
	sum := sha256.Sum256([]byte(b.String()))
	return prefix + hex.EncodeToString(sum[:])[:16]
}

func copyFeedCursor(dst, prev *rssCursor, feedURL string) {
	if dst == nil || prev == nil {
		return
	}
	if src, ok := prev.FeedItems[feedURL]; ok && len(src) > 0 {
		dst.FeedItems[feedURL] = maps.Clone(src)
	}
	if prev.FeedSignals != nil {
		if src, ok := prev.FeedSignals[feedURL]; ok && len(src) > 0 {
			if dst.FeedSignals == nil {
				dst.FeedSignals = make(map[string]map[string]string)
			}
			dst.FeedSignals[feedURL] = maps.Clone(src)
		}
	}
}

// itemExternalID scopes an item ID to its feed so GUIDs cannot collide across feeds.
func itemExternalID(feedURL, itemID string) string {
	return feedURL + ":" + itemID
}

// firstNonEmpty returns the first non-empty trimmed string among the args.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// sanitizeFileName keeps feed titles on one line before applying shared limits.
func sanitizeFileName(name string) string {
	name = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(name)
	return datasource.SanitizeFileName(strings.TrimSpace(name))
}
