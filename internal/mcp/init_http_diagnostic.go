package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/client/transport"
	sdkmcp "github.com/mark3labs/mcp-go/mcp"
)

const (
	maxInitDiagBodyBytes    = 4096
	maxInitDiagPreviewRunes = 240
	minRedactedSecretLen    = 4
)

type initHTTPFailure struct {
	StatusCode  int
	Method      string
	Redirected  bool
	Body        []byte
	SentSecrets []string
}

type initHTTPDiagnostic struct {
	mu      sync.Mutex
	failure *initHTTPFailure
}

func (d *initHTTPDiagnostic) reset() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.failure = nil
	d.mu.Unlock()
}

func (d *initHTTPDiagnostic) record(f initHTTPFailure) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.failure = &f
	d.mu.Unlock()
}

func (d *initHTTPDiagnostic) snapshot() *initHTTPFailure {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failure == nil {
		return nil
	}
	cp := *d.failure
	cp.Body = append([]byte(nil), d.failure.Body...)
	cp.SentSecrets = append([]string(nil), d.failure.SentSecrets...)
	return &cp
}

type (
	initHTTPDiagnosticKey   struct{}
	initDiagnosticTargetKey struct{}
)

func withInitDiagnosticTarget(ctx context.Context, diag *initHTTPDiagnostic) context.Context {
	if diag == nil {
		return ctx
	}
	return context.WithValue(ctx, initDiagnosticTargetKey{}, diag)
}

func initDiagnosticTargetFromContext(ctx context.Context) *initHTTPDiagnostic {
	if ctx == nil {
		return nil
	}
	diag, _ := ctx.Value(initDiagnosticTargetKey{}).(*initHTTPDiagnostic)
	return diag
}

func withInitHTTPDiagnostic(ctx context.Context, diag *initHTTPDiagnostic) context.Context {
	if diag == nil {
		return ctx
	}
	return context.WithValue(ctx, initHTTPDiagnosticKey{}, diag)
}

func initHTTPDiagnosticFromContext(ctx context.Context) *initHTTPDiagnostic {
	if ctx == nil {
		return nil
	}
	diag, _ := ctx.Value(initHTTPDiagnosticKey{}).(*initHTTPDiagnostic)
	return diag
}

type readCloser struct {
	io.Reader
	io.Closer
}

// initDiagnosticTransport peeks bounded 4xx response snippets during MCP
// initialize without altering the stream seen by mcp-go.
type initDiagnosticTransport struct {
	http.RoundTripper
}

func (t *initDiagnosticTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(req)
	if err != nil || resp == nil {
		return resp, err
	}
	diag := initHTTPDiagnosticFromContext(req.Context())
	if diag == nil || resp.StatusCode < http.StatusBadRequest || resp.StatusCode >= http.StatusInternalServerError {
		return resp, nil
	}
	var snippet []byte
	if resp.Body != nil {
		snippet, _ = io.ReadAll(io.LimitReader(resp.Body, maxInitDiagBodyBytes))
		resp.Body = readCloser{
			Reader: io.MultiReader(bytes.NewReader(snippet), resp.Body),
			Closer: resp.Body,
		}
	}
	var sentSecrets []string
	for k, vals := range req.Header {
		if !isSensitiveHeaderName(k) {
			continue
		}
		sentSecrets = append(sentSecrets, vals...)
	}
	diag.record(initHTTPFailure{
		StatusCode:  resp.StatusCode,
		Method:      req.Method,
		Redirected:  req.Response != nil,
		Body:        snippet,
		SentSecrets: sentSecrets,
	})
	return resp, nil
}

