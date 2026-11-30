package physicalcall

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type memoryRecorder struct {
	mu         sync.Mutex
	started    []Started
	finished   []Finished
	failStart  bool
	failFinish bool
	headers    []Headers
}

func (r *memoryRecorder) RequestWritten(context.Context, string, time.Time, string) error { return nil }
func (r *memoryRecorder) ResponseHeaders(_ context.Context, h Headers) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.headers = append(r.headers, h)
	return nil
}

func (r *memoryRecorder) Start(_ context.Context, call Started) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failStart {
		return errors.New("synthetic storage unavailable")
	}
	r.started = append(r.started, call)
	return nil
}

func (r *memoryRecorder) Finish(ctx context.Context, call Finished) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if r.failFinish {
		return errors.New("synthetic terminal write failure")
	}
	r.finished = append(r.finished, call)
	return nil
}

func scopeContext(recorder Recorder) context.Context {
	return WithScope(
		context.Background(),
		recorder,
		Metadata{
			TenantID:           1,
			LogicalOperationID: "logical-one",
			ModelID:            "synthetic",
			PromptHash:         "hash-only",
		},
	)
}

func clientFor(server *httptest.Server) *http.Client {
	return &http.Client{Transport: Transport{Base: server.Client().Transport}}
}

func send(ctx context.Context, t *testing.T, client *http.Client, url string) ([]byte, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		url,
		strings.NewReader(`{"prompt":"sensitive fixture prompt"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer synthetic-secret-must-not-enter-ledger")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return io.ReadAll(resp.Body)
}

func TestPhysicalCallRetryAndContinuationAreIndependent(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("X-Request-ID", "provider-synthetic")
		_, _ = io.WriteString(
			w,
			"{\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3,\"prompt_tokens_details\":{\"ca"+
				"ched_tokens\":4}},\"choices\":[{\"message\":{\"content\":\"sensitive fixture response\"}"+
				"}]}",
		)
	}))
	defer server.Close()
	recorder := &memoryRecorder{}
	ctx := scopeContext(recorder)
	client := clientFor(server)
	for _, step := range []struct{ attempt, continuation int }{{1, 0}, {2, 0}, {3, 0}, {1, 1}} {
		if _, err := send(
			WithAttempt(
				ctx,
				step.attempt,
				step.continuation,
			),
			t,
			client,
			server.URL,
		); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 4 || len(recorder.started) != 4 || len(recorder.finished) != 4 {
		t.Fatal("lost physical request")
	}
	seen := map[string]bool{}
	for i, call := range recorder.started {
		if seen[call.PhysicalCallID] || call.Metadata.LogicalOperationID != "logical-one" {
			t.Fatal("physical call deduplicated by logical key")
		}
		seen[call.PhysicalCallID] = true
		result := recorder.finished[i]
		if result.PhysicalCallID != call.PhysicalCallID || !result.BodyComplete || result.Outcome != "http_success" ||
			result.ProviderRequestID != "provider-synthetic" {
			t.Fatal("lost terminal identity")
		}
		if result.Usage.InputTokens == nil || *result.Usage.InputTokens != 12 ||
			result.Usage.CachedInputTokens == nil ||
			*result.Usage.CachedInputTokens != 4 {
			t.Fatal("lost provider usage")
		}
	}
	if recorder.started[3].Metadata.ContinuationNo != 1 || recorder.started[2].Metadata.AttemptNo != 3 {
		t.Fatal("lost retry/continuation")
	}
	raw, _ := json.Marshal([]any{recorder.started, recorder.finished})
	for _, secret := range []string{
		"synthetic-secret-must-not-enter-ledger",
		"sensitive fixture prompt",
		"sensitive fixture response",
	} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("raw private content entered ledger")
		}
	}
}

func TestPhysicalCallStartCommitPrecedesHTTP(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(
		_ http.ResponseWriter,
		_ *http.Request,
	) {
		requests.Add(1)
	}))
	defer server.Close()
	recorder := &memoryRecorder{failStart: true}
	_, err := send(scopeContext(recorder), t, clientFor(server), server.URL)
	if !errors.Is(err, ErrLedgerUnavailable) || requests.Load() != 0 {
		t.Fatal("request escaped without durable start")
	}
}

func TestPhysicalCallErrorResponseUsageIsPreserved(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(429)
		_, _ = io.WriteString(
			w,
			"{\"error\":{\"message\":\"synthetic provider error\"},\"usage\":{\"input_tokens\":9,\"ou"+
				"tput_tokens\":0}}",
		)
	}))
	defer server.Close()
	recorder := &memoryRecorder{}
	if _, err := send(scopeContext(recorder), t, clientFor(server), server.URL); err != nil {
		t.Fatal(err)
	}
	r := recorder.finished[0]
	if r.Outcome != "http_error" || r.HTTPStatus == nil || *r.HTTPStatus != 429 || r.Usage.InputTokens == nil ||
		*r.Usage.InputTokens != 9 ||
		r.Usage.OutputTokens == nil ||
		*r.Usage.OutputTokens != 0 {
		t.Fatal("error response usage lost or measured zero changed to unknown")
	}
}

func TestPhysicalCallTimeoutPersistsAfterCancellation(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// Consume the request body so net/http can observe peer disconnects.
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	recorder := &memoryRecorder{}
	ctx, cancel := context.WithTimeout(scopeContext(recorder), 20*time.Millisecond)
	defer cancel()
	_, err := send(ctx, t, clientFor(server), server.URL)
	if err == nil || len(recorder.finished) != 1 || recorder.finished[0].ErrorClass != "timeout" ||
		recorder.finished[0].Usage.InputTokens != nil {
		t.Fatal("timeout omitted or unknown usage fabricated")
	}
}

func TestPhysicalCallUsageUnknownIsNotZero(t *testing.T) {
	inputs := []string{
		`{}`,
		`{"usage":{"input_tokens":null,"output_tokens":null,` +
			`"input_tokens_details":{"cached_tokens":null}}}`,
		`data: {"usage":{"input_tokens":10}}`,
		`{"usage":{"input_tokens":-1}}`,
	}
	for _, raw := range inputs {
		r := parseUsage([]byte(raw))
		if r.InputTokens != nil || r.OutputTokens != nil || r.CachedInputTokens != nil {
			t.Fatal("unknown/null/invalid usage converted to zero")
		}
	}
	r := parseUsage([]byte("{\"usageMetadata\":{\"promptTokenCount\":10,\"candidatesTokenCount\":2,\"cachedContentTo" +
		"kenCount\":3}}"))
	if r.InputTokens == nil || *r.InputTokens != 10 || r.OutputTokens == nil || *r.OutputTokens != 2 {
		t.Fatal("Google usage omitted")
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPhysicalCallCrashLeavesUnknownDurableStart(t *testing.T) {
	recorder := &memoryRecorder{}
	transport := Transport{
		Base: roundTripperFunc(
			func(*http.Request) (*http.Response, error) { panic("synthetic process termination after dispatch") },
		),
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("fault not injected")
			}
		}()
		req, _ := http.NewRequestWithContext(scopeContext(recorder), "POST", "https://synthetic.invalid", nil)
		_, _ = transport.RoundTrip(req)
	}()
	if len(recorder.started) != 1 || len(recorder.finished) != 0 {
		t.Fatal("crash outcome falsely settled")
	}
}

func TestPhysicalCallFinishFailureRemainsObservable(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(
			func(
				w http.ResponseWriter,
				_ *http.Request,
			) {
				_, _ = io.WriteString(
					w,
					`{"usage":{"input_tokens":8}}`,
				)
			},
		),
	)
	defer server.Close()
	recorder := &memoryRecorder{failFinish: true}
	_, err := send(scopeContext(recorder), t, clientFor(server), server.URL)
	if !errors.Is(err, ErrLedgerUnavailable) || len(recorder.started) != 1 || len(recorder.finished) != 0 {
		t.Fatal("terminal write failure was silently accepted")
	}
}

func TestPhysicalCallEarlyCloseAndConcurrentCalls(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(
			func(
				w http.ResponseWriter,
				_ *http.Request,
			) {
				_, _ = io.WriteString(
					w,
					`{"usage":{"input_tokens":8}}`,
				)
			},
		),
	)
	defer server.Close()
	recorder := &memoryRecorder{}
	client := clientFor(server)
	ctx := scopeContext(recorder)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequestWithContext(ctx, "POST", server.URL, nil)
			resp, err := client.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			_ = resp.Body.Close()
		}()
	}
	wg.Wait()
	if len(recorder.started) != 20 || len(recorder.finished) != 20 {
		t.Fatal("lost concurrent physical calls")
	}
	for _, r := range recorder.finished {
		if r.BodyComplete || r.ResponseHash != "" || r.Usage.InputTokens != nil {
			t.Fatal("unread body reported complete or usage known")
		}
	}
}

func TestPhysicalCallHeadersAreRecordedBeforeResponseConsumption(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Request-ID", "provider-before-consumption")
		_, _ = io.WriteString(w, `{"usage":{"input_tokens":10}}`)
	}))
	defer server.Close()
	recorder := &memoryRecorder{}
	req, _ := http.NewRequestWithContext(
		scopeContext(recorder),
		"POST",
		server.URL,
		strings.NewReader("synthetic"),
	)
	resp, err := clientFor(server).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if len(recorder.headers) != 1 || recorder.headers[0].ProviderRequestID != "provider-before-consumption" ||
		len(recorder.finished) != 0 {
		t.Fatal("headers/Provider ID not durable before body consumption")
	}
}

func TestPhysicalCallPostCloneDoesNotPermitHiddenReplay(t *testing.T) {
	recorder := &memoryRecorder{}
	req, _ := http.NewRequestWithContext(
		scopeContext(recorder),
		"POST",
		"https://synthetic.invalid",
		strings.NewReader("synthetic body"),
	)
	req.Header.Set("Idempotency-Key", "synthetic-replay-test")
	if req.GetBody == nil {
		t.Fatal("fixture is not initially replayable")
	}
	transport := Transport{Base: roundTripperFunc(func(wire *http.Request) (*http.Response, error) {
		if wire.GetBody != nil {
			t.Fatal("POST can be silently replayed under one physical ID")
		}
		body, err := io.ReadAll(wire.Body)
		if err != nil || string(body) != "synthetic body" {
			t.Fatal("request body changed")
		}
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{}`)),
		}, nil
	})}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if req.GetBody == nil {
		t.Fatal("caller's explicit retry/redirect policy was mutated")
	}
}
