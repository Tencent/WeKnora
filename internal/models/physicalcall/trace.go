// Package physicalcall records provider HTTP attempts independently of logical
// usage events. It never receives credentials, prompts or document bodies.
package physicalcall

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"time"
)

// Metadata describes the exact logical operation. Hashes are produced by the
// caller from canonical inputs. Empty identifiers mean unavailable, never zero.
type Metadata struct {
	TenantID               uint64   `json:"tenant_id"`
	LogicalOperationID     string   `json:"logical_operation_id"`
	GenerationID           string   `json:"generation_id,omitempty"`
	GenerationOwner        string   `json:"generation_owner,omitempty"`
	ReplayKey              string   `json:"replay_key,omitempty"`
	TaskID                 string   `json:"task_id,omitempty"`
	DocumentIDs            []string `json:"document_ids,omitempty"`
	KnowledgeBaseID        string   `json:"knowledge_base_id,omitempty"`
	WikiPageID             string   `json:"wiki_page_id,omitempty"`
	WikiPageSlug           string   `json:"wiki_page_slug,omitempty"`
	SourceRevision         string   `json:"source_revision,omitempty"`
	SourceContentHash      string   `json:"source_content_hash,omitempty"`
	SourceSetFingerprint   string   `json:"source_set_fingerprint,omitempty"`
	PromptHash             string   `json:"prompt_hash"`
	ContextHash            string   `json:"context_hash"`
	ModelID                string   `json:"model_id"`
	ModelConfigFingerprint string   `json:"model_config_fingerprint"`
	PromptVersion          string   `json:"prompt_version"`
	AttemptNo              int      `json:"attempt_no"`
	ContinuationNo         int      `json:"continuation_no"`
	RecoveryPlanID         string   `json:"recovery_plan_id,omitempty"`
	RecoveryKnowledgeID    string   `json:"recovery_knowledge_id,omitempty"`
	RecoverySourceVersion  string   `json:"recovery_source_version,omitempty"`
	MapStageReceiptKey     string   `json:"map_stage_receipt_key,omitempty"`
}

// Started identifies the durable admission record required before sending HTTP.
type Started struct {
	PhysicalCallID string    `json:"physical_call_id"`
	Metadata       Metadata  `json:"metadata"`
	StartedAt      time.Time `json:"request_started_at"`
}

// Usage distinguishes provider-reported zero from unknown token counts.
type Usage struct {
	InputTokens       *int64 `json:"input_tokens"`
	OutputTokens      *int64 `json:"output_tokens"`
	CachedInputTokens *int64 `json:"cached_input_tokens"`
}

// Finished records a terminal HTTP outcome with nullable provider usage.
type Finished struct {
	PhysicalCallID    string    `json:"physical_call_id"`
	FinishedAt        time.Time `json:"response_received_at"`
	HTTPStatus        *int      `json:"http_status"`
	ProviderRequestID string    `json:"provider_request_id,omitempty"`
	Outcome           string    `json:"outcome"`
	ErrorClass        string    `json:"error_class,omitempty"`
	Usage             Usage     `json:"usage"`
	ResponseHash      string    `json:"response_hash,omitempty"`
	BodyComplete      bool      `json:"body_complete"`
}

// Headers preserves provider identity before response-body consumption.
type Headers struct {
	PhysicalCallID    string
	ReceivedAt        time.Time
	HTTPStatus        int
	ProviderRequestID string
}

// Recorder commits Start before returning and updates Finish by physical ID;
// an unfinished row remains an unknown outcome after a process crash.
type Recorder interface {
	Start(context.Context, Started) error
	RequestWritten(context.Context, string, time.Time, string) error
	ResponseHeaders(context.Context, Headers) error
	Finish(context.Context, Finished) error
}

type (
	scopeKey struct{}
	scope    struct {
		recorder Recorder
		metadata Metadata
	}
)

// WithScope binds a recorder and immutable operation metadata to one request context.
func WithScope(ctx context.Context, recorder Recorder, metadata Metadata) context.Context {
	metadata.DocumentIDs = append([]string(nil), metadata.DocumentIDs...)
	return context.WithValue(ctx, scopeKey{}, scope{recorder, metadata})
}

