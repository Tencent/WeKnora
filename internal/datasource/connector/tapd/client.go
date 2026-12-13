package tapd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
)

const (
	maxPageSize    = 200
	maxListPages   = 500
	maxAPIRetries  = 3
	requestSpacing = time.Second // TAPD's default quota is 60 requests/minute
	maxAPIResponse = 64 << 20
)

var (
	errDownloadRedirect = errors.New("TAPD document download was redirected to a login page")
	errFileTooLarge     = errors.New("TAPD document exceeds the size limit")
	errEmptyFile        = errors.New("TAPD document is empty")
)

// apiError carries the HTTP status and TAPD status field so callers can
// classify errors without parsing messages.
type apiError struct {
	statusCode int
	code       int
	message    string
	retryAfter time.Duration
	cause      error
}

func (e *apiError) Error() string {
	if e == nil {
		return "TAPD API error"
	}
	if e.message != "" {
		return e.message
	}
	return fmt.Sprintf("TAPD API error (http=%d, status=%d)", e.statusCode, e.code)
}

func (e *apiError) Unwrap() error { return e.cause }

func (e *apiError) authFailure() bool {
	return e.statusCode == http.StatusUnauthorized || e.statusCode == http.StatusForbidden ||
		e.code == http.StatusUnauthorized || e.code == http.StatusForbidden
}

func (e *apiError) notFound() bool {
	return e.statusCode == http.StatusNotFound || e.code == http.StatusNotFound
}

func (e *apiError) rateLimited() bool {
	return e.statusCode == http.StatusTooManyRequests || e.code == http.StatusTooManyRequests
}

func (e *apiError) retryable() bool {
	return e.rateLimited() || e.statusCode >= 500 || e.code >= 500
}

func asAPIError(err error) (*apiError, bool) {
	var typed *apiError
	if errors.As(err, &typed) {
		return typed, true
	}
	return nil, false
}

func wrapFetchError(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if typed, ok := asAPIError(err); ok {
		switch {
		case typed.authFailure():
			return fmt.Errorf("%w: %s: %w", datasource.ErrInvalidCredentials, op, typed)
		case typed.notFound():
			return fmt.Errorf("%w: %s: %w", datasource.ErrResourceNotFound, op, typed)
		default:
			return fmt.Errorf("%w: %s: %w", datasource.ErrFetchFailed, op, typed)
		}
	}
	return fmt.Errorf("%w: %s: %v", datasource.ErrFetchFailed, op, err)
}

// apiStatusOf returns the HTTP status (or TAPD status field) for user-facing
// error samples, or 0 when the error has no status.
func apiStatusOf(err error) int {
	if typed, ok := asAPIError(err); ok {
		if typed.statusCode != 0 {
			return typed.statusCode
		}
		return typed.code
	}
	return 0
}

func reasonOf(err error) string {
	if typed, ok := asAPIError(err); ok {
		switch {
		case typed.authFailure():
			return reasonAuth
		case typed.rateLimited():
			return reasonRateLimited
		case typed.notFound():
			return reasonNotFound
		default:
			return reasonAPI
		}
	}
	switch {
	case errors.Is(err, errDownloadRedirect):
		return reasonLoginRequired
	case errors.Is(err, errFileTooLarge):
		return reasonTooLarge
	case errors.Is(err, errEmptyFile):
		return reasonDownload
	default:
		return reasonSyncFailed
	}
}

// ---------------------------------------------------------------------------
// Models
// ---------------------------------------------------------------------------

type envelope struct {
	Status int             `json:"status"`
	Info   string          `json:"info"`
	Data   json.RawMessage `json:"data"`
}

type wiki struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	WorkspaceID         string `json:"workspace_id"`
	ParentWikiID        string `json:"parent_wiki_id"`
	Description         string `json:"description"`
	MarkdownDescription string `json:"markdown_description"`
	IsRich              string `json:"is_rich"`
	Created             string `json:"created"`
	Modified            string `json:"modified"`
	Creator             string `json:"creator"`
	Modifier            string `json:"modifier"`
}

