// Package sharepoint imports read-only SharePoint Online document libraries.
package sharepoint

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const graph = "https://graph.microsoft.com/v1.0"

var errFileChanged = errors.New("SharePoint file changed during download")

// Only a missing Graph resource may be isolated. A failed scope check in
// lookup also hides the resource, but must still abort the sync.
var errMissingResource = fmt.Errorf("%w: SharePoint resource unavailable", datasource.ErrResourceNotFound)

var (
	guid      = regexp.MustCompile("(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")
	host      = regexp.MustCompile("^[a-z0-9][a-z0-9-]*[.]sharepoint[.]com$")
	idPattern = regexp.MustCompile("^[A-Za-z0-9_!-]{1,256}$")
)

type client struct {
	http      *http.Client
	site      *url.URL
	authMu    sync.Mutex
	token     string
	refresh   func(context.Context) error
	backoffMu sync.Mutex
	resumeAt  time.Time
	scope     string
	drives    map[string]string
	filter    filter
}
type item struct {
	ID, Name, ETag, WebURL                     string
	Deleted, File, Folder, RemoteItem, Malware *struct{}
	Size                                       int64
	LastModifiedDateTime                       time.Time
	ParentReference                            struct{ ID, DriveID, Path string }
}
type page struct {
	Value []item
	Delta string `json:"@odata.deltaLink"`
	Next  string `json:"@odata.nextLink"`
}

// Only one worker rotates a rejected token. Token endpoint requests use a
// form and must never reacquire authMu while refresh holds it.
func (c *client) refreshRejected(ctx context.Context, rejected string) error {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if err := ctx.Err(); err != nil || c.token != rejected {
		return err
	}
	return c.refresh(ctx)
}