// MetadataFromContext returns a copy of the operation metadata when present.
func MetadataFromContext(ctx context.Context) (Metadata, bool) {
	s, ok := ctx.Value(scopeKey{}).(scope)
	metadata := s.metadata
	metadata.DocumentIDs = append([]string(nil), metadata.DocumentIDs...)
	return metadata, ok
}

// WithAttempt labels an explicit retry and continuation without reusing an HTTP identity.
func WithAttempt(ctx context.Context, attempt, continuation int) context.Context {
	s, ok := ctx.Value(scopeKey{}).(scope)
	if !ok {
		return ctx
	}
	s.metadata.AttemptNo, s.metadata.ContinuationNo = attempt, continuation
	return context.WithValue(ctx, scopeKey{}, s)
}

// ErrLedgerUnavailable denies model I/O when pre-send auditing cannot be committed.
var ErrLedgerUnavailable = errors.New("physical model call ledger unavailable")

// Transport belongs inside the existing SSRF/source-authority transport, so a
// rejected source does not become a purported provider request. No global state.
type Transport struct{ Base http.RoundTripper }

// RoundTrip records each admitted HTTP attempt through the existing transport.
func (t Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	s, enabled := req.Context().Value(scopeKey{}).(scope)
	if !enabled || s.recorder == nil {
		return base.RoundTrip(req)
	}
	if s.metadata.TenantID == 0 || s.metadata.LogicalOperationID == "" || s.metadata.ModelID == "" {
		return nil, ErrLedgerUnavailable
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, ErrLedgerUnavailable
	}
	started := Started{
		PhysicalCallID: hex.EncodeToString(id[:]),
		Metadata:       s.metadata,
		StartedAt:      time.Now().UTC(),
	}
	if err := s.recorder.Start(req.Context(), started); err != nil {
		if errors.Is(err, ErrRecoveryBudgetExhausted) {
			markRecoveryBudgetDenied(req.Context())
			observeAdmission(req.Context(), ErrRecoveryBudgetExhausted)
		}
		var blocked *ReplayBlockedError
		if errors.As(err, &blocked) {
			observe(req.Context(), Finished{
				PhysicalCallID:    blocked.PhysicalCallID,
				ProviderRequestID: blocked.ProviderRequestID, Outcome: blocked.Outcome,
			}, false)
		} else if errors.Is(err, ErrOutcomeUnknown) {
			observe(req.Context(), Finished{Outcome: "admission_denied"}, false)
		}
		return nil, errors.Join(ErrLedgerUnavailable, err)
	}
	observe(req.Context(), Finished{PhysicalCallID: started.PhysicalCallID, Outcome: "outcome_unknown"}, false)
	wireCtx := httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			class := ""
			if info.Err != nil {
				class = classify(info.Err)
			}
			bounded, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), 3*time.Second)
			defer cancel()
			// A failed marker does not falsify the later response/terminal record.
			// Unknown timestamps remain NULL; a received response proves a request.
			_ = s.recorder.RequestWritten(bounded, started.PhysicalCallID, time.Now().UTC(), class)
		},
	})
	req = req.Clone(wireCtx)
	// Do not let the innermost net/http transport silently replay a POST body
	// under one ledger ID (for example when a vendor adds Idempotency-Key).
	// Only this transport clone loses GetBody; the caller's redirect/retry
	// policy remains intact and each explicit retry gets a new physical ID.
	if req.Method == http.MethodPost && req.Body != nil {
		req.GetBody = nil
	}
	resp, err := base.RoundTrip(req)
	finished := Finished{PhysicalCallID: started.PhysicalCallID}
	if err != nil {
		finished.Outcome, finished.ErrorClass = "transport_failed", classify(err)
		// Only an explicit dial failure proves no HTTP request was sent. A
		// missing WroteRequest callback does not prove absence of partial I/O.
		var network *net.OpError
		var dns *net.DNSError
		notSent := (errors.As(err, &network) && network.Op == "dial") || errors.As(err, &dns)
		if notSent {
			finished.Outcome = "request_not_sent"
		}
		finished.FinishedAt = time.Now().UTC()
		if finishErr := finish(req.Context(), s.recorder, finished); finishErr != nil {
			// Preserve the real network failure's safety classification. The
			// durable start remains unresolved; do not disguise it as a ledger
			// admission failure or turn it into a successful provider response.
			return resp, errors.Join(err, ErrOutcomeUnknown)
		}
		observe(req.Context(), finished, notSent)
		if !notSent {
			return resp, errors.Join(err, ErrOutcomeUnknown)
		}
		return resp, err
	}
	if resp == nil {
		finished.Outcome, finished.ErrorClass = "transport_failed", "protocol_contract"
		finished.FinishedAt = time.Now().UTC()
		_ = finish(req.Context(), s.recorder, finished)
		return nil, ErrLedgerUnavailable
	}
	status := resp.StatusCode
	finished.HTTPStatus = &status
	finished.ProviderRequestID = providerID(resp.Header)
	finished.Outcome = "response_headers_received"
	observe(req.Context(), finished, false)
	bounded, cancel := context.WithTimeout(context.WithoutCancel(req.Context()), 3*time.Second)
	headerErr := s.recorder.ResponseHeaders(
		bounded,
		Headers{
			PhysicalCallID:    started.PhysicalCallID,
			ReceivedAt:        time.Now().UTC(),
			HTTPStatus:        status,
			ProviderRequestID: finished.ProviderRequestID,
		},
	)
	cancel()
	if headerErr != nil {
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil, ErrLedgerUnavailable
	}
	if resp.Body == nil {
		resp.Body = io.NopCloser(strings.NewReader(""))
	}
	resp.Body = &observedBody{
		inner:    resp.Body,
		ctx:      req.Context(),
		recorder: s.recorder,
		result:   finished,
		digest:   sha256.New(),
	}
	return resp, nil
}

