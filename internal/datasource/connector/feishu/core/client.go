package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/utils"
)

// Client wraps the Feishu Open Platform API for document/wiki operations.
type Client struct {
	baseURL   string
	appID     string
	appSecret string

	// location renders bitable date cells in the table's timezone (default GMT+8).
	location *time.Location

	httpClient          *http.Client
	downloadTimeout     time.Duration
	downloadIdleTimeout time.Duration
	jsonLimit           int64 // Tests may lower the production JSON boundary.
	policy              *appPolicy
	retry               retryPolicy
	token               *tokenState
}

type tokenState struct {
	mu    sync.Mutex
	cache string
	expAt time.Time
}

var tokenStateRegistry sync.Map

type WikiNodeListFailure struct {
	Node WikiNode
	Err  error
}

type PartialWikiNodeListError struct {
	Failures []WikiNodeListFailure
}

func (e *PartialWikiNodeListError) Error() string {
	if e == nil || len(e.Failures) == 0 {
		return "partial wiki node listing failed"
	}
	parts := make([]string, 0, len(e.Failures))
	for _, failure := range e.Failures {
		parts = append(parts, failure.Err.Error())
	}
	return strings.Join(parts, "; ")
}

// tz returns the client's date-rendering location, defaulting to GMT+8 when a
// Client was constructed without one (e.g. in tests that build Client directly).
func (c *Client) tz() *time.Location {
	if c.location != nil {
		return c.location
	}
	return time.FixedZone("GMT+8", defaultTimezoneOffsetSeconds)
}

// NewClient creates a new Feishu API client.
func NewClient(config *Config) *Client {
	rp := defaultRetryPolicy()
	c := &Client{
		baseURL:             config.GetBaseURL(),
		appID:               config.AppID,
		appSecret:           config.AppSecret,
		location:            resolveLocation(config.Timezone),
		httpClient:          newSafetyHTTPClient(),
		downloadTimeout:     10 * time.Minute,
		downloadIdleTimeout: 30 * time.Second,
		retry:               rp,
	}
	c.policy = sharedAppPolicy(c.baseURL, c.appID, rp)
	key := tokenScopeKey(c.baseURL, c.appID, c.appSecret)
	state, _ := tokenStateRegistry.LoadOrStore(key, &tokenState{})
	c.token = state.(*tokenState)
	return c
}

func (c *Client) ensureRuntime() {
	if c.retry.now == nil || c.retry.sleep == nil {
		c.retry = defaultRetryPolicy()
	}
	if c.policy == nil {
		c.policy = sharedAppPolicy(c.baseURL, c.appID, c.retry)
	}
	if c.token == nil {
		// Clients assembled directly by tests receive an isolated cache. Normal
		// production clients are constructed by NewClient and share by the
		// secret-aware tokenScopeKey.
		c.token = &tokenState{}
	}
	if c.httpClient == nil {
		c.httpClient = newSafetyHTTPClient()
	}
}

func newSafetyHTTPClient() *http.Client {
	client := datasource.NewConnectorHTTPClientWithTLSResolver(30*time.Second, newFeishuDNSResolver())
	// Some enterprise egress/CDN paths black-hole the enlarged hybrid-MLKEM
	// ClientHello introduced by newer Go toolchains. Keep modern ECDHE and full
	// certificate/SNI verification for Feishu, without changing other clients
	// or globally disabling post-quantum handshakes through GODEBUG.
	transport := client.Transport.(*utils.SSRFValidatingRoundTripper).Base.(*http.Transport)
	transport.TLSClientConfig.CurvePreferences = []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384}
	client.Transport = feishusafety.Transport{Base: client.Transport}
	return client
}

// NewOAuthHTTPClient uses the same verified Feishu TLS path for one-use code
// exchanges and refreshes. OAuth credentials must never follow redirects.
func NewOAuthHTTPClient() *http.Client {
	client := newSafetyHTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

// GetTenantAccessToken retrieves (or returns cached) tenant access token.
// Feishu tokens expire in 2 hours; we cache with a 5-minute safety margin.
func (c *Client) GetTenantAccessToken(ctx context.Context) (string, error) {
	c.ensureRuntime()
	c.token.mu.Lock()
	defer c.token.mu.Unlock()

	if c.token.cache != "" && c.retry.now().Before(c.token.expAt) {
		return c.token.cache, nil
	}

	return c.fetchTenantAccessTokenLocked(ctx)
}

// Invalidate only the token rejected by this request. Another request may have
// already refreshed the shared cache while this response was in flight.
func (c *Client) invalidateRejectedTenantToken(rejected string) {
	c.token.mu.Lock()
	defer c.token.mu.Unlock()
	if c.token.cache == rejected {
		c.token.cache = ""
		c.token.expAt = time.Time{}
	}
}

// RefreshTenantAccessToken bypasses any cached tenant access token and performs
// a live credential check against Feishu Open Platform. On failure it clears
// the in-memory token cache so revoked or rotated credentials cannot mask errors.
func (c *Client) RefreshTenantAccessToken(ctx context.Context) (string, error) {
	c.ensureRuntime()
	c.token.mu.Lock()
	defer c.token.mu.Unlock()

	tok, err := c.fetchTenantAccessTokenLocked(ctx)
	if err != nil {
		c.token.cache = ""
		c.token.expAt = time.Time{}
		return "", err
	}
	return tok, nil
}

func (c *Client) fetchTenantAccessTokenLocked(ctx context.Context) (string, error) {
	payload, _ := json.Marshal(map[string]string{
		"app_id":     c.appID,
		"app_secret": c.appSecret,
	})

	data, err := c.doRequestBytes(ctx, "refresh_app_token", http.MethodPost,
		"/open-apis/auth/v3/tenant_access_token/internal", payload, false, false, 0)
	if err != nil {
		return "", fmt.Errorf("request token: %w", err)
	}
	var result TokenResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return "", fmt.Errorf("decode token response: %w", err)
	}

	c.token.cache = result.TenantAccessToken
	ttl := time.Duration(result.Expire) * time.Second
	if ttl > 5*time.Minute {
		ttl -= 5 * time.Minute
	}
	c.token.expAt = c.retry.now().Add(ttl)

	logger.Infof(ctx, "[Feishu] tenant access token acquired; expire=%ds", result.Expire)

	return c.token.cache, nil
}

