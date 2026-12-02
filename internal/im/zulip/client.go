// Package zulip implements Zulip's native outgoing webhooks and REST bot API.
// Protocol references: https://zulip.com/api/outgoing-webhook-payload,
// https://zulip.com/api/send-message and https://zulip.com/api/update-message.
package zulip

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/im"
	"github.com/Tencent/WeKnora/internal/utils"
)

// Client sends only to the configured Zulip server, never a callback-supplied URL.
type Client struct {
	baseURL string
	email   string
	apiKey  string
	http    *http.Client
}

// NewClient validates an organization base URL and bot credentials.
func NewClient(siteURL, email, apiKey string) (*Client, error) {
	siteURL = strings.TrimRight(strings.TrimSpace(siteURL), "/")
	u, err := url.Parse(siteURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("zulip site_url must be an HTTP(S) base URL without credentials, query or fragment")
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	siteURL = u.String()
	if err := utils.ValidateURLForSSRF(siteURL); err != nil {
		return nil, fmt.Errorf("zulip site_url: %w (allow private deployments through SSRF_WHITELIST)", err)
	}
	email, apiKey = strings.TrimSpace(email), strings.TrimSpace(apiKey)
	if email == "" || apiKey == "" {
		return nil, fmt.Errorf("zulip bot_email and api_key are required")
	}
	client := utils.NewSSRFSafeHTTPClient(utils.SSRFSafeHTTPClientConfig{Timeout: 60 * time.Second})
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{baseURL: siteURL + "/api/v1", email: email, apiKey: apiKey, http: client}, nil
}

func (c *Client) namespace() string {
	sum := sha256.Sum256([]byte(c.baseURL + "\x00" + strings.ToLower(c.email)))
	return fmt.Sprintf("%x", sum[:16])
}

func (c *Client) request(ctx context.Context, method, path string, form url.Values) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.SetBasicAuth(c.email, c.apiKey)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("zulip request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := im.ReadIMResponse(response.Body)
	if err != nil {
		return 0, fmt.Errorf("read zulip response: %w", err)
	}
	// Do not include upstream bodies: they can echo content or credentials.
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return 0, fmt.Errorf("zulip API returned HTTP %d", response.StatusCode)
	}
	var result struct {
		Result string `json:"result"`
		ID     int64  `json:"id"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return 0, fmt.Errorf("decode zulip response: %w", err)
	}
	if result.Result != "success" {
		return 0, fmt.Errorf("zulip API did not report success")
	}
	return result.ID, nil
}

func (c *Client) send(ctx context.Context, incoming *im.IncomingMessage, content string) (string, error) {
	form := url.Values{"content": {content}}
	if incoming.ChatType == im.ChatTypeGroup {
		streamID, err := strconv.ParseInt(incoming.Extra["stream_id"], 10, 64)
		if err != nil || streamID <= 0 {
			return "", fmt.Errorf("zulip reply requires a valid channel ID")
		}
		form.Set("type", "stream")
		form.Set("to", strconv.FormatInt(streamID, 10))
		form.Set("topic", incoming.Extra["topic"])
	} else {
		var recipients []int64
		err := json.Unmarshal([]byte(incoming.Extra["recipients"]), &recipients)
		if err != nil || len(recipients) == 0 {
			return "", fmt.Errorf("zulip reply requires direct-message recipients")
		}
		for _, id := range recipients {
			if id <= 0 {
				return "", fmt.Errorf("zulip reply has an invalid recipient")
			}
		}
		form.Set("type", "direct")
		form.Set("to", incoming.Extra["recipients"])
	}
	id, err := c.request(ctx, http.MethodPost, "/messages", form)
	if err != nil {
		return "", err
	}
	if id <= 0 {
		return "", fmt.Errorf("zulip send returned no message ID")
	}
	return strconv.FormatInt(id, 10), nil
}

func (c *Client) edit(ctx context.Context, id, content string) error {
	messageID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || messageID <= 0 {
		return fmt.Errorf("invalid zulip stream message ID")
	}
	_, err = c.request(ctx, http.MethodPatch, "/messages/"+strconv.FormatInt(messageID, 10),
		url.Values{"content": {content}})
	return err
}
