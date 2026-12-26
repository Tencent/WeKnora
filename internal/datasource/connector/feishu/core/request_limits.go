package core

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultFeishuRequestsPerMinute  = 80
	defaultFeishuRateLimitWait      = 10 * time.Second
	defaultFeishuMaxCooldown        = 5 * time.Minute
	defaultFeishuExportMaxPolls     = 30
	defaultFeishuExportPollInterval = 2 * time.Second
)

// Feishu defines this code in its API protocol. Derive the prefilter from the
// same value used for the decoded response so the two checks cannot drift.
const feishuRateLimitCode = 99991400

var feishuRateLimitCodeBytes = []byte(strconv.Itoa(feishuRateLimitCode))

// Export APIs each allow 100 requests/minute. Reserve headroom and pace requests
// without bursts. Wiki listing has its own budget; other APIs have separate
// reactive cooldowns by API path template. The registry spans clients, data
// sources and task retries in this process. Different App IDs and API hosts
// have independent budgets.
var feishuRequestGates sync.Map

type feishuRequestGateKey struct {
	baseURL string
	appID   string
	api     string
}

type feishuRequestGate struct {
	api          string
	mu           sync.Mutex
	interval     time.Duration
	nextRequest  time.Time
	blockedUntil time.Time
}

func feishuRequestInterval() time.Duration {
	rpm, err := strconv.Atoi(strings.TrimSpace(os.Getenv("FEISHU_API_REQUESTS_PER_MINUTE")))
	if err != nil || rpm <= 0 || int64(rpm) > int64(time.Minute) {
		rpm = defaultFeishuRequestsPerMinute
	}
	return time.Minute / time.Duration(rpm)
}

func feishuRequestAPI(method, path string) (string, bool) {
	path, _, _ = strings.Cut(path, "?")
	path = strings.TrimRight(path, "/")
	if method == http.MethodPost && path == "/open-apis/drive/v1/export_tasks" {
		return "export-create", true
	}
	if method == http.MethodGet && strings.HasPrefix(path, "/open-apis/drive/v1/export_tasks/") {
		if strings.HasPrefix(path, "/open-apis/drive/v1/export_tasks/file/") && strings.HasSuffix(path, "/download") {
			return "export-download", true
		}
		return "export-status", true
	}
	if method == http.MethodGet &&
		strings.HasPrefix(path, "/open-apis/wiki/v2/spaces/") && strings.HasSuffix(path, "/nodes") {
		return "wiki-node-list", true
	}
	// get_node is called once per user-pasted document link (link entry) and by
	// deletion confirmation; pace it with the same shared budget as the node
	// listing instead of only reacting to a 429.
	if method == http.MethodGet && path == "/open-apis/wiki/v2/spaces/get_node" {
		return "wiki-get-node", true
	}
	// Normalize the connector's remaining API paths without retaining document
	// tokens, sheet ranges or query parameters. Methods have independent quotas.
	parts := strings.Split(path, "/")
	for _, template := range []string{
		"/open-apis/drive/v1/files/:token/download",
		"/open-apis/drive/v1/medias/:token/download",
		"/open-apis/drive/explorer/v2/folder/:token/meta",
		"/open-apis/docx/v1/documents/:token/raw_content",
		"/open-apis/docx/v1/documents/:token/blocks",
		"/open-apis/sheets/v2/spreadsheets/:token/values/:range",
		"/open-apis/bitable/v1/apps/:token/tables/:table/fields",
		"/open-apis/bitable/v1/apps/:token/tables/:table/records/search",
		"/open-apis/wiki/v2/spaces/get_node",
	} {
		pattern := strings.Split(template, "/")
		if len(parts) != len(pattern) {
			continue
		}
		match := true
		for i, segment := range pattern {
			if !strings.HasPrefix(segment, ":") && segment != parts[i] {
				match = false
				break
			}
		}
		if match {
			return method + " " + template, false
		}
	}
	// Unknown endpoints share only their service/version/resource prefix, never
	// a process-wide "other" gate or a gate per document token.
	parts = strings.Split(strings.Trim(path, "/"), "/")
	return method + " /" + strings.Join(parts[:min(4, len(parts))], "/"), false
}