// maxFeishuDownloadBytes bounds a single file download to protect the sync
// worker from adversarial or pathological oversized responses.
const maxFeishuDownloadBytes = 512 * 1024 * 1024 // 512 MB

type responseByteCounter struct {
	io.Reader
	bytes    int64
	progress func()
}

func (r *responseByteCounter) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.bytes += int64(n)
	if n > 0 && r.progress != nil {
		r.progress()
	}
	return n, err
}

// DoRequest executes an authenticated JSON API request. It is kept as the
// compatibility entry point used by integration helpers; connector operations
// call doRequest with an explicit operation name for structured logs.
func (c *Client) DoRequest(
	ctx context.Context,
	method, path string,
	body interface{},
	result interface{},
) error {
	return c.doRequest(ctx, requestOperation(method, path), method, path, body, result)
}

func (c *Client) doRequest(
	ctx context.Context, operation, method, path string, body interface{}, result interface{},
) error {
	var bodyBytes []byte
	var err error
	if body != nil {
		bodyBytes, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request body: %w", err)
		}
	}

	respBody, err := c.doRequestBytes(ctx, operation, method, path, bodyBytes, true, false, 0)
	if err != nil {
		return err
	}
	if result != nil {
		if err := json.Unmarshal(respBody, result); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

func (c *Client) doRequestBytes(
	ctx context.Context, operation, method, path string, bodyBytes []byte,
	authenticated, binary bool, maxBytes int64,
) ([]byte, error) {
	return c.doRequestBytesWithOptions(
		ctx,
		operation,
		method,
		path,
		bodyBytes,
		authenticated,
		binary,
		maxBytes,
		nil,
	)
}

func (c *Client) doRequestBytesWithOptions(
	ctx context.Context, operation, method, path string, bodyBytes []byte,
	authenticated, binary bool, maxBytes int64, options *requestByteOptions,
) ([]byte, error) {
	c.ensureRuntime()
	if !binary || c.downloadTimeout <= 0 {
		return c.doRequestBytesLoop(ctx, operation, method, path, bodyBytes, authenticated, binary, maxBytes, options)
	}
	// Bound the entire download, including retries, pacing and authorization.
	// A per-document deadline must not masquerade as cancellation of the sync.
	bounded, cancel := context.WithTimeout(ctx, c.downloadTimeout)
	defer cancel()
	data, err := c.doRequestBytesLoop(bounded, operation, method, path, bodyBytes,
		authenticated, binary, maxBytes, options)
	if ctx.Err() == nil {
		cause := bounded.Err()
		callerDeadline, callerBounded := ctx.Deadline()
		localDeadline, _ := bounded.Deadline()
		if cause == nil && errors.Is(err, errRateWaitBudget) &&
			(!callerBounded || localDeadline.Before(callerDeadline)) {
			// The limiter can reject a future slot immediately. Normalize only
			// that local budget, never arbitrary deadline-wrapped safety errors.
			cause = err
		}
		if cause != nil {
			return nil, &APIError{Category: ErrorCategoryTransient, Operation: operation, Cause: cause}
		}
	}
	return data, err
}

func (c *Client) doRequestBytesLoop(
	ctx context.Context, operation, method, path string, bodyBytes []byte,
	authenticated, binary bool, maxBytes int64, options *requestByteOptions,
) ([]byte, error) {
	httpClient := c.httpClient
	if binary && c.downloadTimeout > 0 {
		requestClient := *httpClient
		requestClient.Timeout = c.downloadTimeout
		httpClient = &requestClient // Keep the shared metadata client and safe transport intact.
	}
	var token string
	var err error
	identity, personal := ctx.Value(userIdentityKey{}).(userIdentity)
	app, application := ctx.Value(applicationIdentityKey{}).(applicationIdentity)
	if application {
		if personal {
			return nil, ErrAuth
		}
		identity = userIdentity{provider: app.provider}
		personal = true
	}
	gate := c.requestGate(method, path)
	if authenticated {
		if !personal {
			token, err = c.GetTenantAccessToken(ctx)
		}
		if err != nil {
			return nil, err
		}
	}

	requestURL := c.baseURL + path
	refreshHint := ""
	tenantRecovered := false
	var rejectedTokenError error
	for attempt := 0; attempt <= c.retry.maxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if authenticated && personal {
			providerContext := ctx
			if refreshHint != "" {
				providerContext = context.WithValue(ctx, userRefreshHintKey{}, refreshHint)
			}
			token, err = identity.provider(providerContext)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(token) == "" {
				return nil, ErrAuth
			}
			if refreshHint != "" && tokenFingerprint(token) == refreshHint {
				return nil, rejectedTokenError
			}
		}
		// Quota and identity are independent. Never call the tenant resolver
		// for a personal request. Refreshes rejoin pacing with the new token.
		var release func()
		for {
			release, err = c.policy.beforeRequest(ctx)
			if err != nil {
				return nil, err
			}
			if err = gate.wait(ctx); err != nil {
				release()
				return nil, err
			}
			if !authenticated {
				break
			}
			if personal {
				// Application identity providers re-read source ACLs using this
				// same app's HTTP limiter. Never retain a slot during that I/O.
				if application {
					release()
				}
				current, resolveErr := identity.provider(ctx)
				if resolveErr != nil {
					if !application {
						release()
					}
					return nil, resolveErr
				}
				if strings.TrimSpace(current) == "" {
					if !application {
						release()
					}
					return nil, ErrAuth
				}
				if application {
					token = current
					release, err = c.policy.acquireRequest(ctx)
					if err != nil {
						return nil, err
					}
					if app.validate != nil {
						if err = app.validate(ctx); err != nil {
							release()
							return nil, err
						}
					}
					break
				}
				if current == token {
					break
				}
				token = current
			} else {
				if c.token.mu.TryLock() {
					valid := token == c.token.cache && c.retry.now().Before(c.token.expAt)
					c.token.mu.Unlock()
					if valid {
						break
					}
				}
			}
			release()
			if !personal {
				token, err = c.GetTenantAccessToken(ctx)
				if err != nil {
					return nil, err
				}
			}
		}

		var bodyReader io.Reader
		if bodyBytes != nil {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		// A wrapped RoundTripper is not recognized by net/http's timeout
		// optimization, which can otherwise report only a legacy cancellation
		// inside the body. Express the existing client timeout in the attempt
		// context so the safety boundary can identify a source deadline reliably.
		attemptCtx := ctx
		cancelAttempt := func() {}
		if httpClient.Timeout > 0 {
			attemptCtx, cancelAttempt = context.WithTimeout(ctx, httpClient.Timeout)
		}
		progress := func() {}
		if binary && c.downloadIdleTimeout > 0 {
			var stopIdle func()
			attemptCtx, progress, stopIdle = watchDownloadProgress(attemptCtx, c.downloadIdleTimeout)
			cancelDeadline := cancelAttempt
			cancelAttempt = func() { stopIdle(); cancelDeadline() }
		}
		req, reqErr := http.NewRequestWithContext(attemptCtx, method, requestURL, bodyReader)
		if reqErr != nil {
			cancelAttempt()
			release()
			return nil, fmt.Errorf("create feishu request: %w", reqErr)
		}
		if bodyBytes != nil || !binary {
			req.Header.Set("Content-Type", "application/json; charset=utf-8")
		}
		if authenticated {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if options != nil {
			for name, values := range options.headers {
				req.Header[name] = append([]string(nil), values...)
			}
		}

		resp, requestErr := httpClient.Do(req)
		if requestErr != nil {
			requestErr = downloadDeadlineError(attemptCtx, requestErr)
			cancelAttempt()
			release()
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			err = &APIError{Category: ErrorCategoryTransient, Operation: operation, Cause: requestErr}
		} else {
			// A pathological oversized error must not erase a known HTTP 429
			// cooldown merely because its body cannot be decoded safely.
			if resp.StatusCode == http.StatusTooManyRequests {
				gate.cooldown(feishuRateLimitWait(resp.Header, c.retry.now()))
			}
			limit := c.jsonLimit
			if limit <= 0 {
				limit = maxFeishuJSONBytes
			}
			if binary {
				limit = maxBytes
				if limit <= 0 {
					limit = maxFeishuDownloadBytes
				}
				if resp.StatusCode < 200 || resp.StatusCode >= 300 {
					limit = maxFeishuErrorBytes
				}
				if resp.StatusCode == http.StatusPartialContent && options != nil && options.partialLimit > 0 {
					limit = min(limit, options.partialLimit)
				}
			}
			progress() // Headers arrived; the next bound is body progress.
			counted := &responseByteCounter{Reader: resp.Body, progress: progress}
			readStarted := time.Now()
			responseBody, readErr := readFeishuCapped(counted, limit)
			requestErr = readErr
			closeErr := resp.Body.Close()
			if requestErr == nil {
				requestErr = closeErr
			}
			if requestErr != nil {
				requestErr = downloadDeadlineError(attemptCtx, requestErr)
			}
			cancelAttempt()
			release()
			if errors.Is(requestErr, ErrResponseTooLarge) {
				return nil, requestErr
			}
			if requestErr != nil {
				logger.Warnf(ctx,
					"[Feishu] API response read failed operation=%s status=%d "+
						"received_bytes=%d content_length=%d elapsed_ms=%d transport=%s",
					operation, resp.StatusCode, counted.bytes, resp.ContentLength,
					time.Since(readStarted).Milliseconds(), TransportErrorCategory(requestErr))
				if ctxErr := ctx.Err(); ctxErr != nil {
					return nil, ctxErr
				}
				err = &APIError{
					Category: ErrorCategoryTransient, HTTPStatus: resp.StatusCode,
					Operation: operation, Cause: requestErr, RequestID: ResponseRequestID(resp.Header),
				}
			} else {
				var envelope ApiResponse
				if !binary || resp.StatusCode < 200 || resp.StatusCode >= 300 {
					_ = json.Unmarshal(responseBody, &envelope)
				}
				if binary && isFeishuRateLimited(resp.StatusCode, responseBody) {
					envelope.Code = feishuRateLimitCode
				}
				if binary && resp.StatusCode >= 200 && resp.StatusCode < 300 &&
					strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "json") {
					var rejected ApiResponse
					if json.Unmarshal(responseBody, &rejected) == nil && rejected.Code == 99991663 {
						envelope = rejected
					}
				}
				if resp.StatusCode >= 200 && resp.StatusCode < 300 && envelope.Code == 0 {
					if options != nil && options.validate != nil {
						if err := options.validate(resp, responseBody); err != nil {
							return nil, err
						}
					}
					if binary && len(responseBody) == 0 {
						// A complete empty HTTP response is not a document. Retry it
						// within the request budget; never send it to URL fallback or
						// the staging writer as an accepted source version.
						err = &APIError{
							Category: ErrorCategoryTransient, Operation: operation,
							HTTPStatus: resp.StatusCode, RequestID: ResponseRequestID(resp.Header),
							ProviderReason: "empty_binary_response",
						}
					} else {
						RecordAPIObservation(ctx, APIObservation{
							Operation: operation, HTTPStatus: resp.StatusCode,
							RequestID: ResponseRequestID(resp.Header),
						})
						logger.Infof(ctx, "[Feishu] API request succeeded operation=%s status=%d bytes=%d",
							operation, resp.StatusCode, len(responseBody))
						return responseBody, nil
					}
				} else {
					retryAfter := parseRetryAfterAt(resp.Header.Get("Retry-After"), 0, c.retry.now())
					category, providerReason := classifyOperationAPIError(
						operation, resp.StatusCode, envelope.Code, envelope.Msg,
					)
					if category == ErrorCategoryRateLimit {
						retryAfter = feishuRateLimitWait(resp.Header, c.retry.now())
						if providerReason == "export_throttled" {
							retryAfter = max(retryAfter, time.Minute)
						}
						gate.cooldown(retryAfter)
					}
					err = &APIError{
						Category:       category,
						Code:           envelope.Code,
						Message:        envelope.Msg,
						HTTPStatus:     resp.StatusCode,
						Operation:      operation,
						RequestID:      ResponseRequestID(resp.Header),
						Scopes:         requiredScopes(envelope.Msg),
						RetryAfter:     retryAfter,
						ProviderReason: providerReason,
					}
				}
			}
		}

		apiErr, _ := asAPIError(err)
		if apiErr == nil {
			return nil, err
		}
		RecordAPIObservation(ctx, APIObservation{
			Operation: operation, Category: apiErr.Category,
			HTTPStatus: apiErr.HTTPStatus, Code: apiErr.Code,
			RequestID: apiErr.RequestID, RequiredScopes: apiErr.Scopes,
			ProviderReason:  apiErr.ProviderReason,
			ProviderMessage: apiErr.Message,
			TransportCause:  TransportErrorCategory(apiErr.Cause),
		})
		if authenticated && (!personal || application) && !tenantRecovered && apiErr.HTTPStatus != http.StatusForbidden &&
			(apiErr.HTTPStatus == http.StatusUnauthorized || apiErr.Code == 99991663 || apiErr.Code == 99991668) {
			tenantRecovered = true
			c.invalidateRejectedTenantToken(token)
			if !application {
				token, err = c.GetTenantAccessToken(ctx)
				if err != nil {
					return nil, err
				}
			}
			attempt-- // One identity recovery, independent of the transient retry budget.
			continue
		}
		if authenticated && personal && !application && refreshHint == "" &&
			apiErr.Category == ErrorCategoryAuth && attempt < c.retry.maxRetries &&
			(apiErr.Code == 99991663 || apiErr.Code == 99991668 ||
				apiErr.Code == 99991677 || apiErr.HTTPStatus == 401) {
			refreshHint, rejectedTokenError = tokenFingerprint(token), err
			continue // one persisted, same-user refresh; never a tenant-token fallback
		}
		if !isRetryableAPIError(err) {
			logger.Warnf(
				ctx,
				"[Feishu] API request failed operation=%s category=%s code=%d status=%d request_id_hash=%s",
				operation,
				apiErr.Category,
				apiErr.Code,
				apiErr.HTTPStatus,
				requestIDHash(apiErr.RequestID),
			)
			return nil, err
		}
		delay := c.retry.delay(attempt, apiErr.RetryAfter)
		if errors.Is(err, ErrRateLimited) {
			// Install the cooldown even on the final failed attempt. The next item
			// in runSync must not immediately hit the same exhausted quota.
			c.policy.extendCooldown(max(delay, c.retry.delay(attempt, 0)))
		}
		if attempt >= c.retry.maxRetries {
			logger.Errorf(
				ctx,
				"[Feishu] API retry exhausted operation=%s category=%s code=%d status=%d attempts=%d",
				operation,
				apiErr.Category,
				apiErr.Code,
				apiErr.HTTPStatus,
				attempt+1,
			)
			return nil, err
		}

		c.policy.retryCount.Add(1)
		logger.Warnf(
			ctx,
			"[Feishu] API request retry operation=%s category=%s code=%d "+
				"status=%d attempt=%d max_attempts=%d backoff=%s transport=%s",
			operation,
			apiErr.Category,
			apiErr.Code,
			apiErr.HTTPStatus,
			attempt+1,
			c.retry.maxRetries+1,
			delay,
			TransportErrorCategory(apiErr.Cause),
		)
		if !errors.Is(err, ErrRateLimited) {
			if sleepErr := c.retry.sleep(ctx, delay); sleepErr != nil {
				return nil, sleepErr
			}
		}
	}
	return nil, err
}

func requestOperation(method, path string) string {
	cleanPath := path
	if idx := strings.IndexByte(cleanPath, '?'); idx >= 0 {
		cleanPath = cleanPath[:idx]
	}
	if strings.HasPrefix(cleanPath, "/open-apis/docs_ai/v1/documents/") && strings.HasSuffix(cleanPath, "/fetch") {
		return "fetch_personal_docx_content"
	}
	if strings.HasPrefix(cleanPath, "/open-apis/docx/v1/documents/") && strings.HasSuffix(cleanPath, "/blocks") {
		return "inspect_personal_docx_blocks"
	}
	return strings.ToLower(method) + " " + cleanPath
}

func parseRetryAfterAt(header string, fallback time.Duration, now time.Time) time.Duration {
	if header == "" {
		return fallback
	}
	trimmed := strings.TrimSpace(header)
	if secs, err := strconv.ParseFloat(trimmed, 64); err == nil {
		if secs <= 0 {
			return 100 * time.Millisecond
		}
		return time.Duration(secs * float64(time.Second))
	}
	if when, err := http.ParseTime(trimmed); err == nil {
		if delay := when.Sub(now); delay > 0 {
			return delay
		}
		return 100 * time.Millisecond
	}
	return fallback
}

func parseRetryAfter(header string, fallback time.Duration) time.Duration {
	return parseRetryAfterAt(header, fallback, time.Now())
}

// sleepCtx waits for d or until ctx is cancelled, returning ctx.Err() if the
// context ends first so retries abort promptly on task cancellation/timeout.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// truncate truncates a string to maxLen and appends "..." if truncated.
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// ListWikiSpaces returns all wiki spaces accessible to the app.
func (c *Client) ListWikiSpaces(ctx context.Context) ([]WikiSpace, error) {
	var allSpaces []WikiSpace
	pageToken := ""
	seenPageTokens := make(map[string]struct{})

	for {
		path := "/open-apis/wiki/v2/spaces?page_size=50"
		if pageToken != "" {
			path += "&page_token=" + url.QueryEscape(pageToken)
		}

		var resp WikiSpaceListResponse
		if err := c.doRequest(ctx, "list_wiki_spaces", http.MethodGet, path, nil, &resp); err != nil {
			return nil, fmt.Errorf("list wiki spaces: %w", err)
		}

		logger.Infof(
			ctx,
			"[Feishu] ListWikiSpaces: got %d spaces, has_more=%v",
			len(resp.Data.Items),
			resp.Data.HasMore,
		)
		for i, s := range resp.Data.Items {
			logger.Infof(
				ctx,
				"[Feishu]   space[%d]: id=%s name=%q visibility=%s",
				i,
				s.SpaceID,
				s.Name,
				s.Visibility,
			)
		}

		allSpaces = append(allSpaces, resp.Data.Items...)

		if !resp.Data.HasMore {
			break
		}
		if resp.Data.PageToken == "" {
			return nil, fmt.Errorf("feishu wiki space pagination missing page token while has_more=true")
		}
		if _, exists := seenPageTokens[resp.Data.PageToken]; exists {
			return nil, fmt.Errorf("feishu wiki space pagination repeated page token %q", resp.Data.PageToken)
		}
		seenPageTokens[resp.Data.PageToken] = struct{}{}
		pageToken = resp.Data.PageToken
	}

	logger.Infof(ctx, "[Feishu] ListWikiSpaces: total %d spaces", len(allSpaces))
	return allSpaces, nil
}

// GetWikiSpace reads one explicitly requested wiki space. It never enumerates
// the spaces the application can reach, so it is safe for user-supplied targets:
// callers learn only about the space they named.
//
// The response must confirm the identity it was asked for. A provider that
// answers without a space_id (or with a different one) is treated as an
// unconfirmed identity rather than adopted, so a target can never be resolved
// to some other space than the one the user named.
func (c *Client) GetWikiSpace(ctx context.Context, spaceID string) (WikiSpace, error) {
	if !IsWikiResourceToken(spaceID) {
		return WikiSpace{}, fmt.Errorf("%w: invalid wiki space id", errWikiTargetInvalid)
	}
	var resp WikiSpaceInfoResponse
	path := "/open-apis/wiki/v2/spaces/" + url.PathEscape(spaceID)
	if err := c.doRequest(ctx, "get_wiki_space", http.MethodGet, path, nil, &resp); err != nil {
		return WikiSpace{}, fmt.Errorf("get wiki space: %w", err)
	}
	if resp.Data.Space.SpaceID != spaceID {
		return WikiSpace{}, fmt.Errorf("wiki space identity unconfirmed: %w", ErrWikiIdentityUnconfirmed)
	}
	return resp.Data.Space, nil
}

// ListWikiNodes returns all nodes (documents) under a wiki space.
// If parentNodeToken is empty, returns top-level nodes.
func (c *Client) ListWikiNodes(
	ctx context.Context,
	spaceID string,
	parentNodeToken string,
) ([]WikiNode, error) {
	var allNodes []WikiNode
	pageToken := ""
	seenPageTokens := make(map[string]struct{})

	for {
		path := fmt.Sprintf("/open-apis/wiki/v2/spaces/%s/nodes?page_size=50", url.PathEscape(spaceID))
		if parentNodeToken != "" {
			path += "&parent_node_token=" + url.QueryEscape(parentNodeToken)
		}
		if pageToken != "" {
			path += "&page_token=" + url.QueryEscape(pageToken)
		}

		var resp WikiNodeListResponse
		if err := c.doRequest(ctx, "list_wiki_nodes", http.MethodGet, path, nil, &resp); err != nil {
			return nil, fmt.Errorf("list wiki nodes: %w", err)
		}

		for _, node := range resp.Data.Items {
			if parentNodeToken != "" && node.ParentNodeID == "" {
				node.ParentNodeID = parentNodeToken
			}
			if node.SpaceID == "" {
				node.SpaceID = spaceID
			}
			allNodes = append(allNodes, node)
		}

		if !resp.Data.HasMore {
			break
		}
		if resp.Data.PageToken == "" {
			return nil, fmt.Errorf("feishu wiki node pagination missing page token while has_more=true")
		}
		if _, exists := seenPageTokens[resp.Data.PageToken]; exists {
			return nil, fmt.Errorf("feishu wiki node pagination repeated page token %q", resp.Data.PageToken)
		}
		seenPageTokens[resp.Data.PageToken] = struct{}{}
		pageToken = resp.Data.PageToken
	}

	return allNodes, nil
}

// GetWikiNode returns metadata for a single wiki node.
func (c *Client) GetWikiNode(ctx context.Context, spaceID string, nodeToken string) (WikiNode, error) {
	node, err := c.getWikiNode(ctx, nodeToken)
	if err != nil {
		return WikiNode{}, err
	}
	if node.SpaceID == "" {
		node.SpaceID = spaceID
	}
	return node, nil
}

// GetWikiNodeInSpace requires the provider's actual space and node identity.
// Unlike picker compatibility reads, it never infers a missing space ID.
func (c *Client) GetWikiNodeInSpace(ctx context.Context, spaceID, nodeToken string) (WikiNode, error) {
	node, err := c.getWikiNode(ctx, nodeToken)
	if err != nil {
		return WikiNode{}, err
	}
	if spaceID == "" || nodeToken == "" || node.SpaceID != spaceID || node.NodeToken != nodeToken {
		return WikiNode{}, errors.New("current wiki source binding identity unconfirmed")
	}
	return node, nil
}

func (c *Client) getWikiNode(ctx context.Context, nodeToken string) (WikiNode, error) {
	path := fmt.Sprintf("/open-apis/wiki/v2/spaces/get_node?token=%s", url.QueryEscape(nodeToken))

	var resp WikiNodeInfoResponse
	if err := c.doRequest(ctx, "get_wiki_node", http.MethodGet, path, nil, &resp); err != nil {
		return WikiNode{}, fmt.Errorf("get wiki node: %w", err)
	}

	return resp.Data.Node, nil
}

// listAllWikiNodesRecursive recursively lists all nodes under a wiki space.
// It walks the tree depth-first to discover all nested documents.
func (c *Client) listAllWikiNodesRecursive(ctx context.Context, spaceID string) ([]WikiNode, error) {
	// Start with top-level nodes
	topNodes, err := c.ListWikiNodes(ctx, spaceID, "")
	if err != nil {
		return nil, err
	}

	var allNodes []WikiNode
	var failures []WikiNodeListFailure
	var walk func(nodes []WikiNode)

	walk = func(nodes []WikiNode) {
		for _, node := range nodes {
			allNodes = append(allNodes, node)

			// Recurse into child nodes if this node has children
			if node.HasChild {
				children, err := c.ListWikiNodes(ctx, spaceID, node.NodeToken)
				if err != nil {
					wrappedErr := fmt.Errorf("list children of %s: %w", node.NodeToken, err)
					failures = append(failures, WikiNodeListFailure{
						Node: node,
						Err:  wrappedErr,
					})
					logger.Warnf(ctx, "[Feishu] partial wiki node listing failure: space=%s node=%s err=%v",
						spaceID, node.NodeToken, err)
					continue
				}
				walk(children)
			}
		}
	}

	walk(topNodes)
	if len(failures) > 0 {
		return allNodes, &PartialWikiNodeListError{Failures: failures}
	}

	return allNodes, nil
}

// ListWikiNodesRecursiveFrom returns a wiki node and all descendants below it.
func (c *Client) ListWikiNodesRecursiveFrom(
	ctx context.Context,
	spaceID string,
	nodeToken string,
) ([]WikiNode, error) {
	if nodeToken == "" {
		return c.listAllWikiNodesRecursive(ctx, spaceID)
	}

	root, err := c.GetWikiNode(ctx, spaceID, nodeToken)
	if err != nil {
		return nil, err
	}

	nodes, err := c.listWikiNodeDescendants(ctx, spaceID, root)
	if err != nil {
		return append([]WikiNode{root}, nodes...), err
	}
	return append([]WikiNode{root}, nodes...), nil
}

func (c *Client) listWikiNodeDescendants(
	ctx context.Context,
	spaceID string,
	root WikiNode,
) ([]WikiNode, error) {
	if !root.HasChild {
		return nil, nil
	}

	children, err := c.ListWikiNodes(ctx, spaceID, root.NodeToken)
	if err != nil {
		wrappedErr := fmt.Errorf("list children of %s: %w", root.NodeToken, err)
		logger.Warnf(ctx, "[Feishu] partial wiki node listing failure: space=%s node=%s err=%v",
			spaceID, root.NodeToken, err)
		return nil, &PartialWikiNodeListError{
			Failures: []WikiNodeListFailure{{
				Node: root,
				Err:  wrappedErr,
			}},
		}
	}

	var allNodes []WikiNode
	var failures []WikiNodeListFailure
	var walk func(nodes []WikiNode)

	walk = func(nodes []WikiNode) {
		for _, node := range nodes {
			allNodes = append(allNodes, node)
			if !node.HasChild {
				continue
			}

			grandChildren, err := c.ListWikiNodes(ctx, spaceID, node.NodeToken)
			if err != nil {
				wrappedErr := fmt.Errorf("list children of %s: %w", node.NodeToken, err)
				failures = append(failures, WikiNodeListFailure{
					Node: node,
					Err:  wrappedErr,
				})
				logger.Warnf(ctx, "[Feishu] partial wiki node listing failure: space=%s node=%s err=%v",
					spaceID, node.NodeToken, err)
				continue
			}
			walk(grandChildren)
		}
	}

	walk(children)
	if len(failures) > 0 {
		return allNodes, &PartialWikiNodeListError{Failures: failures}
	}
	return allNodes, nil
}

// getDocumentRawContent retrieves the raw text content of a Feishu docx document.
// This returns plain text (not rich text / block structure).
// Deprecated: prefer ExportAndDownload which preserves formatting.
func (c *Client) getDocumentRawContent(ctx context.Context, documentID string) (string, error) {
	path := fmt.Sprintf("/open-apis/docx/v1/documents/%s/raw_content", documentID)

	var resp docRawContentResponse
	if err := c.doRequest(ctx, "get_document_raw_content", http.MethodGet, path, nil, &resp); err != nil {
		return "", fmt.Errorf("get document raw content: %w", err)
	}

	return resp.Data.Content, nil
}

// Ping verifies the credentials live against Feishu Open Platform.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.RefreshTenantAccessToken(ctx)
	return err
}

