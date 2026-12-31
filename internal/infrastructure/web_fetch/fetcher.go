// Package web_fetch provides a public URL content fetcher with SSRF protection.
package web_fetch

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/chromedp/chromedp"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
)

const (
	// Bound interactive reads; explicit environment overrides remain supported.
	defaultPageFetchTimeout = 30 * time.Second
	pipelineFetchTimeout    = 15 * time.Second
	maxBodySize             = 100 * 1024
	maxAgentBodySize        = 2 * 1024 * 1024
)

// PageFetchTimeout is the shared budget for one agent web_fetch page read.
// The HTTP client, the fetch context, and chromedp all use this value.
// Chromedp's deadline is a child of the fetch context, so the budgets do not add.
//
// WEKNORA_WEB_FETCH_TIMEOUT accepts a Go duration (150s, 3m) or a bare positive
// number of seconds (180), the same pattern as WEKNORA_AGENT_LLM_TIMEOUT.
// Empty, invalid, and non-positive values use defaultPageFetchTimeout.
func PageFetchTimeout() time.Duration {
	value := strings.TrimSpace(os.Getenv("WEKNORA_WEB_FETCH_TIMEOUT"))
	if value == "" {
		return defaultPageFetchTimeout
	}
	timeout, err := time.ParseDuration(value)
	if err != nil {
		// Bare number of seconds, for example "180".
		timeout, err = time.ParseDuration(value + "s")
	}
	if err != nil || timeout <= 0 {
		return defaultPageFetchTimeout
	}
	return timeout
}

// ErrorCode identifies the stage and class of a fetch failure.
type ErrorCode string

// Fetch failure codes distinguish retryable network errors from permanent failures.
const (
	ErrorInvalidURL         ErrorCode = "invalid_url"
	ErrorDNS                ErrorCode = "dns_failed"
	ErrorTimeout            ErrorCode = "connection_timeout"
	ErrorTLS                ErrorCode = "tls_failed"
	ErrorHTTP403            ErrorCode = "http_403"
	ErrorHTTP429            ErrorCode = "http_429"
	ErrorHTTP5xx            ErrorCode = "http_5xx"
	ErrorHTTPStatus         ErrorCode = "http_status"
	ErrorSSRFRejected       ErrorCode = "ssrf_rejected"
	ErrorRedirectRejected   ErrorCode = "redirect_rejected"
	ErrorRead               ErrorCode = "read_failed"
	ErrorHTMLParse          ErrorCode = "html_parse_failed"
	ErrorEmptyContent       ErrorCode = "empty_content"
	ErrorConnection         ErrorCode = "connection_failed"
	ErrorBodyTooLarge       ErrorCode = "body_too_large"
	ErrorUnsupportedContent ErrorCode = "unsupported_content"
	ErrorSnapshotExpired    ErrorCode = "snapshot_expired"
	// ErrorProviderAuth means the fetch provider rejected WeKnora's credentials, not the page.
	ErrorProviderAuth ErrorCode = "provider_auth_failed"
)

// FetchError carries stable, machine-readable failure details.
type FetchError struct {
	Code      ErrorCode
	Retryable bool
	Err       error
}

func (e *FetchError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return string(e.Code)
	}
	return e.Err.Error()
}