func finish(ctx context.Context, recorder Recorder, result Finished) error {
	// Terminal audit writes must survive request cancellation, never unboundedly.
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		err = recorder.Finish(bounded, result)
		if err == nil {
			return nil
		}
		select {
		case <-bounded.Done():
			return errors.Join(err, bounded.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	return err
}

func classify(err error) string {
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var n net.Error
	if errors.As(err, &n) && n.Timeout() {
		return "timeout"
	}
	return "transport"
}

func providerID(h http.Header) string {
	for _, name := range []string{
		"X-Request-Id", "Request-Id", "X-Goog-Request-Id",
		"X-Oneapi-Request-Id", "X-New-Api-Request-Id",
	} {
		v := h.Get(name)
		if len(v) > 0 && len(v) <= 256 && !strings.ContainsAny(v, "\r\n") {
			return v
		}
	}
	return ""
}

// A configured gateway can report its request ID only in a complete error
// envelope. Do not interpret completion IDs or generated model text as request
// IDs, and never persist the surrounding error message or response body.
func gatewayErrorRequestID(status int, raw []byte) string {
	if status < 400 || status > 599 {
		return ""
	}
	var envelope struct {
		RequestID string `json:"request_id"`
		Error     struct {
			RequestID string `json:"request_id"`
			Type      string `json:"type"`
			Message   string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return ""
	}
	for _, value := range []string{envelope.RequestID, envelope.Error.RequestID} {
		if id := boundedBodyRequestID(value); id != "" {
			return id
		}
	}
	if envelope.Error.Type != "new_api_error" {
		return ""
	}
	message := strings.TrimSpace(envelope.Error.Message)
	const marker = "(request id:"
	start := strings.LastIndex(message, marker)
	if start < 0 || !strings.HasSuffix(message, ")") {
		return ""
	}
	return boundedBodyRequestID(strings.TrimSpace(message[start+len(marker) : len(message)-1]))
}

func boundedBodyRequestID(value string) string {
	if len(value) == 0 || len(value) > 256 {
		return ""
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '-' || r == '_' || r == '.' || r == ':' {
			continue
		}
		return ""
	}
	return value
}

const maxUsageBody = 2 << 20

type observedBody struct {
	inner       io.ReadCloser
	ctx         context.Context
	recorder    Recorder
	result      Finished
	digest      hash.Hash
	buffer      []byte
	overflow    bool
	mu          sync.Mutex
	done        bool
	terminalErr error
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, err := b.inner.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if n > 0 && !b.done {
		_, _ = b.digest.Write(p[:n])
		if !b.overflow && len(b.buffer)+n <= maxUsageBody {
			b.buffer = append(b.buffer, p[:n]...)
		} else {
			b.overflow = true
			b.buffer = nil
		}
	}
	if err != nil {
		b.completeLocked(err == io.EOF, err)
	}
	if err == io.EOF && b.terminalErr != nil {
		return n, ErrLedgerUnavailable
	}
	return n, err
}

func (b *observedBody) Close() error {
	err := b.inner.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.completeLocked(false, err)
	return errors.Join(err, b.terminalErr)
}

func (b *observedBody) completeLocked(complete bool, readErr error) {
	if b.done {
		return
	}
	b.done = true
	b.result.FinishedAt = time.Now().UTC()
	b.result.BodyComplete = complete
	b.result.Outcome = "response_incomplete"
	if complete {
		b.result.ResponseHash = hex.EncodeToString(b.digest.Sum(nil))
		b.result.Outcome = "http_success"
		if b.result.HTTPStatus != nil && (*b.result.HTTPStatus < 200 || *b.result.HTTPStatus >= 300) {
			b.result.Outcome = "http_error"
			b.result.ErrorClass = "http_status"
		}
		if !b.overflow {
			b.result.Usage = parseUsage(b.buffer)
			if b.result.ProviderRequestID == "" && b.result.HTTPStatus != nil {
				b.result.ProviderRequestID = gatewayErrorRequestID(*b.result.HTTPStatus, b.buffer)
			}
		}
	} else if readErr != nil {
		b.result.ErrorClass = classify(readErr)
	}
	b.buffer = nil
	b.terminalErr = finish(b.ctx, b.recorder, b.result)
	observe(b.ctx, b.result, b.terminalErr == nil && RetrySafeHTTPError(b.result))
}

// Parse only known integer fields. Never persist the arbitrary provider body.
// SSE is intentionally unknown until a protocol-specific usage event is parsed.
func parseUsage(raw []byte) Usage {
	var envelope struct {
		Usage         map[string]json.RawMessage `json:"usage"`
		UsageMetadata map[string]json.RawMessage `json:"usageMetadata"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return Usage{}
	}
	u := envelope.Usage
	if u == nil {
		u = envelope.UsageMetadata
	}
	get := func(names ...string) *int64 {
		for _, name := range names {
			if raw, ok := u[name]; ok && strings.TrimSpace(string(raw)) != "null" {
				var n int64
				if json.Unmarshal(raw, &n) == nil && n >= 0 {
					return &n
				}
			}
		}
		return nil
	}
	out := Usage{
		InputTokens:  get("prompt_tokens", "input_tokens", "promptTokenCount"),
		OutputTokens: get("completion_tokens", "output_tokens", "candidatesTokenCount"),
		CachedInputTokens: get(
			"prompt_cache_hit_tokens",
			"cache_read_input_tokens",
			"cachedContentTokenCount",
		),
	}
	if out.CachedInputTokens == nil {
		for _, key := range []string{"prompt_tokens_details", "input_tokens_details"} {
			var details map[string]json.RawMessage
			if json.Unmarshal(u[key], &details) == nil && len(details["cached_tokens"]) > 0 &&
				strings.TrimSpace(string(details["cached_tokens"])) != "null" {
				var n int64
				if json.Unmarshal(details["cached_tokens"], &n) == nil && n >= 0 {
					out.CachedInputTokens = &n
					break
				}
			}
		}
	}
	return out
}