// ──────────────────────────────────────────────────────────────────────
// Export task API: export docx/sheet/bitable to downloadable files
//
// Flow:
//  1. POST  /drive/v1/export_tasks             → create export task, get ticket
//  2. GET   /drive/v1/export_tasks/:ticket      → poll until status=0 (success)
//  3. GET   /drive/v1/export_tasks/file/:ticket/download → download file bytes
// ──────────────────────────────────────────────────────────────────────

// createExportTask creates an async export task for a Feishu document.
//   - token:         the obj_token of the document (e.g. docx token, sheet token)
//   - objType:       the Feishu obj_type ("docx", "doc", "sheet", "bitable")
//   - fileExtension: desired output format ("docx", "xlsx", "pdf")
func (c *Client) createExportTask(ctx context.Context, token, objType, fileExtension string) (string, error) {
	body := map[string]string{
		"file_extension": fileExtension,
		"token":          token,
		"type":           objType,
	}

	var resp ExportTaskCreateResponse
	if err := c.doRequest(
		ctx, "create_export_task", http.MethodPost, "/open-apis/drive/v1/export_tasks", body, &resp,
	); err != nil {
		return "", fmt.Errorf("create export task: %w", err)
	}

	return resp.Data.Ticket, nil
}

// getExportTaskStatus polls the status of an export task.
// Returns (fileToken, fileName, error). fileToken is non-empty only when the job succeeds.
// The token parameter is the obj_token of the document being exported (required by the API).
func (c *Client) getExportTaskStatus(
	ctx context.Context,
	ticket string,
	token string,
) (string, string, error) {
	path := fmt.Sprintf("/open-apis/drive/v1/export_tasks/%s?token=%s", ticket, token)

	var resp ExportTaskStatusResponse
	if err := c.doRequest(ctx, "get_export_task_status", http.MethodGet, path, nil, &resp); err != nil {
		return "", "", fmt.Errorf("get export task status: %w", err)
	}

	r := resp.Data.Result
	switch r.JobStatus {
	case 0: // success
		return r.FileToken, r.FileName, nil
	case 1, 2: // initializing, processing
		return "", "", nil // not ready yet
	default:
		return "", "", fmt.Errorf("export task failed: status=%d", r.JobStatus)
	}
}