func (e *FetchError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ErrorDetails returns stable fields suitable for tool responses and logs.
func ErrorDetails(err error) (ErrorCode, bool, string) {
	if err == nil {
		return "", false, ""
	}
	var fetchErr *FetchError
	if errors.As(err, &fetchErr) {
		return fetchErr.Code, fetchErr.Retryable, fetchErr.Error()
	}
	return ErrorConnection, true, err.Error()
}

// Fetcher fetches and extracts public web pages through an SSRF-safe client.
type Fetcher struct {
	markdown      bool
	client        *http.Client
	timeout       time.Duration
	maxBodySize   int64
	validateURL   func(string) error
	resolveIPs    func(context.Context, string) ([]net.IP, error)
	dialContext   func(context.Context, string, string) (net.Conn, error)
	renderBrowser func(context.Context, pinnedTarget) (string, error)
}

type pinnedTarget struct {
	URL  *url.URL
	Host string
	Port string
	IP   net.IP
}

type httpFetchResult struct {
	body        []byte
	finalURL    string
	contentType string
}

// NewFetcher creates a production fetcher with DNS and redirect SSRF guards.
func NewFetcher() *Fetcher {
	f := newFetcher(PageFetchTimeout(), renderWithChromium)
	f.markdown = true
	f.maxBodySize = maxAgentBodySize
	return f
}

// NewPipelineFetcher creates an HTTP-only fetcher for the chat pipeline.
// It keeps the pre-refactor 15s timeout and does not launch Chromium.
func NewPipelineFetcher() *Fetcher {
	return newFetcher(pipelineFetchTimeout, nil)
}

func newFetcher(timeout time.Duration, renderBrowser func(context.Context, pinnedTarget) (string, error)) *Fetcher {
	config := utils.SSRFSafeHTTPClientConfig{
		Timeout:      timeout,
		MaxRedirects: 10,
	}
	fetcher := &Fetcher{
		timeout:       timeout,
		maxBodySize:   maxBodySize,
		validateURL:   utils.ValidateURLForSSRF,
		resolveIPs:    lookupPublicDNS,
		renderBrowser: renderBrowser,
	}
	transport := utils.NewSSRFSafeTransport(config)
	transport.DialContext = fetcher.pinnedDialContext()
	fetcher.client = utils.NewSSRFSafeHTTPClientWithTransport(config, transport)
	return fetcher
}

// FetchURLContent preserves the existing package-level API for the chat pipeline.
func FetchURLContent(ctx context.Context, rawURL string) (string, error) {
	return NewPipelineFetcher().Fetch(ctx, rawURL)
}

// Fetch downloads a page and returns clean text content.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (string, error) {
	if strings.TrimSpace(rawURL) == "" {
		return "", newFetchError(ErrorInvalidURL, false, "url is empty")
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", newFetchError(ErrorInvalidURL, false, "invalid URL: %v", err)
	}
	if (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Hostname() == "" {
		return "", newFetchError(ErrorInvalidURL, false, "invalid URL format")
	}
	if err := f.validateURL(rawURL); err != nil {
		return "", classifyValidationError(err)
	}

	requestCtx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()
	httpResult, httpErr := f.fetchHTTP(requestCtx, rawURL, parsedURL)
	if httpErr == nil {
		content, parseErr := f.extractContent(httpResult)
		if parseErr != nil && f.markdown {
			return "", parseErr
		}
		requiresBrowser := parseErr == nil && (!f.markdown || isHTMLContent(httpResult.contentType)) &&
			needsBrowserFallback(content, httpResult.body)
		if parseErr == nil && strings.TrimSpace(content) != "" && !requiresBrowser {
			logger.Infof(ctx, "[WebFetch] fetched %s → %d chars", rawURL, len(content))
			return content, nil
		}
		if f.renderBrowser != nil {
			browserURL := firstNonEmpty(httpResult.finalURL, rawURL)
			rendered, browserErr := f.fetchWithBrowser(requestCtx, browserURL)
			if err := timeoutFetchError(browserErr); err != nil {
				return "", err
			}
			if browserErr == nil {
				content, browserParseErr := f.extractContent(&httpFetchResult{
					body: []byte(rendered), finalURL: browserURL, contentType: "text/html",
				})
				if browserParseErr == nil && strings.TrimSpace(content) != "" {
					logger.Infof(ctx, "[WebFetch] rendered %s → %d chars", rawURL, len(content))
					return content, nil
				}
			}
		}
		if parseErr != nil {
			return "", parseErr
		}
		if strings.TrimSpace(content) == "" || requiresBrowser {
			return "", newFetchError(ErrorEmptyContent, false, "page contains no readable text")
		}
		return content, nil
	}

	if f.renderBrowser != nil && canRenderAfterHTTPError(httpErr) {
		rendered, browserErr := f.fetchWithBrowser(requestCtx, rawURL)
		if err := timeoutFetchError(browserErr); err != nil {
			return "", err
		}
		if browserErr == nil {
			content, browserParseErr := f.extractContent(&httpFetchResult{
				body: []byte(rendered), finalURL: rawURL, contentType: "text/html",
			})
			if browserParseErr == nil && strings.TrimSpace(content) != "" {
				logger.Infof(ctx, "[WebFetch] rendered %s → %d chars", rawURL, len(content))
				return content, nil
			}
		}
	}
	return "", httpErr
}

func (f *Fetcher) fetchHTTP(ctx context.Context, rawURL string, parsedURL *url.URL) (*httpFetchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, newFetchError(ErrorInvalidURL, false, "invalid URL: %v", err)
	}
	setBrowserHeaders(req, parsedURL)
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, classifyRequestError(err)
	}
	defer resp.Body.Close()
	success := resp.StatusCode == http.StatusOK
	if f.markdown {
		success = resp.StatusCode >= 200 && resp.StatusCode < 300
	}
	if !success {
		return nil, classifyHTTPStatus(resp.StatusCode, resp.Status)
	}
	readLimit := f.maxBodySize
	if f.markdown {
		readLimit++
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, readLimit))
	if err != nil {
		return nil, newFetchError(ErrorRead, true, "read failed: %v", err)
	}
	if f.markdown && int64(len(body)) > f.maxBodySize {
		return nil, newFetchError(ErrorBodyTooLarge, false, "page exceeds the %d byte download limit", f.maxBodySize)
	}
	rawContentType := resp.Header.Get("Content-Type")
	contentType, _, _ := mime.ParseMediaType(rawContentType)
	if contentType == "" {
		contentType, _, _ = mime.ParseMediaType(http.DetectContentType(body))
	}
	if isHTMLContent(contentType) {
		body = decodeHTMLBody(body, rawContentType)
	}
	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	return &httpFetchResult{body: body, finalURL: finalURL, contentType: contentType}, nil
}