type workItem struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	Status         string `json:"status"`
	Owner          string `json:"owner"`
	Creator        string `json:"creator"`
	Created        string `json:"created"`
	Modified       string `json:"modified"`
	IterationID    string `json:"iteration_id"`
	WorkitemTypeID string `json:"workitem_type_id"`
	Priority       string `json:"priority"`
	Severity       string `json:"severity"`
	Reporter       string `json:"reporter"`
	Fixer          string `json:"fixer"`
	Resolution     string `json:"resolution"`
	Begin          string `json:"begin"`
	Due            string `json:"due"`
}

type removedItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Title     string `json:"title"`
	Deleted   string `json:"deleted"`
	IsArchive string `json:"is_archived"`
}

type document struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	FolderID    string `json:"folder_id"`
	Creator     string `json:"creator"`
	Modifier    string `json:"modifier"`
	Created     string `json:"created"`
	Modified    string `json:"modified"`
}

type workspace struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Status   string `json:"status"`
}

// ---------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------

type client struct {
	cfg          config
	http         *http.Client
	downloadHTTP *http.Client

	mu       sync.Mutex
	next     time.Time
	interval time.Duration

	// retryBase is overridable in tests to avoid sleeping for seconds.
	retryBase time.Duration
}

func newClient(cfg config) *client {
	api := datasource.NewConnectorHTTPClient(90 * time.Second)
	dl := datasource.NewConnectorHTTPClient(120 * time.Second)
	// TAPD serves documents from file.tapd.cn and redirects unauthenticated
	// requests to the login page; do not follow that redirect so the connector
	// can report an actionable error instead of ingesting an HTML login page.
	dl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client{
		cfg:          cfg,
		http:         api,
		downloadHTTP: dl,
		interval:     requestSpacing,
		retryBase:    2 * time.Second,
	}
}

func (c *client) close() {
	if c.http != nil {
		c.http.CloseIdleConnections()
	}
	if c.downloadHTTP != nil {
		c.downloadHTTP.CloseIdleConnections()
	}
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *client) pace(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.interval <= 0 {
		return nil
	}
	c.mu.Lock()
	now := time.Now()
	wait := time.Until(c.next)
	if wait < 0 {
		wait = 0
	}
	c.next = now.Add(c.interval)
	c.mu.Unlock()
	return sleepContext(ctx, wait)
}

func (c *client) get(ctx context.Context, path string, query url.Values, out any) error {
	var lastErr error
	for attempt := 0; attempt <= maxAPIRetries; attempt++ {
		if err := c.pace(ctx); err != nil {
			return err
		}
		err := c.getOnce(ctx, path, query, out)
		if err == nil {
			return nil
		}
		lastErr = err
		typed, ok := asAPIError(err)
		if !ok || !typed.retryable() || attempt == maxAPIRetries {
			break
		}
		delay := typed.retryAfter
		if delay <= 0 {
			delay = c.retryBase * time.Duration(1<<uint(attempt))
		}
		if delay > 30*time.Second {
			delay = 30 * time.Second
		}
		if sleepErr := sleepContext(ctx, delay); sleepErr != nil {
			return sleepErr
		}
	}
	return lastErr
}

func (c *client) getOnce(ctx context.Context, path string, query url.Values, out any) error {
	requestURL := strings.TrimRight(c.cfg.baseURL, "/") + path
	values := url.Values{}
	for key, entries := range query {
		for _, entry := range entries {
			values.Add(key, entry)
		}
	}
	values.Set("__format", "json")
	if encoded := values.Encode(); encoded != "" {
		requestURL += "?" + encoded
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WeKnora-TAPD-Connector/1.0")
	if c.cfg.usesBasicAuth() {
		req.SetBasicAuth(c.cfg.apiUser, c.cfg.apiPassword)
	} else {
		req.Header.Set("Authorization", "Bearer "+c.cfg.accessToken)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return &apiError{cause: err, message: err.Error()}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponse))
	if err != nil {
		return &apiError{statusCode: resp.StatusCode, cause: err, message: err.Error()}
	}

	var env envelope
	decodeErr := json.Unmarshal(body, &env)
	if resp.StatusCode != http.StatusOK {
		apiErr := &apiError{statusCode: resp.StatusCode}
		if decodeErr == nil && env.Info != "" {
			apiErr.message = env.Info
			apiErr.code = env.Status
		} else {
			apiErr.message = fmt.Sprintf("TAPD returned HTTP %d", resp.StatusCode)
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			apiErr.retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
		}
		return apiErr
	}
	if decodeErr != nil {
		return &apiError{statusCode: resp.StatusCode, message: "TAPD returned an invalid JSON response", cause: decodeErr}
	}
	if env.Status != 1 {
		return &apiError{
			statusCode: resp.StatusCode,
			code:       env.Status,
			message:    strings.TrimSpace(env.Info),
			retryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
		}
	}
	if out == nil {
		return nil
	}
	if len(env.Data) == 0 {
		env.Data = []byte("null")
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return &apiError{statusCode: resp.StatusCode, message: "TAPD returned an unexpected data shape", cause: err}
	}
	return nil
}