// downloadExportFile downloads the exported file by its file_token.
// The file_token is returned by getExportTaskStatus when the export job completes.
// The file must be downloaded within 10 minutes of export completion.
func (c *Client) downloadExportFile(ctx context.Context, fileToken string) ([]byte, error) {
	path := fmt.Sprintf("/open-apis/drive/v1/export_tasks/file/%s/download", fileToken)
	return c.downloadExportRanges(ctx, path, feishuExportDownloadPartBytes)
}

// ExportAndDownload is a high-level helper that creates an export task, polls until
// completion, and downloads the resulting file. Returns (fileBytes, fileName, error).
//
// A finite poll budget excludes quota waits; the caller context bounds total time.
func (c *Client) ExportAndDownload(ctx context.Context, objToken, objType string) ([]byte, string, error) {
	// Determine export format
	fileExt, ok := ObjTypeToExportFileExtension[objType]
	if !ok {
		return nil, "", fmt.Errorf("unsupported obj_type for export: %s", objType)
	}

	exportType, ok := ObjTypeToExportType[objType]
	if !ok {
		return nil, "", fmt.Errorf("unsupported obj_type for export: %s", objType)
	}
	return c.exportAndDownload(ctx, objToken, exportType, fileExt)
}

func (c *Client) exportAndDownload(
	ctx context.Context,
	objToken, exportType, fileExt string,
) ([]byte, string, error) {
	// Step 1: create export task
	ticket, err := c.createExportTask(ctx, objToken, exportType, fileExt)
	if err != nil {
		return nil, "", err
	}

	// Keep the same ticket across quota waits rather than exhausting a separate
	// wall-clock deadline while another document's API group is cooling down.
	maxPolls := feishuExportMaxPolls()
	pollInterval := feishuConfiguredDuration("FEISHU_EXPORT_POLL_INTERVAL", defaultFeishuExportPollInterval)
	var fileToken, fileName string

	for poll := 0; poll < maxPolls; poll++ {
		fileToken, fileName, err = c.getExportTaskStatus(ctx, ticket, objToken)
		if err != nil {
			return nil, "", err
		}
		if fileToken != "" {
			break // export ready
		}
		if poll+1 < maxPolls {
			if err := sleepCtx(ctx, pollInterval); err != nil {
				return nil, "", err
			}
		}
	}

	if fileToken == "" {
		return nil, "", &APIError{Category: ErrorCategoryTransient, Operation: "export_poll_budget_exhausted"}
	}

	// Step 3: download file using file_token (NOT ticket)
	data, err := c.downloadExportFile(ctx, fileToken)
	if err != nil {
		return nil, "", err
	}

	// Build a sensible file name
	if fileName == "" {
		fileName = "export" + ExportFileExtToSuffix[fileExt]
	}

	return data, fileName, nil
}