// decodeHTMLBody converts an HTML body to UTF-8 when the page declares a
// different charset through a BOM, the Content-Type header, or a <meta> tag.
// Valid UTF-8 and undeclared bodies are returned unchanged: the HTML default
// (windows-1252) would corrupt undeclared UTF-8 pages with an ASCII-only head.
func decodeHTMLBody(body []byte, contentType string) []byte {
	if utf8.Valid(body) {
		return body
	}
	enc, name, certain := charset.DetermineEncoding(body, contentType)
	if enc == encoding.Nop || (!certain && name == "windows-1252") {
		return body
	}
	decoded, err := enc.NewDecoder().Bytes(body)
	if err != nil {
		return body
	}
	return decoded
}

func (f *Fetcher) pinnedDialContext() func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("invalid address %s: %w", address, err)
		}
		if utils.IsSystemProxy(address) || utils.IsSSRFWhitelistedByName(host) {
			return (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, address)
		}
		// Whitelist-only mode refuses a non-whitelisted name before the
		// lookup (#3378).
		if err := utils.CheckDialWhitelistOnly(host); err != nil {
			return nil, fmt.Errorf("connection blocked: %w", err)
		}
		ips, err := f.resolveIPs(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("DNS resolution failed for %s: %w", host, err)
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("DNS resolution failed: no addresses for %s", host)
		}
		if err := utils.ValidateSSRFResolvedIPs(host, port, ips); err != nil {
			return nil, fmt.Errorf("connection blocked: %w", err)
		}
		// Try validated addresses without a second DNS lookup. A broken IPv6 route
		// must not prevent reaching the same public host over IPv4.
		var lastErr error
		for _, ip := range ips {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			dial := f.dialContext
			if dial == nil {
				dial = (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext
			}
			conn, err := dial(dialCtx, network, net.JoinHostPort(ip.String(), port))
			cancel()
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

func (f *Fetcher) fetchWithBrowser(ctx context.Context, rawURL string) (string, error) {
	target, err := f.resolvePinnedTarget(ctx, rawURL)
	if err != nil {
		return "", err
	}
	return f.renderBrowser(ctx, target)
}

func (f *Fetcher) resolvePinnedTarget(ctx context.Context, rawURL string) (pinnedTarget, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return pinnedTarget{}, newFetchError(ErrorInvalidURL, false, "invalid URL: %v", err)
	}
	port := parsedURL.Port()
	if port == "" {
		port = "443"
		if parsedURL.Scheme == "http" {
			port = "80"
		}
	}
	// Whitelist-only mode refuses a host outside the whitelist before the
	// lookup (#3378); a whitelisted one is still resolved to pin the render.
	if err := utils.CheckSSRFWhitelistOnly(parsedURL.Hostname()); err != nil {
		return pinnedTarget{}, newFetchError(ErrorSSRFRejected, false, "%w", err)
	}
	ips, err := f.resolveIPs(ctx, parsedURL.Hostname())
	if err != nil {
		return pinnedTarget{}, newFetchError(ErrorDNS, true, "DNS lookup failed for %s: %v", parsedURL.Hostname(), err)
	}
	if len(ips) == 0 {
		return pinnedTarget{}, newFetchError(ErrorDNS, true, "DNS lookup returned no addresses for %s", parsedURL.Hostname())
	}
	if !utils.IsSSRFWhitelistedByName(parsedURL.Hostname()) {
		if err := utils.ValidateSSRFResolvedIPs(parsedURL.Hostname(), port, ips); err != nil {
			return pinnedTarget{}, newFetchError(ErrorSSRFRejected, false, "%w", err)
		}
	}
	return pinnedTarget{URL: parsedURL, Host: parsedURL.Hostname(), Port: port, IP: ips[0]}, nil
}

func lookupPublicDNS(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

func renderWithChromium(ctx context.Context, target pinnedTarget) (string, error) {
	proxyAddr, closeProxy, err := startChromiumSSRFProxy(ctx)
	if err != nil {
		return "", fmt.Errorf("chromium ssrf proxy failed: %w", err)
	}
	defer closeProxy()

	mappedIP := target.IP.String()
	if target.IP.To4() == nil {
		mappedIP = "[" + mappedIP + "]"
	}
	hostRule := fmt.Sprintf("MAP %s %s, MAP * ~NOTFOUND", target.Host, mappedIP)
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("proxy-server", "http://"+proxyAddr),
		chromedp.Flag("proxy-bypass-list", "<-loopback>"),
		chromedp.Flag("host-resolver-rules", hostRule),
		chromedp.Flag("headless", true),
		chromedp.Flag("disable-setuid-sandbox", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
	)
	allocatorCtx, cancelAllocator := chromedp.NewExecAllocator(ctx, opts...)
	defer cancelAllocator()
	browserCtx, cancelBrowser := chromedp.NewContext(allocatorCtx)
	defer cancelBrowser()
	// Child of the fetch context: a full PageFetchTimeout here cannot outlive
	// the parent budget, so HTTP and chromedp share one deadline instead of stacking.
	browserCtx, cancelTimeout := context.WithTimeout(browserCtx, PageFetchTimeout())
	defer cancelTimeout()
	var html string
	if err := chromedp.Run(browserCtx,
		chromedp.Navigate(target.URL.String()),
		chromedp.WaitReady("body", chromedp.ByQuery),
		chromedp.OuterHTML("html", &html),
	); err != nil {
		return "", fmt.Errorf("chromium render failed: %w", err)
	}
	if len(html) > maxAgentBodySize {
		return "", newFetchError(ErrorBodyTooLarge, false, "rendered page exceeds download limit")
	}
	return html, nil
}

func needsBrowserFallback(content string, html []byte) bool {
	trimmed := strings.TrimSpace(strings.ToLower(content))
	if trimmed == "" || strings.Contains(trimmed, "enable javascript") || strings.Contains(trimmed, "loading...") {
		return true
	}
	if len([]rune(trimmed)) >= 200 {
		return false
	}
	lowerHTML := strings.ToLower(string(html))
	hasAppRoot := strings.Contains(lowerHTML, `id="app"`) || strings.Contains(lowerHTML, `id='app'`) ||
		strings.Contains(lowerHTML, `id="root"`) || strings.Contains(lowerHTML, `id='root'`)
	return hasAppRoot && strings.Contains(lowerHTML, "<script")
}

func canRenderAfterHTTPError(err error) bool {
	code, _, _ := ErrorDetails(err)
	return code == ErrorHTTP403 || code == ErrorEmptyContent
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func setBrowserHeaders(req *http.Request, parsedURL *url.URL) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8,en-GB;q=0.7,en-US;q=0.6")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Pragma", "no-cache")
	req.Header.Set("Sec-Ch-Ua", `"Chromium";v="131", "Not_A Brand";v="24"`)
	req.Header.Set("Sec-Ch-Ua-Mobile", "?0")
	req.Header.Set("Sec-Ch-Ua-Platform", `"macOS"`)
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Site", "none")
	req.Header.Set("Sec-Fetch-User", "?1")
	req.Header.Set("Upgrade-Insecure-Requests", "1")
	req.Header.Set("Referer", parsedURL.Scheme+"://"+parsedURL.Hostname()+"/")
}

func classifyHTTPStatus(statusCode int, status string) error {
	switch {
	case statusCode == http.StatusForbidden:
		return newFetchError(ErrorHTTP403, false, "HTTP %s", status)
	case statusCode == http.StatusTooManyRequests:
		return newFetchError(ErrorHTTP429, true, "HTTP %s", status)
	case statusCode >= http.StatusInternalServerError:
		return newFetchError(ErrorHTTP5xx, true, "HTTP %s", status)
	default:
		return newFetchError(ErrorHTTPStatus, false, "HTTP %s", status)
	}
}

func classifyValidationError(err error) error {
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "dns resolution failed") || strings.Contains(message, "dns lookup failed") {
		return newFetchError(ErrorDNS, true, "DNS lookup failed: %v", err)
	}
	return newFetchError(ErrorSSRFRejected, false, "URL rejected: %v", err)
}

