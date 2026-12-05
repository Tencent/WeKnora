package wecomdrive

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

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/utils"
)

const apiURL = "https://qyapi.weixin.qq.com"

type client struct {
	cfg         config
	http, files *http.Client
	token       string
	expires     time.Time
}

func newClient(cfg config) *client {
	c := &client{
		cfg:   cfg,
		http:  datasource.NewConnectorHTTPClient(30 * time.Second),
		files: datasource.NewConnectorHTTPClient(120 * time.Second),
	}
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	redirect := c.files.CheckRedirect
	c.files.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		req.Header.Del("Referer")
		// The signed cookie belongs only to the original download origin.
		if len(via) > 0 && (req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host) {
			req.Header.Del("Cookie")
		}
		return redirect(req, via)
	}
	return c
}

func (c *client) close() {
	c.http.CloseIdleConnections()
	c.files.CloseIdleConnections()
}

type apiError struct{ code int }

func (e *apiError) Error() string { return fmt.Sprintf("WeCom Drive API error %d", e.code) }
func (e *apiError) Unwrap() error {
	switch e.code {
	case 40001, 40013, 40014, 40091, 42001:
		return datasource.ErrInvalidCredentials
	default:
		return datasource.ErrFetchFailed
	}
}

func (c *client) request(ctx context.Context, method, target string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%w: invalid WeCom request", datasource.ErrFetchFailed)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// url.Error includes the access token or application secret.
		return nil, fmt.Errorf("%w: WeCom request failed", datasource.ErrFetchFailed)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: WeCom HTTP %d", datasource.ErrFetchFailed, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (16<<20)+1))
	if err != nil || len(data) > 16<<20 {
		return nil, fmt.Errorf("%w: invalid WeCom response", datasource.ErrFetchFailed)
	}
	var result struct {
		Code *int `json:"errcode"`
	}
	if json.Unmarshal(data, &result) != nil || result.Code == nil {
		return nil, fmt.Errorf("%w: invalid WeCom response", datasource.ErrFetchFailed)
	}
	if *result.Code != 0 {
		return nil, &apiError{*result.Code}
	}
	return data, nil
}

func (c *client) accessToken(ctx context.Context) (string, error) {
	if c.token != "" && (c.expires.IsZero() || time.Now().Before(c.expires)) {
		return c.token, nil
	}
	q := url.Values{"corpid": {c.cfg.corpID}, "corpsecret": {c.cfg.secret}}
	data, err := c.request(ctx, http.MethodGet, apiURL+"/cgi-bin/gettoken?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	var result struct {
		Token   string `json:"access_token"`
		Expires int64  `json:"expires_in"`
	}
	if json.Unmarshal(data, &result) != nil || result.Token == "" || result.Expires <= 0 {
		return "", fmt.Errorf("%w: invalid WeCom credential response", datasource.ErrInvalidCredentials)
	}
	c.token, c.expires = result.Token, time.Now().Add(time.Duration(result.Expires)*time.Second*9/10)
	return c.token, nil
}

func (c *client) call(ctx context.Context, operation string, input, output interface{}) error {
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 2; attempt++ {
		token, err := c.accessToken(ctx)
		if err != nil {
			return err
		}
		target := apiURL + "/cgi-bin/wedrive/" + operation + "?" + url.Values{"access_token": {token}}.Encode()
		data, err := c.request(ctx, http.MethodPost, target, body)
		if e, ok := err.(*apiError); ok && (e.code == 40014 || e.code == 42001) && attempt == 0 {
			c.token = ""
			continue
		}
		if err != nil {
			return err
		}
		if json.Unmarshal(data, output) != nil {
			return fmt.Errorf("%w: invalid WeCom %s response", datasource.ErrFetchFailed, operation)
		}
		return nil
	}
	return datasource.ErrInvalidCredentials
}

type fileInfo struct {
	ID       string `json:"fileid"`
	Name     string `json:"file_name"`
	Space    string `json:"spaceid"`
	Parent   string `json:"fatherid"`
	Size     int64  `json:"file_size"`
	Created  int64  `json:"ctime"`
	Modified int64  `json:"mtime"`
	Type     int    `json:"file_type"`
	Status   int    `json:"file_status"`
	SHA      string `json:"sha"`
}