// ──────────────────────────────────────────────────────────────────────
// Drive file download: for "file" type wiki nodes (uploaded PDF/Word/etc.)
// ──────────────────────────────────────────────────────────────────────

// DownloadDriveFile downloads a file from Feishu Drive by its file token.
// Used for wiki nodes with obj_type="file" (user-uploaded PDF, Word, images, etc.).
func (c *Client) DownloadDriveFile(ctx context.Context, fileToken string) ([]byte, error) {
	path := fmt.Sprintf("/open-apis/drive/v1/files/%s/download", fileToken)
	return c.downloadRawBytesOperation(ctx, "download_drive_file", path)
}

// downloadMediaFile downloads embedded media (attachments/images referenced by
// document File/Image blocks) by its media token. Embedded block media live in a
// different token space than standalone Drive files and must use the /medias/
// endpoint rather than /files/.
func (c *Client) downloadMediaFile(ctx context.Context, fileToken string) ([]byte, error) {
	path := fmt.Sprintf("/open-apis/drive/v1/medias/%s/download", url.PathEscape(fileToken))
	return c.downloadRawBytesOperation(ctx, "download_media_file", path)
}

// downloadRawBytes performs an authenticated GET and returns the raw response body.
func (c *Client) downloadRawBytes(ctx context.Context, path string) ([]byte, error) {
	return c.downloadRawBytesOperation(ctx, requestOperation(http.MethodGet, path), path)
}