func parseRetryAfter(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(raw); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(raw); err == nil {
		if delay := time.Until(when); delay > 0 {
			return delay
		}
	}
	return 0
}

// decodeList unwraps TAPD's [{ "Wiki": {...} }, ...] response shape.
func decodeList[T any](raw json.RawMessage, key string) ([]T, error) {
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "[]" {
		return nil, nil
	}
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	out := make([]T, 0, len(entries))
	for _, entry := range entries {
		itemRaw, ok := entry[key]
		if !ok {
			continue
		}
		var item T
		if err := json.Unmarshal(itemRaw, &item); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// Listing
// ---------------------------------------------------------------------------

func baseListQuery(workspaceID string) url.Values {
	query := url.Values{}
	query.Set("workspace_id", workspaceID)
	query.Set("limit", strconv.Itoa(maxPageSize))
	query.Set("order", "id desc")
	return query
}

// listWikis pages through /tapd_wikis with cursor pagination. parentWikiID is
// optional ("" lists every wiki in the workspace). modifiedSince is optional
// (zero disables the server-side filter).
func (c *client) listWikis(
	ctx context.Context, workspaceID, parentWikiID string, modifiedSince time.Time, fields string, fn func(wiki) error,
) error {
	query := baseListQuery(workspaceID)
	query.Set("fields", fields)
	if parentWikiID != "" {
		query.Set("parent_wiki_id", parentWikiID)
	}
	if !modifiedSince.IsZero() {
		query.Set("modified", ">"+formatTAPDTime(modifiedSince))
	}
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		pageQuery := cloneQuery(query)
		if cursor != "" {
			pageQuery.Set("cursor", cursor)
		}
		var raw json.RawMessage
		if err := c.get(ctx, "/tapd_wikis", pageQuery, &raw); err != nil {
			return wrapFetchError("list TAPD wiki", err)
		}
		items, err := decodeList[wiki](raw, "Wiki")
		if err != nil {
			return fmt.Errorf("%w: decode TAPD wiki: %v", datasource.ErrFetchFailed, err)
		}
		if len(items) == 0 {
			return nil
		}
		for _, item := range items {
			if err := fn(item); err != nil {
				return err
			}
		}
		next := items[len(items)-1].ID
		if next == "" || next == cursor {
			return nil
		}
		cursor = next
	}
	return fmt.Errorf("%w: TAPD wiki pagination exceeded %d pages", datasource.ErrFetchFailed, maxListPages)
}

func (c *client) getWiki(ctx context.Context, workspaceID, wikiID, fields string) (wiki, error) {
	query := url.Values{}
	query.Set("workspace_id", workspaceID)
	query.Set("id", wikiID)
	query.Set("limit", "1")
	query.Set("fields", fields)
	var raw json.RawMessage
	if err := c.get(ctx, "/tapd_wikis", query, &raw); err != nil {
		return wiki{}, wrapFetchError("get TAPD wiki "+wikiID, err)
	}
	items, err := decodeList[wiki](raw, "Wiki")
	if err != nil {
		return wiki{}, fmt.Errorf("%w: decode TAPD wiki: %v", datasource.ErrFetchFailed, err)
	}
	if len(items) == 0 {
		return wiki{}, fmt.Errorf("%w: TAPD wiki %s not found", datasource.ErrResourceNotFound, wikiID)
	}
	return items[0], nil
}

func (c *client) listWorkItems(
	ctx context.Context, workspaceID string, kind workItemKind, modifiedSince time.Time, fn func(workItem) error,
) error {
	query := baseListQuery(workspaceID)
	query.Set("fields", kind.fields)
	if !modifiedSince.IsZero() {
		query.Set("modified", ">"+formatTAPDTime(modifiedSince))
	}
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		pageQuery := cloneQuery(query)
		if cursor != "" {
			pageQuery.Set("cursor", cursor)
		}
		var raw json.RawMessage
		if err := c.get(ctx, kind.path, pageQuery, &raw); err != nil {
			return wrapFetchError("list TAPD "+kind.resourceKind, err)
		}
		items, err := decodeList[workItem](raw, kind.responseKey)
		if err != nil {
			return fmt.Errorf("%w: decode TAPD %s: %v", datasource.ErrFetchFailed, kind.resourceKind, err)
		}
		if len(items) == 0 {
			return nil
		}
		for _, item := range items {
			if err := fn(item); err != nil {
				return err
			}
		}
		next := items[len(items)-1].ID
		if next == "" || next == cursor {
			return nil
		}
		cursor = next
	}
	return fmt.Errorf("%w: TAPD %s pagination exceeded %d pages", datasource.ErrFetchFailed, kind.resourceKind, maxListPages)
}