func timeoutFetchError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return newFetchError(ErrorTimeout, true, "fetch timed out: %v", err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return newFetchError(ErrorTimeout, true, "fetch timed out: %v", err)
	}
	return nil
}

func classifyRequestError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return newFetchError(ErrorTimeout, true, "fetch timed out: %v", err)
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return newFetchError(ErrorDNS, true, "DNS lookup failed: %v", err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return newFetchError(ErrorTimeout, true, "fetch timed out: %v", err)
	}
	var unknownAuthority x509.UnknownAuthorityError
	var certificateInvalid x509.CertificateInvalidError
	var hostnameError x509.HostnameError
	var recordHeaderError tls.RecordHeaderError
	if errors.As(err, &unknownAuthority) || errors.As(err, &certificateInvalid) ||
		errors.As(err, &hostnameError) || errors.As(err, &recordHeaderError) {
		return newFetchError(ErrorTLS, false, "TLS validation failed: %v", err)
	}
	if errors.Is(err, utils.ErrSSRFRedirectBlocked) {
		return newFetchError(ErrorRedirectRejected, false, "redirect rejected: %v", err)
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		redirectMessage := strings.ToLower(urlErr.Err.Error())
		if strings.Contains(redirectMessage, "redirect") || strings.Contains(redirectMessage, "stopped after") {
			return newFetchError(ErrorRedirectRejected, false, "redirect rejected: %v", err)
		}
	}

	message := strings.ToLower(err.Error())
	if strings.Contains(message, "dns resolution failed") || strings.Contains(message, "dns lookup failed") {
		return newFetchError(ErrorDNS, true, "DNS lookup failed: %v", err)
	}
	if strings.Contains(message, "connection blocked:") {
		return newFetchError(ErrorSSRFRejected, false, "URL rejected: %v", err)
	}
	if strings.Contains(message, "certificate") || strings.Contains(message, "tls") {
		return newFetchError(ErrorTLS, false, "TLS validation failed: %v", err)
	}
	return newFetchError(ErrorConnection, true, "fetch failed: %v", err)
}