func (c *Client) downloadRawBytesOperation(ctx context.Context, operation, path string) ([]byte, error) {
	return c.doRequestBytes(ctx, operation, http.MethodGet, path, nil, true, true, maxFeishuDownloadBytes)
}

// ──────────────────────────────────────────────────────────────────────
// Drive (云盘) file listing: for feishu_drive / lark_drive connectors.
// Mirrors the wiki ListWikiNodes / ListWikiNodesRecursiveFrom shape so the
// Drive connector's FetchStream mirrors the wiki connector's. See ADR-0001/0002.
// ──────────────────────────────────────────────────────────────────────

// listDriveFiles lists files in a Drive folder (non-recursive), one page at a
// time. Pass pageToken="" for the first page; the returned nextPageToken is ""
// when there are no more pages. hasMore mirrors the API's has_more field and
// is the authoritative stop signal: nextPageToken can be non-empty even when
// has_more is false.
//
// folderToken == "" is rejected: the root folder is not paginated and does
// not return shortcuts (Feishu API limitation), which would silently drop
// content and risk an unbounded single response. See ADR-0004.
func (c *Client) listDriveFiles(
	ctx context.Context, folderToken, pageToken string,
) ([]DriveFile, string, bool, error) {
	if folderToken == "" {
		return nil, "", false, fmt.Errorf("root folder not supported; specify a concrete folder_token " +
			"(root folder is not paginated and does not return shortcuts)")
	}

	path := "/open-apis/drive/v1/files?folder_token=" + url.QueryEscape(folderToken)
	path += "&page_size=200" // max
	path += "&order_by=EditedTime&direction=DESC"
	if pageToken != "" {
		path += "&page_token=" + url.QueryEscape(pageToken)
	}

	var resp DriveFileListResponse
	if err := c.doRequest(ctx, "list_drive_files", http.MethodGet, path, nil, &resp); err != nil {
		return nil, "", false, fmt.Errorf("list drive files: %w", err)
	}

	logger.Infof(ctx, "[FeishuDrive] listDriveFiles: folder=%s got %d files, has_more=%v",
		folderToken, len(resp.Data.Files), resp.Data.HasMore)
	return resp.Data.Files, resp.Data.NextPageToken, resp.Data.HasMore, nil
}

