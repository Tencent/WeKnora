package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// AuthFunc stamps credentials onto an outbound request. body is the exact
// bytes being sent so signing vendors can hash them.
type AuthFunc func(req *http.Request, body []byte)

// BearerAuth is the default: Authorization: Bearer <key>.
func BearerAuth(apiKey string) AuthFunc {
	return func(req *http.Request, _ []byte) {
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
	}
}

// HeaderAuth writes the key under an arbitrary header (api-key for Azure,
// x-api-key for Anthropic, x-goog-api-key for Gemini).
func HeaderAuth(header, apiKey string) AuthFunc {
	return func(req *http.Request, _ []byte) {
		if apiKey != "" {
			req.Header.Set(header, apiKey)
		}
	}
}

// NoAuth sends no credentials at all (local deployments).
func NoAuth() AuthFunc { return func(*http.Request, []byte) {} }

// Endpoint is everything a protocol client needs to reach one model.
type Endpoint struct {
	// BaseURL is the vendor root without a trailing slash.
	BaseURL string
	// URL, when set, is the complete request URL and overrides the protocol
	// default of BaseURL + protocol path. Vendors with non-standard paths
	// (Azure deployments, WeKnora Cloud) set it.
	URL string
	// Query is appended to the final URL (Azure api-version).
	Query map[string]string
	// Model is the name sent on the wire; ModelID is WeKnora's own identifier.
	Model   string
	ModelID string
	// Auth stamps credentials; Headers are static extra headers (vendor
	// betas, user-configured custom headers). User headers never override
	// the protocol's own reserved headers.
	Auth    AuthFunc
	Headers map[string]string
	// DeploymentSecretOrigin, when non-empty, pins deployment-injected
	// credentials (DefaultAPIKey when DeploymentAuth is true, and header names
	// in DeploymentHeaderKeys) to this URL origin. newPost re-checks the final
	// parsed request URL immediately before attaching auth/headers so protocol
	// path overrides or URL builders cannot redirect deployment secrets
	// off-origin.
	DeploymentSecretOrigin string
	DeploymentAuth         bool
	DeploymentHeaderKeys   map[string]bool
	// Client is the HTTP client; nil uses the shared SSRF-safe client.
	Client *http.Client
}

// SameURLOrigin reports whether two HTTP(S) URLs share the same scheme,
// lowercase host, and effective port.
func SameURLOrigin(a, b string) bool {
	ua, errA := url.Parse(strings.TrimSpace(a))
	ub, errB := url.Parse(strings.TrimSpace(b))
	if errA != nil || errB != nil {
		return false
	}
	schemeA, schemeB := strings.ToLower(ua.Scheme), strings.ToLower(ub.Scheme)
	hostA, hostB := strings.ToLower(ua.Hostname()), strings.ToLower(ub.Hostname())
	if (schemeA != "http" && schemeA != "https") || schemeA != schemeB || hostA == "" || hostA != hostB {
		return false
	}
	return effectivePort(schemeA, ua.Port()) == effectivePort(schemeB, ub.Port())
}

func effectivePort(scheme, port string) string {
	if port != "" {
		return port
	}
	if scheme == "https" {
		return "443"
	}
	return "80"
}

// Resolve builds the request URL from the endpoint description.
func (e Endpoint) Resolve(defaultPath string) string {
	target := e.URL
	if target == "" {
		target = strings.TrimRight(e.BaseURL, "/") + defaultPath
	}
	if len(e.Query) == 0 {
		return target
	}
	var b strings.Builder
	b.WriteString(target)
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	for k, v := range e.Query {
		b.WriteString(sep)
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(v)
		sep = "&"
	}
	return b.String()
}

func (e Endpoint) httpClient() *http.Client {
	if e.Client != nil {
		return e.Client
	}
	return HTTPClient
}

// NewRequest prepares an authenticated JSON POST. The body is marshalled
// once so signing vendors see exactly what is sent.
func (e Endpoint) NewRequest(ctx context.Context, url string, body any, stream bool) (*http.Request, []byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal request: %w", err)
	}
	req, err := e.newPost(ctx, url, data, "application/json")
	if err != nil {
		return nil, nil, err
	}
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	}
	return req, data, nil
}