func (c *client) getWorkItem(
	ctx context.Context, workspaceID string, kind workItemKind, id string,
) (workItem, error) {
	query := baseListQuery(workspaceID)
	query.Set("id", id)
	query.Set("limit", "1")
	query.Set("fields", kind.fields)
	var raw json.RawMessage
	if err := c.get(ctx, kind.path, query, &raw); err != nil {
		return workItem{}, wrapFetchError("get TAPD "+kind.resourceKind+" "+id, err)
	}
	items, err := decodeList[workItem](raw, kind.responseKey)
	if err != nil {
		return workItem{}, fmt.Errorf("%w: decode TAPD %s: %v", datasource.ErrFetchFailed, kind.resourceKind, err)
	}
	if len(items) == 0 {
		return workItem{}, fmt.Errorf("%w: TAPD %s %s not found", datasource.ErrResourceNotFound, kind.resourceKind, id)
	}
	return items[0], nil
}

// listRemoved pages through the recycle-bin endpoints. They accept page/limit
// but do not document cursor support, so page numbering is used within TAPD's
// documented depth limit (page*limit <= 20000).
func (c *client) listRemoved(
	ctx context.Context, workspaceID, kind string, deletedSince time.Time, fn func(removedItem) error,
) error {
	removedPath, responseKey, ok := removedPathFor(kind)
	if !ok {
		return nil
	}
	const removedPageSize = 200
	const removedMaxPages = 100
	for page := 1; page <= removedMaxPages; page++ {
		query := url.Values{}
		query.Set("workspace_id", workspaceID)
		query.Set("limit", strconv.Itoa(removedPageSize))
		query.Set("page", strconv.Itoa(page))
		if !deletedSince.IsZero() {
			query.Set("deleted", ">"+formatTAPDTime(deletedSince))
		}
		var raw json.RawMessage
		if err := c.get(ctx, removedPath, query, &raw); err != nil {
			return wrapFetchError("list removed TAPD "+kind, err)
		}
		items, err := decodeList[removedItem](raw, responseKey)
		if err != nil {
			return fmt.Errorf("%w: decode removed TAPD %s: %v", datasource.ErrFetchFailed, kind, err)
		}
		for _, item := range items {
			if err := fn(item); err != nil {
				return err
			}
		}
		if len(items) < removedPageSize {
			return nil
		}
	}
	return fmt.Errorf("%w: TAPD removed %s pagination exceeded %d pages", datasource.ErrFetchFailed, kind, removedMaxPages)
}