// GetDriveFolderMeta returns the metadata (name, owner, etc.) of a single Drive
// folder. Used to resolve a root folder's human-readable name - the list API
// only returns the folder's children, not the folder itself.
//
// GET /open-apis/drive/explorer/v2/folder/:folderToken/meta
func (c *Client) GetDriveFolderMeta(ctx context.Context, folderToken string) (driveFolderMetaResponse, error) {
	var resp driveFolderMetaResponse
	if folderToken == "" {
		return resp, fmt.Errorf("root folder not supported; specify a concrete folder_token")
	}
	path := "/open-apis/drive/explorer/v2/folder/" + url.QueryEscape(folderToken) + "/meta"
	if err := c.doRequest(ctx, "get_drive_folder_meta", http.MethodGet, path, nil, &resp); err != nil {
		return resp, fmt.Errorf("get drive folder meta: %w", err)
	}
	return resp, nil
}

// ListDriveFilesAllPages lists every direct child of a folder across all pages.
func (c *Client) ListDriveFilesAllPages(ctx context.Context, folderToken string) ([]DriveFile, error) {
	var all []DriveFile
	pageToken := ""
	seenPageTokens := make(map[string]struct{})
	for {
		files, next, hasMore, err := c.listDriveFiles(ctx, folderToken, pageToken)
		if err != nil {
			return nil, err
		}
		all = append(all, files...)
		if !hasMore {
			break
		}
		if next == "" {
			return nil, fmt.Errorf("feishu drive file pagination missing page token while has_more=true")
		}
		if _, exists := seenPageTokens[next]; exists {
			return nil, fmt.Errorf("feishu drive file pagination repeated page token %q", next)
		}
		seenPageTokens[next] = struct{}{}
		pageToken = next
	}
	return all, nil
}