// newPost prepares an authenticated POST of an already-encoded body.
func (e Endpoint) newPost(ctx context.Context, url string, data []byte, contentType string) (*http.Request, error) {
	if err := secutils.ValidateURLForSSRF(url); err != nil {
		return nil, fmt.Errorf("endpoint SSRF check failed: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", contentType)
	originAllowed := e.DeploymentSecretOrigin == "" ||
		SameURLOrigin(req.URL.String(), e.DeploymentSecretOrigin)
	if e.Auth != nil && (!e.DeploymentAuth || originAllowed) {
		e.Auth(req, data)
	}
	headers := e.Headers
	if !originAllowed && len(e.DeploymentHeaderKeys) > 0 {
		headers = make(map[string]string, len(e.Headers))
		for k, val := range e.Headers {
			if !e.DeploymentHeaderKeys[k] {
				headers[k] = val
			}
		}
	}
	// The helper skips reserved names so custom headers cannot clobber auth
	// or content negotiation.
	secutils.ApplyCustomHeaders(req, headers)
	// Identity belongs to this call, not the shared model configuration or
	// a per-request UUID. Derived contexts retain it across turns and retries.
	req.Header.Set("User-Agent", "WeKnora")
	req.Header.Del("X-Conversation-ID")
	if sessionID, ok := types.SessionIDFromContext(ctx); ok {
		req.Header.Set("X-Conversation-ID", sessionID)
	}
	return req, nil
}

// Do sends the request and returns the response. Non-2xx responses are
// turned into an error carrying the body so callers surface vendor messages.
func (e Endpoint) Do(req *http.Request) (*http.Response, error) {
	resp, err := e.httpClient().Do(req)
	if err != nil {
		return nil, &TransportError{Op: "send request", Err: err}
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		return nil, &HTTPError{StatusCode: resp.StatusCode, Body: string(body), Header: resp.Header}
	}
	return resp, nil
}

// PostJSON sends one authenticated JSON request and decodes the reply into
// out. It is the whole round-trip for the non-streaming protocols (rerank,
// embeddings), which have no SSE to assemble.
//
// It never returns a nil error with nothing decoded: every failure path —
// marshalling, SSRF, transport, non-2xx, decoding — returns an error, so a
// caller cannot mistake an empty result for a successful empty answer.
func (e Endpoint) PostJSON(ctx context.Context, url string, body, out any) error {
	req, _, err := e.NewRequest(ctx, url, body, false)
	if err != nil {
		return err
	}
	// No LogRequest here: the chat protocols log their own bodies because a
	// prompt is what an operator debugs, while a rerank body is a query plus
	// every candidate chunk. The rerank layer logs a truncated line at Debug
	// instead, so this would have duplicated it at Info.
	return e.roundTrip(req, out)
}

// roundTrip sends a prepared request and decodes a 2xx reply into out.
func (e Endpoint) roundTrip(req *http.Request, out any) error {
	resp, err := e.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := ReadResponseCapped(resp.Body, 0)
	if err != nil {
		// A body over the cap is the vendor answering with something we cannot
		// use, not the network failing. withRetry retries only TransportError,
		// and repeating an oversized reply would bill the request again for the
		// same bytes, so it is returned as-is.
		if errors.Is(err, ErrResponseTooLarge) {
			return err
		}
		// The connection broke before the reply arrived whole: nothing was
		// received, so this is the network failing, not the vendor answering.
		return &TransportError{Op: "read response", Err: err}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// TransportError is a request that never got a whole answer: DNS, connect,
// TLS, a reset or a timeout, while sending or while reading the reply. It is
// the only failure worth sending again.
type TransportError struct {
	// Op is the phase that failed: "send request" or "read response".
	Op  string
	Err error
}

func (e *TransportError) Error() string { return e.Op + ": " + e.Err.Error() }
func (e *TransportError) Unwrap() error { return e.Err }

// HTTPError is a non-2xx vendor reply.
type HTTPError struct {
	StatusCode int
	Body       string
	// Header is the reply's headers, kept so a retry can honour the vendor's
	// Retry-After on a 429 or 503 instead of guessing its own backoff.
	Header http.Header
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("API request failed with status %d: %s", e.StatusCode, e.Body)
}

// RejectedError is a request refused without being sent, because the vendor
// has documented it will not take it: an audio file over its size limit, or
// in a format it does not read. Nothing reached the vendor, so it is the
// request that is wrong and not the service; the type is what lets a caller
// tell the two apart without matching on the message.
type RejectedError struct {
	Reason string
}

func (e *RejectedError) Error() string { return e.Reason }

// ErrEmptyResponse reports a 2xx provider response that decoded cleanly but
// carried no completion choices or candidates. Callers may treat it as a
// transient upstream hiccup while logging the wrapped body snippet.
var ErrEmptyResponse = errors.New("no response from API")

// GatewayError reports a provider or proxy error payload returned inside an
// HTTP 2xx JSON body (for example, {"code": 429, "msg": "..."}). HTTPStatus
// carries the HTTP status equivalent (400-599) when Code encodes one so
// downstream failover, retry, and auth classifiers can act without regexes.
type GatewayError struct {
	Prefix     string
	Code       string
	Message    string
	HTTPStatus int
}

func (e *GatewayError) Error() string {
	prefix := e.Prefix
	if prefix == "" {
		prefix = "API error"
	}
	code := strings.TrimSpace(e.Code)
	msg := strings.TrimSpace(e.Message)
	switch {
	case code != "" && msg != "":
		return fmt.Sprintf("%s (code %s): %s", prefix, code, msg)
	case code != "":
		return fmt.Sprintf("%s (code %s)", prefix, code)
	case msg != "":
		return prefix + ": " + msg
	default:
		return prefix
	}
}

// StatusCode exposes HTTPStatus for callers that inspect typed HTTP status
// providers (such as Wiki authorization checks).
func (e *GatewayError) StatusCode() int {
	if e == nil {
		return 0
	}
	return e.HTTPStatus
}

// ParseGatewayHTTPStatus returns code as an HTTP error status (400-599) when
// it encodes one directly, or 0 otherwise.
func ParseGatewayHTTPStatus(code string) int {
	n, err := strconv.Atoi(strings.TrimSpace(code))
	if err != nil || n < 400 || n >= 600 {
		return 0
	}
	return n
}

// NewGatewayError builds a GatewayError when at least one of code or msg is
// non-empty, populating HTTPStatus when code encodes a 4xx/5xx HTTP status.
func NewGatewayError(prefix, code, msg string) *GatewayError {
	code = strings.TrimSpace(code)
	msg = strings.TrimSpace(msg)
	if code == "" && msg == "" {
		return nil
	}
	return &GatewayError{
		Prefix:     prefix,
		Code:       code,
		Message:    msg,
		HTTPStatus: ParseGatewayHTTPStatus(code),
	}
}

// FormatGatewayCode normalizes JSON string or numeric gateway status codes.
func FormatGatewayCode(raw any) string {
	if raw == nil {
		return ""
	}
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		if v == float64(int64(v)) {
			return fmt.Sprintf("%d", int64(v))
		}
		return fmt.Sprintf("%g", v)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

// IsSuccessGatewayCode reports whether a non-standard gateway code indicates
// success (or absence) rather than an error.
func IsSuccessGatewayCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "", "0", "200", "ok", "success":
		return true
	default:
		return false
	}
}

// IsSuccessGatewayMessage reports whether a non-standard gateway message is
// empty or a benign success sentinel.
func IsSuccessGatewayMessage(msg string) bool {
	switch strings.ToLower(strings.TrimSpace(msg)) {
	case "", "ok", "success", "succeeded":
		return true
	default:
		return false
	}
}

// ExtractErrorText extracts human-readable error text from a string, FastAPI/
// vLLM detail array, or nested error object without failing on structured JSON.
func ExtractErrorText(raw any) string {
	if raw == nil {
		return ""
	}
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if text := firstNonEmptyString(
					ExtractErrorText(m["msg"]), ExtractErrorText(m["message"]),
				); text != "" {
					parts = append(parts, text)
					continue
				}
			}
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				parts = append(parts, strings.TrimSpace(s))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "; ")
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return FormatResponseSnippet(encoded)
	case map[string]any:
		if text := firstNonEmptyString(
			ExtractErrorText(v["message"]),
			ExtractErrorText(v["msg"]),
			ExtractErrorText(v["detail"]),
		); text != "" {
			return text
		}
		encoded, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return FormatResponseSnippet(encoded)
	default:
		return ""
	}
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// ParseGatewayErrorFromRaw inspects top-level non-standard 2xx gateway error
// fields (code/msg/message/err_msg/detail) lazily when a response carries no
// choices/candidates, so structured metadata on normal replies never breaks
// decoding and top-level 401/429/5xx envelopes are not misread as empty bodies.
func ParseGatewayErrorFromRaw(raw []byte, prefix string) *GatewayError {
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil || len(top) == 0 {
		return nil
	}
	code := FormatGatewayCode(top["code"])
	msg := firstNonEmptyString(
		ExtractErrorText(top["message"]),
		ExtractErrorText(top["msg"]),
		ExtractErrorText(top["err_msg"]),
		ExtractErrorText(top["detail"]),
	)
	if IsSuccessGatewayCode(code) && IsSuccessGatewayMessage(msg) {
		return nil
	}
	if IsSuccessGatewayCode(code) {
		code = ""
	}
	return NewGatewayError(prefix, code, msg)
}