func (c *client) spaceName(ctx context.Context) (string, error) {
	var result struct {
		Space struct {
			ID   string `json:"spaceid"`
			Name string `json:"space_name"`
		} `json:"space_info"`
	}
	err := c.call(ctx, "new_space_info", map[string]string{"spaceid": c.cfg.spaceID}, &result)
	if err != nil {
		return "", err
	}
	if result.Space.ID != c.cfg.spaceID || result.Space.Name == "" {
		return "", fmt.Errorf("%w: invalid WeCom space response", datasource.ErrFetchFailed)
	}
	return result.Space.Name, nil
}

func (c *client) list(ctx context.Context, parent string) ([]fileInfo, error) {
	var files []fileInfo
	for start, pages := uint32(0), 0; ; pages++ {
		if pages >= 10000 {
			return nil, fmt.Errorf("%w: WeCom listing limit exceeded", datasource.ErrFetchFailed)
		}
		var result struct {
			More  *bool  `json:"has_more"`
			Next  uint32 `json:"next_start"`
			Files *struct {
				Items []fileInfo `json:"item"`
			} `json:"file_list"`
		}
		err := c.call(ctx, "file_list", map[string]interface{}{
			"spaceid": c.cfg.spaceID, "fatherid": parent,
			"sort_type": 1, "start": start, "limit": 1000,
		}, &result)
		if err != nil {
			return nil, err
		}
		if result.Files == nil || result.More == nil {
			return nil, fmt.Errorf("%w: missing WeCom file list", datasource.ErrFetchFailed)
		}
		for _, f := range result.Files.Items {
			if !validID(f.ID) || f.Space != c.cfg.spaceID || f.Parent != parent || !validName(f.Name) ||
				f.Size < 0 || (f.Status != 1 && f.Status != 2) {
				return nil, fmt.Errorf("%w: invalid WeCom file entry", datasource.ErrFetchFailed)
			}
			files = append(files, f)
		}
		if !*result.More {
			return files, nil
		}
		if result.Next <= start {
			return nil, fmt.Errorf("%w: non-advancing WeCom pagination", datasource.ErrFetchFailed)
		}
		start = result.Next
	}
}

func (c *client) download(ctx context.Context, f fileInfo) ([]byte, error) {
	limit := utils.GetMaxFileSize()
	if f.Size > limit {
		return nil, fmt.Errorf("%w: WeCom file exceeds MAX_FILE_SIZE_MB", datasource.ErrFetchFailed)
	}
	var result struct {
		URL         string `json:"download_url"`
		CookieName  string `json:"cookie_name"`
		CookieValue string `json:"cookie_value"`
	}
	if err := c.call(ctx, "file_download", map[string]string{"fileid": f.ID}, &result); err != nil {
		return nil, err
	}
	u, err := url.Parse(result.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("%w: invalid WeCom download URL", datasource.ErrFetchFailed)
	}
	if err := utils.ValidateURLForSSRF(result.URL); err != nil {
		return nil, fmt.Errorf("%w: WeCom download blocked by SSRF policy", datasource.ErrFetchFailed)
	}
	cookie := &http.Cookie{Name: result.CookieName, Value: result.CookieValue}
	if cookie.Valid() != nil || cookie.Name == "" {
		return nil, fmt.Errorf("%w: invalid WeCom download cookie", datasource.ErrFetchFailed)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, result.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid WeCom download request", datasource.ErrFetchFailed)
	}
	req.AddCookie(cookie)
	resp, err := c.files.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: WeCom file download failed", datasource.ErrFetchFailed)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%w: WeCom download HTTP %d", datasource.ErrFetchFailed, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit || len(data) == 0 || int64(len(data)) != f.Size {
		return nil, fmt.Errorf("%w: incomplete or oversized WeCom download", datasource.ErrFetchFailed)
	}
	return data, nil
}

func validName(s string) bool {
	return strings.TrimSpace(s) != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\\x00\r\n")
}