func (c *client) waitForQuota(ctx context.Context) error {
	for {
		c.backoffMu.Lock()
		delay := time.Until(c.resumeAt)
		c.backoffMu.Unlock()
		if delay <= 0 {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (c *client) request(ctx context.Context, target string, form url.Values, limit int64) ([]byte, error) {
	return c.requestBody(ctx, target, form, limit, false)
}

func (c *client) requestBody(ctx context.Context, target string, form url.Values, limit int64, content bool) ([]byte, error) {
	refreshed := false
	for attempt := 0; ; attempt++ {
		var token string
		if form == nil {
			c.authMu.Lock()
			token = c.token
			c.authMu.Unlock()
		}
		b, err := c.once(ctx, target, form, limit, token, content)
		if err == nil {
			return b, nil
		}
		if errors.Is(err, datasource.ErrInvalidCredentials) && form == nil && !refreshed {
			refreshed = true
			if err = c.refreshRejected(ctx, token); err != nil {
				return nil, err
			}
			// A single token renewal is independent of transport retries.
			attempt--
			continue
		}
		if attempt >= 2 {
			return nil, err
		}
		var retry *retryError
		if !errors.As(err, &retry) {
			return nil, err
		}
		delay := retry.delay
		if delay > 30*time.Second {
			return nil, err
		}
		if delay <= 0 {
			delay = time.Second << attempt
		}
		if errors.Is(err, datasource.ErrRateLimited) {
			c.backoffMu.Lock()
			if until := time.Now().Add(delay); until.After(c.resumeAt) {
				c.resumeAt = until
			}
			c.backoffMu.Unlock()
			continue
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

type retryError struct {
	error
	delay time.Duration
}

func (e *retryError) Unwrap() error { return e.error }

func retryDelay(s string) time.Duration {
	if n, e := strconv.ParseUint(s, 10, 32); e == nil {
		return time.Duration(n) * time.Second
	}
	if t, e := http.ParseTime(s); e == nil {
		return time.Until(t)
	}
	return 0
}

func (c *client) once(ctx context.Context, target string, form url.Values, limit int64, token string, content bool) ([]byte, error) {
	method := "GET"
	if form != nil {
		method = "POST"
	}
	signed := false
	for hops := 0; hops <= 3; hops++ {
		if err := c.waitForQuota(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, target, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, datasource.ErrInvalidConfig
		}
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else if !signed {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &retryError{datasource.ErrFetchFailed, 0}
		}
		if resp.StatusCode == 302 && content {
			_ = resp.Body.Close()
			link, e := resp.Location()
			if e != nil || link.Scheme != "https" || link.Host != c.site.Host || link.User != nil {
				return nil, errors.New("untrusted SharePoint download redirect")
			}
			target = link.String()
			signed = true
			continue
		}
		defer func() { _ = resp.Body.Close() }()
		switch resp.StatusCode {
		case 200:
		case 401:
			if form != nil {
				// Token endpoint rejected the client credentials.
				return nil, datasource.ErrInvalidCredentials
			}
			// Graph 401: an expired access token must trigger a refresh; any other
			// 401 means the app has no permission for this resource.
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			if strings.Contains(string(body), "InvalidAuthenticationToken") {
				return nil, datasource.ErrInvalidCredentials
			}
			return nil, fmt.Errorf("%w: check Sites.Selected and site read grant or delegated access",
				datasource.ErrPermissionDenied)
		case 403:
			return nil, fmt.Errorf("%w: SharePoint access denied", datasource.ErrPermissionDenied)
		case 410:
			return nil, errDeltaExpired
		case 404:
			return nil, errMissingResource
		case 429, 503:
			return nil, &retryError{datasource.ErrRateLimited, retryDelay(resp.Header.Get("Retry-After"))}
		case 500, 502, 504:
			return nil, &retryError{datasource.ErrFetchFailed, 0}
		default:
			return nil, fmt.Errorf("%w: SharePoint HTTP %d", datasource.ErrFetchFailed, resp.StatusCode)
		}
		if resp.ContentLength > limit {
			if content {
				return nil, errFileChanged
			}
			return nil, errors.New("SharePoint response too large")
		}
		if content {
			// Size was validated before scheduling. Read one extra byte to
			// detect changed files without growing the buffer past its budget.
			body := make([]byte, limit+1)
			n, err := io.ReadFull(resp.Body, body)
			if int64(n) != limit || !errors.Is(err, io.ErrUnexpectedEOF) {
				if e := ctx.Err(); e != nil {
					return nil, e
				}
				if err == nil || (resp.ContentLength >= 0 && int64(n) == resp.ContentLength && resp.ContentLength != limit) {
					return nil, errFileChanged
				}
				return nil, datasource.ErrFetchFailed
			}
			return body[:n], nil
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil || int64(len(b)) > limit {
			if e := ctx.Err(); e != nil {
				return nil, e
			}
			return nil, datasource.ErrFetchFailed
		}
		return b, nil
	}
	return nil, datasource.ErrFetchFailed
}

func (c *client) get(ctx context.Context, endpoint string, out any) error {
	b, e := c.request(ctx, graph+endpoint, nil, 16<<20)
	if e != nil {
		return e
	}
	if json.Unmarshal(b, out) != nil {
		return datasource.ErrFetchFailed
	}
	return nil
}

type listing struct {
	endpoint, next string
	seen           map[string]bool
}

func (c *client) readPage(ctx context.Context, l *listing) ([]item, error) {
	if len(l.seen) >= 10000 || l.seen[l.next] {
		return nil, errors.New("SharePoint page limit reached")
	}
	var p page
	if err := c.get(ctx, l.next, &p); err != nil {
		return nil, err
	}
	if p.Value == nil {
		return nil, datasource.ErrFetchFailed
	}
	for _, x := range p.Value {
		if !idPattern.MatchString(x.ID) || x.Name == "" {
			return nil, datasource.ErrFetchFailed
		}
	}
	if p.Next != "" {
		if !strings.HasPrefix(p.Next, graph+l.endpoint+"?") {
			return nil, datasource.ErrFetchFailed
		}
		if l.seen == nil {
			l.seen = make(map[string]bool)
		}
		l.seen[l.next] = true
	}
	l.next = strings.TrimPrefix(p.Next, graph)
	return p.Value, nil
}

func (c *client) pages(ctx context.Context, endpoint string, visit func(item) error) error {
	l := listing{endpoint: endpoint, next: endpoint}
	for l.next != "" {
		items, err := c.readPage(ctx, &l)
		if err != nil {
			return err
		}
		for _, x := range items {
			if e := visit(x); e != nil {
				return e
			}
		}
	}
	return nil
}

func (co *Connector) open(ctx context.Context, d *types.DataSourceConfig) (*client, error) {
	tenantID, _ := types.TenantIDFromContext(ctx)
	if !datasource.SharePointEnabled(tenantID) {
		return nil, errors.New("SharePoint disabled for this workspace")
	}
	if d == nil {
		return nil, datasource.ErrInvalidConfig
	}
	for k := range d.Settings {
		if k != "include_extensions" && k != "exclude_extensions" {
			return nil, datasource.ErrInvalidConfig
		}
	}
	f, e := parseFilter(d.Settings)
	if e != nil {
		return nil, e
	}
	get := func(k string) string { s, _ := d.Credentials[k].(string); return s }
	tenant, app, secret := get("tenant_id"), get("client_id"), get("client_secret")
	u, err := parseSiteURL(get("site_url"))
	if err != nil {
		return nil, err
	}
	if !guid.MatchString(tenant) || !guid.MatchString(app) {
		return nil, datasource.ErrInvalidCredentials
	}
	h := co.newHTTPClient()
	c := &client{http: h, site: u, drives: map[string]string{}, filter: f}
	if get("auth_mode") == DelegatedMode {
		oauth, ok := delegatedApp()
		if !ok || oauth.tenant != tenant || oauth.id != app || get("refresh_token") == "" {
			return nil, ErrReauthorize
		}
		refresh := get("refresh_token")
		// Refresh must request a subset of the originally granted scopes, so reuse
		// the scope recorded at authorization time (older rows fall back to default).
		scope := normalizeScope(get("scope"))
		if scope == "" {
			scope = datasource.DefaultSharePointDelegatedScope
		}
		c.refresh = func(ctx context.Context) error {
			token, err := exchangeDelegated(ctx, h, oauth, scope, url.Values{
				"grant_type": {"refresh_token"}, "refresh_token": {refresh},
			})
			if err != nil {
				return err
			}
			if token.Refresh != "" && token.Refresh != refresh {
				if d.SaveRefreshToken != nil {
					if err := d.SaveRefreshToken(ctx, refresh, token.Refresh); err != nil {
						return err
					}
				}
				refresh = token.Refresh
			}
			c.token = token.Access
			return nil
		}
	} else {
		if strings.TrimSpace(secret) == "" || get("auth_mode") != "" {
			return nil, datasource.ErrInvalidCredentials
		}
		form := url.Values{
			"client_id": {app}, "client_secret": {secret}, "grant_type": {"client_credentials"},
			"scope": {"https://graph.microsoft.com/.default"},
		}
		c.refresh = func(ctx context.Context) error {
			b, e := c.request(ctx, "https://login.microsoftonline.com/"+tenant+"/oauth2/v2.0/token", form, 1<<20)
			if e != nil {
				if errors.Is(e, datasource.ErrInvalidCredentials) {
					return fmt.Errorf("%w: Microsoft rejected the tenant ID, client ID or client secret", e)
				}
				return e
			}
			var auth struct {
				Token string `json:"access_token"`
			}
			if json.Unmarshal(b, &auth) != nil || auth.Token == "" {
				return datasource.ErrInvalidCredentials
			}
			c.token = auth.Token
			return nil
		}
	}
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	if get("auth_mode") == DelegatedMode {
		mode := datasource.SharePointScopeModeForScope(get("scope"))
		if mode == datasource.SharePointScopeModeFiles ||
			(mode == datasource.SharePointScopeModeFilesAll && strings.HasPrefix(u.Path, "/personal/")) {
			var drive item
			if err := c.get(ctx, "/me/drive", &drive); err != nil {
				return nil, err
			}
			link, err := url.Parse(drive.WebURL)
			if err != nil || link.Scheme != "https" || link.Host != u.Host || !idPattern.MatchString(drive.ID) ||
				!strings.HasPrefix(u.Path, "/personal/") || !strings.HasPrefix(link.Path+"/", u.Path+"/") {
				return nil, datasource.ErrInvalidConfig
			}
			c.scope = digest(tenant, drive.ID)
			c.drives[drive.ID] = "OneDrive"
			return c, nil
		}
	}
	sitePath := "/sites/" + u.Host
	if path := strings.TrimRight(u.EscapedPath(), "/"); path != "" {
		sitePath += ":" + path
	}
	var site struct{ ID string }
	if e = c.get(ctx, sitePath, &site); e != nil {
		return nil, e
	}
	parts := strings.Split(site.ID, ",")
	if len(parts) != 3 || parts[0] != u.Host || !guid.MatchString(parts[1]) || !guid.MatchString(parts[2]) {
		return nil, datasource.ErrInvalidConfig
	}
	c.scope = digest(tenant, site.ID)
	e = c.pages(ctx, "/sites/"+site.ID+"/drives", func(x item) error { c.drives[x.ID] = x.Name; return nil })
	if e != nil {
		return nil, e
	}
	if len(c.drives) == 0 {
		return nil, datasource.ErrResourceNotFound
	}
	return c, nil
}

func (c *client) download(ctx context.Context, drive string, x item) ([]byte, error) {
	limit := utils.GetMaxFileSize()
	if x.Size <= 0 || x.Size > limit {
		return nil, errors.New("empty or oversized SharePoint file")
	}
	b, e := c.requestBody(ctx, graph+"/drives/"+drive+"/items/"+x.ID+"/content", nil, x.Size, true)
	if e != nil {
		return nil, e
	}
	if int64(len(b)) != x.Size {
		return nil, datasource.ErrFetchFailed
	}
	now, e := c.lookup(ctx, drive, x.ID)
	if e != nil {
		return nil, e
	}
	if now.ETag != x.ETag || now.Name != x.Name ||
		now.ParentReference.ID != x.ParentReference.ID || now.Malware != nil {
		return nil, errFileChanged
	}
	return b, nil
}

func (co *Connector) newHTTPClient() *http.Client {
	h := datasource.NewConnectorHTTPClient(120 * time.Second)
	if co.transport != nil {
		h.Transport = co.transport
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return h
}

func parseSiteURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || !host.MatchString(u.Host) || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(u.Path, "\\:") ||
		strings.Contains(u.Path, "..") {
		return nil, datasource.ErrInvalidConfig
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	return u, nil
}

func readJSON(r io.Reader, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		return datasource.ErrFetchFailed
	}
	return json.Unmarshal(raw, dst)
}