var authSchemeTokenRe = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+`)

func isSensitiveHeaderName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	markers := []string{
		"authorization", "auth", "key", "token", "secret", "cookie", "password", "credential",
	}
	for _, marker := range markers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func addSecretVariants(seen map[string]struct{}, raw string) {
	val := strings.TrimSpace(raw)
	if len(val) < minRedactedSecretLen {
		return
	}
	seen[val] = struct{}{}
	if quoted, err := json.Marshal(val); err == nil && len(quoted) >= 2 {
		if escaped := string(quoted[1 : len(quoted)-1]); len(escaped) >= minRedactedSecretLen {
			seen[escaped] = struct{}{}
		}
	}
	lower := strings.ToLower(val)
	for _, prefix := range []string{"bearer ", "basic ", "token "} {
		if strings.HasPrefix(lower, prefix) {
			if tail := strings.TrimSpace(val[len(prefix):]); len(tail) >= minRedactedSecretLen {
				seen[tail] = struct{}{}
			}
		}
	}
}

func collectServiceSecrets(service *types.MCPService, sentSecrets []string) []string {
	seen := make(map[string]struct{})
	for _, raw := range sentSecrets {
		addSecretVariants(seen, raw)
	}
	if service != nil {
		if service.AuthConfig != nil {
			addSecretVariants(seen, service.AuthConfig.APIKey)
			addSecretVariants(seen, service.AuthConfig.Token)
			addSecretVariants(seen, service.AuthConfig.ClientSecret)
			for k, v := range service.AuthConfig.CustomHeaders {
				if isSensitiveHeaderName(k) || len(strings.TrimSpace(v)) >= 8 {
					addSecretVariants(seen, v)
				}
			}
		}
		for k, v := range service.Headers {
			if isSensitiveHeaderName(k) || len(strings.TrimSpace(v)) >= 8 {
				addSecretVariants(seen, v)
			}
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	// Longest first so full "Bearer <tok>" matches before "<tok>".
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && len(out[j]) > len(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func redactInitDiagnosticText(text string, secrets []string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	text = authSchemeTokenRe.ReplaceAllString(text, "$1 [REDACTED]")
	return mcpTextPreview(text, maxInitDiagPreviewRunes)
}

func extractInitErrorDetail(body []byte, secrets []string) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &payload); err == nil {
		if rawErr, ok := payload["error"]; ok {
			var rpcErr struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if json.Unmarshal(rawErr, &rpcErr) == nil && strings.TrimSpace(rpcErr.Message) != "" {
				if rpcErr.Code != 0 {
					return redactInitDiagnosticText(
						fmt.Sprintf("jsonrpc error %d: %s", rpcErr.Code, rpcErr.Message),
						secrets,
					)
				}
				return redactInitDiagnosticText(rpcErr.Message, secrets)
			}
			var errStr string
			if json.Unmarshal(rawErr, &errStr) == nil && strings.TrimSpace(errStr) != "" {
				var desc string
				if rawDesc, ok := payload["error_description"]; ok {
					_ = json.Unmarshal(rawDesc, &desc)
				}
				if strings.TrimSpace(desc) != "" {
					return redactInitDiagnosticText(errStr+": "+desc, secrets)
				}
				return redactInitDiagnosticText(errStr, secrets)
			}
		}
		for _, field := range []string{"message", "detail", "error_description"} {
			if raw, ok := payload[field]; ok {
				var s string
				if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
					return redactInitDiagnosticText(s, secrets)
				}
			}
		}
	}
	return redactInitDiagnosticText(string(trimmed), secrets)
}

type initializeHTTPError struct {
	statusCode int
	method     string
	redirected bool
	detail     string
	cause      error
}

func (e *initializeHTTPError) Error() string {
	statusLabel := fmt.Sprintf("HTTP %d", e.statusCode)
	if text := http.StatusText(e.statusCode); text != "" {
		statusLabel = fmt.Sprintf("HTTP %d %s", e.statusCode, text)
	}
	var b strings.Builder
	b.WriteString("initialize POST rejected with ")
	b.WriteString(statusLabel)
	if e.redirected {
		fmt.Fprintf(&b, " (after redirect; final method %s)", e.method)
	} else if errors.Is(e.cause, transport.ErrLegacySSEServer) &&
		(e.statusCode == http.StatusNotFound || e.statusCode == http.StatusMethodNotAllowed) {
		b.WriteString(" (check endpoint URL or whether the server only supports legacy SSE)")
	}
	if e.detail != "" {
		b.WriteString(": ")
		b.WriteString(e.detail)
	}
	return b.String()
}

func (e *initializeHTTPError) Unwrap() error { return e.cause }

func enrichInitializeError(err error, service *types.MCPService, failure *initHTTPFailure) error {
	if err == nil || failure == nil ||
		failure.StatusCode < http.StatusBadRequest ||
		failure.StatusCode >= http.StatusInternalServerError {
		return err
	}
	if !errors.Is(err, transport.ErrLegacySSEServer) && !errors.Is(err, transport.ErrAuthorizationRequired) {
		return err
	}
	detail := extractInitErrorDetail(failure.Body, collectServiceSecrets(service, failure.SentSecrets))
	return &initializeHTTPError{
		statusCode: failure.StatusCode,
		method:     failure.Method,
		redirected: failure.Redirected,
		detail:     detail,
		cause:      err,
	}
}

var legacyStreamableFallbackVersions = []string{
	sdkmcp.ProtocolVersion20250618,
	sdkmcp.ProtocolVersion20250326,
}

func shouldRetryLegacyStreamableVersion(
	service *types.MCPService, err error, failure *initHTTPFailure,
) bool {
	if service == nil || service.TransportType != types.MCPTransportHTTPStreamable || err == nil {
		return false
	}
	if failure != nil && !failure.Redirected &&
		(failure.StatusCode == http.StatusBadRequest || failure.StatusCode == http.StatusUnprocessableEntity) {
		return true
	}
	var unsupported sdkmcp.UnsupportedProtocolVersionError
	return errors.Is(err, sdkmcp.ErrInvalidParams) || errors.As(err, &unsupported)
}

func setHeaderCaseInsensitive(headers map[string]string, key, value string) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return
	}
	for existing := range headers {
		if strings.EqualFold(existing, trimmed) && existing != trimmed {
			delete(headers, existing)
		}
	}
	headers[trimmed] = value
}