const maxResponseSnippetRunes = 256

// FormatResponseSnippet compacts a raw provider body onto a single line and
// bounds it on a UTF-8 rune boundary so empty-response diagnostics stay
// actionable without bloating logs or traces.
func FormatResponseSnippet(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var compacted bytes.Buffer
	if json.Compact(&compacted, trimmed) == nil {
		return TruncateForDebug(compacted.String(), maxResponseSnippetRunes)
	}
	return TruncateForDebug(strings.Join(strings.Fields(string(trimmed)), " "), maxResponseSnippetRunes)
}

// RetryAfter is how long the vendor asked the caller to wait before trying
// again, from the Retry-After header in either of its two forms (delay in
// seconds or an HTTP date). It is zero when the header is absent, malformed
// or already in the past.
func (e *HTTPError) RetryAfter() time.Duration {
	if e == nil {
		return 0
	}
	return parseRetryAfter(e.Header.Get("Retry-After"), time.Now())
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if secs, err := strconv.Atoi(value); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		if d := at.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

// LogRequest emits the standard request log line with image payloads
// compacted so data URIs do not flood the log.
func LogRequest(ctx context.Context, url, model string, body []byte, stream bool) {
	pretty := body
	var buf bytes.Buffer
	if err := json.Indent(&buf, body, "", "  "); err == nil {
		pretty = buf.Bytes()
	}
	logger.Infof(ctx, "[LLM Request] endpoint=%s, model=%s, stream=%v, request:\n%s",
		url, model, stream, secutils.CompactImageDataURLForLog(string(pretty)))
}
