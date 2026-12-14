package wecomdrive

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/utils"
)

const (
	apiHost                     = "https://qyapi.weixin.qq.com"
	authPath                    = "/cgi-bin/aibot/cli/get_cli_config"
	tokenExpired       apiError = 853004
	defaultPollTimeout          = 120 * time.Second
	minPollDelay                = 500 * time.Millisecond
)

// Never propagate remote messages or payloads: they can contain credentials
// or document content and connector errors are persisted in sync logs.
type apiError int64

func (e apiError) Error() string { return fmt.Sprintf("WeCom API error %d", int64(e)) }

var errNetwork = errors.New("WeCom network request failed")

type client struct {
	http             *http.Client
	botID, secret    string
	maxResponseBytes int64
	mu               sync.Mutex
	token            string
}

func newClient(botID, secret string) *client {
	h := datasource.NewConnectorHTTPClient(120 * time.Second)
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client{
		http: h, botID: botID, secret: secret,
		// Allow a base64-encoded file and the nested JSON envelopes.
		maxResponseBytes: (utils.GetMaxFileSize()+2)/3*4 + (1 << 20),
	}
}

func (c *client) authenticate(ctx context.Context) error {
	_, err := c.bearer(ctx, "")
	return err
}

// Match WecomTeam/wecom-cli's auth/bootstrap.rs. Only the signature is sent,
// and concurrent callers refresh a rejected token at most once.
func (c *client) bearer(ctx context.Context, rejected string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.token != rejected {
		return c.token, nil
	}
	now := time.Now()
	var random [4]byte
	rand.Read(random[:])
	nonce := fmt.Sprintf("cli_%d_%x", now.UnixMilli(), random)
	signature := sha256.Sum256([]byte(fmt.Sprintf("%s%s%d%s", c.secret, c.botID, now.Unix(), nonce)))
	resp, err := c.post(ctx, authPath, "", "", map[string]any{
		"bot_id": c.botID, "time": now.Unix(), "nonce": nonce,
		"signature": fmt.Sprintf("%x", signature), "bind_source": 1,
	})
	if err != nil {
		return "", fmt.Errorf("WeCom bot authentication: %w", err)
	}
	if resp.Token == "" {
		return "", errors.New("WeCom bot authentication returned no token")
	}
	c.token = resp.Token
	return c.token, nil
}

type envelope struct {
	ErrCode apiError `json:"errcode"`
	Token   string   `json:"token"`
	Results string   `json:"results_json"`
}

func (c *client) post(ctx context.Context, path, token, taskID string, body any) (*envelope, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, errors.New("invalid WeCom request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiHost+path, bytes.NewReader(payload))
	if err != nil {
		return nil, errors.New("invalid WeCom endpoint")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WeKnora-WeComDrive/1.0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if taskID != "" {
		req.Header.Set("X-Long-Poll-TaskId", taskID)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errNetwork
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("WeCom HTTP status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, c.maxResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errNetwork
	}
	if int64(len(raw)) > c.maxResponseBytes {
		return nil, errors.New("WeCom response exceeds size limit")
	}
	var result envelope
	if json.Unmarshal(raw, &result) != nil {
		return nil, errors.New("invalid WeCom response")
	}
	if result.ErrCode != 0 {
		return nil, result.ErrCode
	}
	return &result, nil
}

type apiStatus struct {
	ErrCode apiError `json:"errcode"`
	Error   struct {
		Code apiError `json:"code"`
	} `json:"error"`
}

func (s apiStatus) check() error {
	if s.ErrCode != 0 {
		return s.ErrCode
	}
	if s.Error.Code != 0 {
		return s.Error.Code
	}
	return nil
}

type gatewayResult struct {
	apiStatus
	Result   string `json:"result"`
	TaskID   string `json:"taskid"`
	PollMode int    `json:"poll_mode"`
	Poll     *struct {
		Done     bool    `json:"done"`
		Timeout  *uint32 `json:"task_timeout"`
		Interval uint32  `json:"polling_interval_ms"`
	} `json:"long_task_poll"`
}

func (c *client) gateway(
	ctx context.Context, path, token, taskID string, body map[string]string,
) (*gatewayResult, error) {
	resp, err := c.post(ctx, "/cli"+path, token, taskID, body)
	if err != nil {
		return nil, err
	}
	var data gatewayResult
	if json.Unmarshal([]byte(resp.Results), &data) != nil {
		return nil, errors.New("invalid WeCom results_json")
	}
	return &data, data.check()
}

func (c *client) call(ctx context.Context, path string, params any, output any) error {
	payload, err := json.Marshal(params)
	if err != nil {
		return errors.New("invalid WeCom parameters")
	}
	var rejected string
	for {
		token, err := c.bearer(ctx, rejected)
		if err != nil {
			return err
		}
		data, err := c.gateway(ctx, path, token, "", map[string]string{"payload": string(payload)})
		if err == nil && data.TaskID != "" {
			data, err = c.poll(ctx, path, token, data)
		}
		// The gateway and the service can each return an independent error.
		var raw []byte
		if err == nil {
			raw = []byte(data.Result)
			var status *apiStatus
			if json.Unmarshal(raw, &status) != nil || status == nil {
				return errors.New("invalid WeCom result")
			}
			err = status.check()
		}
		if err == tokenExpired && rejected == "" {
			rejected = token
			continue
		}
		if err != nil {
			return fmt.Errorf("WeCom %s: %w", path, err)
		}
		if json.Unmarshal(raw, output) != nil {
			return fmt.Errorf("unexpected WeCom %s response format", path)
		}
		return nil
	}
}

// The CLI polls immediately, then follows long_task_poll. Both modes send
// their bodies directly, without the usual JSON-string payload wrapper.
func (c *client) poll(ctx context.Context, path, token string, task *gatewayResult) (*gatewayResult, error) {
	body := map[string]string{}
	var headerID string
	switch task.PollMode {
	case 0:
		path = "/task/query"
		id, _ := json.Marshal(map[string]string{"taskid": task.TaskID})
		body["method"], body["payload"] = "PollClawLongTask", string(id)
	case 1:
		headerID = task.TaskID
	default:
		return nil, errors.New("unsupported WeCom polling mode")
	}

	start := time.Now()
	first, failures := true, 0
	for {
		data, err := c.gateway(ctx, path, token, headerID, body)
		var delay time.Duration
		switch {
		case err == errNetwork && failures < 3:
			failures++
			delay = minPollDelay << failures
		case err != nil:
			return nil, err
		case data.Poll == nil:
			return nil, errors.New("missing WeCom long_task_poll")
		case data.Poll.Done:
			return data, nil
		default:
			failures = 0
			if first {
				// WeCom sets the task timeout on the first incomplete poll.
				// Keep the caller's deadline even when a large export needs longer.
				timeout := defaultPollTimeout
				if data.Poll.Timeout != nil {
					timeout = time.Duration(*data.Poll.Timeout) * time.Second
				}
				var stop context.CancelFunc
				ctx, stop = context.WithDeadline(ctx, start.Add(timeout))
				defer stop()
				first = false
			}
			delay = max(minPollDelay, time.Duration(data.Poll.Interval)*time.Millisecond)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}