func (c *client) listDocuments(ctx context.Context, workspaceID string, fn func(document) error) error {
	const docPageSize = 200
	const docMaxPages = 100
	for page := 1; page <= docMaxPages; page++ {
		query := url.Values{}
		query.Set("workspace_id", workspaceID)
		query.Set("limit", strconv.Itoa(docPageSize))
		query.Set("page", strconv.Itoa(page))
		var raw json.RawMessage
		if err := c.get(ctx, "/documents/get_workspace_documents", query, &raw); err != nil {
			return wrapFetchError("list TAPD documents", err)
		}
		items, err := decodeList[document](raw, "Document")
		if err != nil {
			return fmt.Errorf("%w: decode TAPD documents: %v", datasource.ErrFetchFailed, err)
		}
		for _, item := range items {
			if err := fn(item); err != nil {
				return err
			}
		}
		if len(items) < docPageSize {
			return nil
		}
	}
	return fmt.Errorf("%w: TAPD document pagination exceeded %d pages", datasource.ErrFetchFailed, docMaxPages)
}

func (c *client) documentDownloadURL(ctx context.Context, workspaceID, docID string) (string, error) {
	query := url.Values{}
	query.Set("workspace_id", workspaceID)
	query.Set("id", docID)
	var raw json.RawMessage
	if err := c.get(ctx, "/documents/down", query, &raw); err != nil {
		return "", wrapFetchError("get TAPD document download URL", err)
	}
	var payload struct {
		Document struct {
			DownloadURL string `json:"download_url"`
		} `json:"Document"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", fmt.Errorf("%w: decode TAPD document download URL: %v", datasource.ErrFetchFailed, err)
	}
	if strings.TrimSpace(payload.Document.DownloadURL) == "" {
		return "", fmt.Errorf("%w: TAPD returned an empty download URL", datasource.ErrFetchFailed)
	}
	return payload.Document.DownloadURL, nil
}

// download fetches a document using the temporary token embedded in the URL.
// Redirects are deliberately not followed: TAPD redirects an unauthorized
// download to its login page, which must not be ingested as document content.
func (c *client) download(ctx context.Context, rawURL string, maxBytes int64) ([]byte, string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", "", err
	}
	req.Header.Set("User-Agent", "WeKnora-TAPD-Connector/1.0")
	resp, err := c.downloadHTTP.Do(req)
	if err != nil {
		return nil, "", "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return nil, "", "", errDownloadRedirect
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", "", &apiError{statusCode: resp.StatusCode, message: fmt.Sprintf("TAPD document download returned HTTP %d", resp.StatusCode)}
	}
	if maxBytes <= 0 {
		maxBytes = maxDownloadBytes
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", "", err
	}
	if int64(len(body)) > maxBytes {
		return nil, "", "", errFileTooLarge
	}
	if len(body) == 0 {
		return nil, "", "", errEmptyFile
	}
	return body, parseDocumentDisposition(resp.Header.Get("Content-Disposition")), resp.Header.Get("Content-Type"), nil
}

func (c *client) listWorkspaces(ctx context.Context) ([]workspace, error) {
	var raw json.RawMessage
	if c.cfg.companyID != "" {
		query := url.Values{}
		query.Set("company_id", c.cfg.companyID)
		if err := c.get(ctx, "/workspaces/projects", query, &raw); err != nil {
			return nil, wrapFetchError("list TAPD projects", err)
		}
	} else {
		query := url.Values{}
		if c.cfg.nick != "" {
			query.Set("nick", c.cfg.nick)
		}
		if err := c.get(ctx, "/workspaces/user_participant_projects", query, &raw); err != nil {
			return nil, wrapFetchError("list TAPD projects", err)
		}
	}
	items, err := decodeList[workspace](raw, "Workspace")
	if err != nil {
		return nil, fmt.Errorf("%w: decode TAPD projects: %v", datasource.ErrFetchFailed, err)
	}
	seen := map[string]bool{}
	out := make([]workspace, 0, len(items))
	for _, item := range items {
		if item.ID == "" || seen[item.ID] {
			continue
		}
		if strings.EqualFold(item.Category, "organization") {
			continue
		}
		seen[item.ID] = true
		if strings.TrimSpace(item.Name) == "" {
			item.Name = "TAPD 项目 " + item.ID
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func cloneQuery(in url.Values) url.Values {
	out := make(url.Values, len(in))
	for key, values := range in {
		copied := make([]string, len(values))
		copy(copied, values)
		out[key] = copied
	}
	return out
}