func newFetchError(code ErrorCode, retryable bool, format string, args ...interface{}) error {
	return &FetchError{Code: code, Retryable: retryable, Err: fmt.Errorf(format, args...)}
}

func htmlToText(html string) (string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		fallback := stripTags(html)
		if fallback == "" {
			return "", newFetchError(ErrorHTMLParse, false, "HTML parse failed: %v", err)
		}
		return fallback, nil
	}
	doc.Find("script, style, nav, footer, header, iframe, noscript, svg, img").Remove()

	var builder strings.Builder
	doc.Find("body").Each(func(_ int, selection *goquery.Selection) {
		builder.WriteString(selection.Text())
	})
	lines := strings.Split(builder.String(), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	return strings.Join(cleaned, "\n"), nil
}

func stripTags(html string) string {
	var builder strings.Builder
	inTag := false
	for _, char := range html {
		switch char {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				builder.WriteRune(char)
			}
		}
	}
	return strings.TrimSpace(builder.String())
}

func isHTMLContent(contentType string) bool {
	return contentType == "text/html" || contentType == "application/xhtml+xml"
}

func (f *Fetcher) extractContent(result *httpFetchResult) (string, error) {
	if !f.markdown {
		return htmlToText(string(result.body))
	}
	if isHTMLContent(result.contentType) {
		return htmlToMarkdown(string(result.body), result.finalURL)
	}
	if strings.HasPrefix(result.contentType, "text/") ||
		result.contentType == "application/json" || result.contentType == "application/xml" ||
		strings.HasSuffix(result.contentType, "+json") || strings.HasSuffix(result.contentType, "+xml") {
		if !utf8.Valid(result.body) || strings.ContainsRune(string(result.body), 0) {
			return "", newFetchError(ErrorUnsupportedContent, false, "page is not UTF-8 text")
		}
		return strings.TrimSpace(string(result.body)), nil
	}
	return "", newFetchError(ErrorUnsupportedContent, false,
		"unsupported page content type: %s; use an appropriate document reader", result.contentType)
}