// ListDriveFilesRecursiveFrom walks a Drive folder subtree depth-first,
// returning all non-folder files. Mirrors ListWikiNodesRecursiveFrom.
//
//   - folder -> recurse (visited is a pure-defensive cycle guard; Drive folders
//     have no shortcut concept so cycles are not expected - see glossary).
//   - shortcut -> expand to its target (target_type is never "folder", verified)
//     and include the target as a regular file. No extra API call: shortcut_info
//     is returned by the list API.
//   - other -> collect.
//
// Partial failures (a sub-folder listing returns an error) are collected into a
// *PartialDriveFileListError and the walk continues, mirroring the wiki
// connector's PartialWikiNodeListError semantics.
func (c *Client) ListDriveFilesRecursiveFrom(ctx context.Context, folderToken string) ([]DriveFile, error) {
	visited := make(map[string]bool)
	var all []DriveFile
	var failures []DriveFileListFailure

	var walk func(folderToken string)
	walk = func(folderToken string) {
		if visited[folderToken] {
			return
		}
		visited[folderToken] = true

		files, err := c.ListDriveFilesAllPages(ctx, folderToken)
		if err != nil {
			wrappedErr := fmt.Errorf("list children of %s: %w", folderToken, err)
			failures = append(failures, DriveFileListFailure{
				FolderToken: folderToken,
				Err:         wrappedErr,
			})
			logger.Warnf(ctx, "[FeishuDrive] partial drive file listing failure: folder=%s err=%v",
				folderToken, err)
			return
		}

		for _, f := range files {
			switch f.Type {
			case "folder":
				walk(f.Token)
			case "shortcut":
				// Expand to target. target_type is never "folder" (verified), so
				// no recursion here - the target is a regular file.
				if f.ShortcutInfo != nil && f.ShortcutInfo.TargetToken != "" {
					expanded := DriveFile{
						Token:        f.ShortcutInfo.TargetToken,
						Name:         f.Name,
						Type:         f.ShortcutInfo.TargetType,
						ParentToken:  f.ParentToken,
						URL:          f.URL,
						CreatedTime:  f.CreatedTime,
						ModifiedTime: f.ModifiedTime,
						OwnerID:      f.OwnerID,
					}
					all = append(all, expanded)
				}
			default:
				all = append(all, f)
			}
		}
	}

	walk(folderToken)
	if len(failures) > 0 {
		return all, &PartialDriveFileListError{Failures: failures}
	}
	return all, nil
}