func feishuConfiguredDuration(name string, fallback time.Duration) time.Duration {
	configured, err := time.ParseDuration(strings.TrimSpace(os.Getenv(name)))
	if err == nil && configured > 0 {
		return configured
	}
	return fallback
}

func feishuExportMaxPolls() int {
	configured, err := strconv.Atoi(strings.TrimSpace(os.Getenv("FEISHU_EXPORT_MAX_POLLS")))
	if err == nil && configured > 0 {
		return configured
	}
	return defaultFeishuExportMaxPolls
}

func (c *Client) requestGate(method, path string) *feishuRequestGate {
	api, paced := feishuRequestAPI(method, path)
	key := feishuRequestGateKey{strings.TrimRight(c.baseURL, "/"), c.appID, api}
	if existing, ok := feishuRequestGates.Load(key); ok {
		return existing.(*feishuRequestGate)
	}
	gate := &feishuRequestGate{api: api}
	if paced {
		gate.interval = feishuRequestInterval()
	}
	actual, _ := feishuRequestGates.LoadOrStore(key, gate)
	return actual.(*feishuRequestGate)
}

// wait reserves the next free slot before sleeping, so callers are granted in
// arrival order instead of racing for each slot after a shared wake-up. A
// cooldown imposed while sleeping invalidates the reservation; the caller waits
// it out and reserves again. Cancelled reservations are not reused, which only
// errs towards sending fewer requests.
func (g *feishuRequestGate) wait(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		g.mu.Lock()
		now := time.Now()
		if blocked := g.blockedUntil.Sub(now); blocked > 0 {
			g.mu.Unlock()
			if err := sleepCtx(ctx, blocked); err != nil {
				return err
			}
			continue
		}
		slot := now
		if g.nextRequest.After(slot) {
			slot = g.nextRequest
		}
		g.nextRequest = slot.Add(g.interval)
		g.mu.Unlock()
		if err := sleepCtx(ctx, slot.Sub(now)); err != nil {
			return err
		}
		g.mu.Lock()
		blocked := g.blockedUntil.After(time.Now())
		g.mu.Unlock()
		if !blocked {
			return nil
		}
	}
}

// Even an exhausted retry delays the next document, rather than letting a long
// sync continue hammering an API which has already rejected this application.
func (g *feishuRequestGate) cooldown(wait time.Duration) {
	wait = min(wait, feishuConfiguredDuration("FEISHU_RATE_LIMIT_MAX_WAIT", defaultFeishuMaxCooldown))
	g.mu.Lock()
	defer g.mu.Unlock()
	until := time.Now().Add(wait)
	if until.After(g.blockedUntil) {
		g.blockedUntil = until
	}
}

func isFeishuRateLimited(status int, body []byte) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	if status != http.StatusBadRequest && status != http.StatusOK {
		return false
	}
	// Successful block/record responses can be large. Only JSON-decode the
	// envelope when it could contain the legacy rate-limit code.
	if !bytes.Contains(body, feishuRateLimitCodeBytes) {
		return false
	}
	var response struct {
		Code int `json:"code"`
	}
	return json.Unmarshal(body, &response) == nil && response.Code == feishuRateLimitCode
}

func feishuRateLimitWait(headers http.Header, now time.Time) time.Duration {
	var wait time.Duration
	valid := false
	for _, name := range []string{"x-ogw-ratelimit-reset", "Retry-After"} {
		value := strings.TrimSpace(headers.Get(name))
		if value == "" {
			continue
		}
		seconds, err := strconv.ParseFloat(value, 64)
		if err != nil && name == "Retry-After" {
			if date, dateErr := http.ParseTime(value); dateErr == nil {
				seconds, err = date.Sub(now).Seconds(), nil
			}
		}
		if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) ||
			seconds >= float64(math.MaxInt64)/float64(time.Second) {
			continue
		}
		valid = true
		candidate := 100 * time.Millisecond
		if seconds > 0 {
			candidate = time.Duration(seconds * float64(time.Second))
		}
		if candidate > wait {
			wait = candidate
		}
	}
	if !valid {
		wait = feishuConfiguredDuration("FEISHU_RATE_LIMIT_RETRY_WAIT", defaultFeishuRateLimitWait)
	}
	return min(wait, feishuConfiguredDuration("FEISHU_RATE_LIMIT_MAX_WAIT", defaultFeishuMaxCooldown))
}
