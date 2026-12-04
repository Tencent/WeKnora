package feishusafety

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/utils"
)

// Transport surrounds the existing SSRF-safe transport, preserving its DNS,
// redirect and address protections. Each underlying retry is admitted separately.
type Transport struct {
	Base      http.RoundTripper
	Embedding bool
	// BackgroundModel shares cluster request/concurrency budgets for marked
	// candidate OCR/VLM calls. Image token use is not claimed as embedding TPM.
	BackgroundModel bool
	retrySleep      func(context.Context, time.Duration) error
	retryJitter     func() time.Duration
}

func trip(g *Guard, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = g.Trip(ctx, reason)
}

// A caller may cancel one source after a claim/version failure or an explicit
// task cancellation. That must drain this request without disabling unrelated
// sources. Deadlines and errors not caused by that caller remain fail-closed.
// Reasons are fixed categories; never include URLs, response bodies or errors.
func tripRequestFailure(caller context.Context, g *Guard, err error, embedding bool, phase string) {
	// This exact internal sentinel is a local audit-store admission failure,
	// never evidence that source authority, Redis or the provider has failed.
	// Real network failures retain their original errors, including when an
	// audit terminal write also failed. Do not stop independent sources here.
	if err == physicalcall.ErrLedgerUnavailable {
		return
	}
	if g.localClosed.Load() ||
		(errors.Is(err, context.Canceled) && errors.Is(caller.Err(), context.Canceled)) {
		return
	}
	family, category := "feishu", "io_failure"
	if embedding {
		family = "embedding"
	}
	var networkError net.Error
	deadline, hasDeadline := caller.Deadline()
	deadlineExpired := hasDeadline && !time.Now().Before(deadline)
	timedOut := errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &networkError) && networkError.Timeout()) ||
		((errors.Is(caller.Err(), context.DeadlineExceeded) || deadlineExpired) &&
			!errors.Is(err, io.ErrUnexpectedEOF))
	retryableDisconnect := errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) ||
		(phase == "headers" && errors.Is(err, io.EOF))
	policyRejected := phase == "headers" && errors.Is(err, utils.ErrSSRFRequestRejected)
	if g.ProviderFailuresIsolated() {
		if timedOut {
			category = "timeout"
		}
		g.recordProviderFailure(caller, family+"_"+phase+"_"+category, "")
		return
	}
	if !embedding && (timedOut || retryableDisconnect || policyRejected) {
		// Source HTTP timeouts belong to the existing connector's bounded
		// retry/backoff, including a reset while downloading the response body.
		// The original read error reaches the connector: partial bytes are never
		// promoted to a successful download. Unexpected EOF and unknown read
		// failures keep their independent global-stop classification below.
		// A healthy shared gate is required even for this local classification.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(caller), 200*time.Millisecond)
		defer cancel()
		if err := g.Check(ctx); err != nil && !errors.Is(err, ErrSourceAdmissionChanged) &&
			!errors.Is(err, ErrControlTemporarilyUnavailable) {
			reason := "timeout"
			if !timedOut {
				reason = "transient"
			}
			if policyRejected {
				reason = "target_rejected"
			}
			trip(g, "feishu_"+phase+"_"+reason+"_state_unconfirmed")
		}
		return
	}
	switch {
	case timedOut:
		category = "timeout"
	case errors.Is(err, io.ErrUnexpectedEOF):
		category = "unexpected_eof"
	case errors.Is(err, context.Canceled):
		category = "canceled_without_caller"
	}
	trip(g, family+"_"+phase+"_"+category)
}

// RoundTrip owns the only retry budget for marked Embedding 429 responses.
// A terminal failure latches the gate, so protocol transport retries cannot
// generate additional network attempts. Each retry reacquires all wire budgets.
func (t Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Protocol-owned reservations also own retry/queue waits, outside Client.Do.
	if t.Embedding && Scoped(req.Context()) && hasReservation(req.Context()) {
		return t.roundTripAttempt(req)
	}
	if !t.Embedding || !Scoped(req.Context()) {
		return t.roundTripAttempt(req)
	}
	if req.Body == nil {
		return nil, ErrClosed
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, 64*1024*1024+1))
	_ = req.Body.Close()
	if err != nil || len(raw) > 64*1024*1024 {
		return nil, ErrClosed
	}
	var waited time.Duration
	for attempt := 0; attempt < 3; attempt++ {
		wire := req.Clone(req.Context())
		wire.Body = io.NopCloser(bytes.NewReader(raw))
		resp, err := t.roundTripAttempt(wire)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 429 {
			return resp, nil
		}
		g := Default()
		if attempt == 2 {
			return nil, providerRetryFailure(req.Context(), g, "embedding_429_retries_exhausted")
		}
		delay := time.Second << attempt
		jitter := time.Duration(rand.Int64N(int64(100 * time.Millisecond)))
		if t.retryJitter != nil {
			jitter = t.retryJitter()
		}
		delay += jitter
		if value := resp.Header.Get("Retry-After"); value != "" {
			var after time.Duration
			if seconds, parseErr := strconv.ParseInt(value, 10, 64); parseErr == nil && seconds >= 0 {
				if seconds > 30 {
					after = 31 * time.Second
				} else {
					after = time.Duration(seconds) * time.Second
				}
			} else if date, parseErr := http.ParseTime(value); parseErr == nil {
				after = time.Until(date)
			} else {
				return nil, providerRetryFailure(req.Context(), g, "embedding_retry_after_unknown")
			}
			if after > delay {
				delay = after
			}
		}
		if waited+delay > 30*time.Second {
			return nil, providerRetryFailure(req.Context(), g, "embedding_retry_wait_exceeded")
		}
		waited += delay
		if t.retrySleep != nil {
			err = t.retrySleep(req.Context(), delay)
		} else {
			err = waitPermit(req.Context(), g, delay)
		}
		if err != nil {
			if req.Context().Err() == nil && !errors.Is(err, ErrSourceAdmissionChanged) {
				_ = providerRetryFailure(req.Context(), g, "embedding_retry_state_unavailable")
			}
			return nil, err
		}
	}
	return nil, ErrClosed
}

func waitPermit(ctx context.Context, g *Guard, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := g.Check(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return g.Check(ctx)
		case <-ticker.C:
		}
	}
}

func (t Transport) roundTripAttempt(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	if !Scoped(req.Context()) {
		return base.RoundTrip(req)
	}
	req = req.WithContext(context.WithValue(req.Context(), recoveryOutboundKey{}, true))
	g := Default()
	if err := g.Check(req.Context()); err != nil {
		return nil, err
	}
	release := func() {}
	if t.BackgroundModel && !t.Embedding {
		var err error
		release, err = g.begin(req.Context(), 0)
		if err != nil {
			return nil, err
		}
	}
	if t.Embedding {
		if !strings.EqualFold(req.URL.Host, g.config.EndpointHost) {
			trip(g, "embedding_endpoint_mismatch")
			return nil, ErrClosed
		}
		if req.Body == nil {
			return nil, fmt.Errorf("%w: missing embedding body", ErrClosed)
		}
		raw, err := io.ReadAll(io.LimitReader(req.Body, 64*1024*1024+1))
		_ = req.Body.Close()
		if err != nil || len(raw) > 64*1024*1024 {
			return nil, fmt.Errorf("%w: unreadable embedding body", ErrClosed)
		}
		req = req.Clone(req.Context())
		req.Body = io.NopCloser(bytes.NewReader(raw))
		var payload struct {
			Input json.RawMessage `json:"input"`
		}
		if err = json.Unmarshal(raw, &payload); err != nil {
			return nil, fmt.Errorf("%w: invalid embedding body", ErrClosed)
		}
		var inputs []string
		if err = json.Unmarshal(payload.Input, &inputs); err != nil {
			var single string
			if err = json.Unmarshal(payload.Input, &single); err != nil {
				return nil, fmt.Errorf("%w: unsupported token input", ErrClosed)
			}
			inputs = []string{single}
		}
		if len(inputs) == 0 || len(inputs) > 20 {
			return nil, fmt.Errorf("%w: empty embedding input", ErrClosed)
		}
		tokens := 0
		for _, input := range inputs {
			tokens += len(input) + g.config.TokenOverhead
		}
		var reserved bool
		release, reserved, err = consumeReservation(req.Context(), g, inputs)
		if !reserved {
			release, err = g.begin(req.Context(), tokens)
		}
		if err != nil {
			return nil, embeddingAdmissionFailure(req.Context(), g, err, "embedding_budget_or_state_unavailable")
		}
	}
	caller := req.Context()
	ctx, cancelCause := context.WithCancelCause(caller)
	cancel := func() { cancelCause(context.Canceled) }
	req = req.Clone(ctx)
	done := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(done); cancel(); release() }) }
	// Controller/Redis loss cancels requests already in transport or body reads.
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				checkCtx, checkCancel := context.WithTimeout(ctx, 200*time.Millisecond)
				checked := make(chan error, 1)
				go func() { checked <- g.Check(checkCtx) }()
				var err error
				select {
				case err = <-checked:
				case <-checkCtx.Done():
					err = checkCtx.Err()
				}
				timedOut := errors.Is(checkCtx.Err(), context.DeadlineExceeded)
				checkCancel()
				if err != nil {
					if errors.Is(err, ErrControlTemporarilyUnavailable) {
						cancelCause(ErrControlTemporarilyUnavailable)
					} else if errors.Is(err, ErrSourceAdmissionChanged) {
						cancelCause(ErrSourceAdmissionChanged)
					} else if (timedOut || errors.Is(err, errSourceProbeFailed)) && ctx.Err() == nil {
						// An unavailable source probe must still cancel this request,
						// but is not proof that every source lost its controller.
						// This request passed full admission before sending; recheck
						// its exact distributed policy, stop latch and permit atomically.
						control, cancelControl := context.WithTimeout(ctx, 200*time.Millisecond)
						controlErr := g.checkRuntime(control, true)
						cancelControl()
						if errors.Is(controlErr, ErrControlTemporarilyUnavailable) {
							cancelCause(ErrControlTemporarilyUnavailable)
						} else if controlErr == nil {
							cancelCause(ErrSourceValidationUnavailable)
						} else {
							cancelCause(ErrClosed)
						}
					} else {
						cancelCause(ErrClosed)
					}
					return
				}
			}
		}
	}()
	resp, err := base.RoundTrip(req)
	if err != nil {
		denial := canceledAdmission(ctx)
		finish()
		if denial != nil {
			return nil, canceledAdmissionError(g, denial)
		}
		if t.Embedding && embeddingHeaderTimeoutIsLocal(caller, g, err) {
			recordEmbeddingHeaderTimeout(caller)
			return nil, fmt.Errorf("%w: %w", ErrEmbeddingTemporarilyUnavailable, err)
		}
		tripRequestFailure(caller, g, err, t.Embedding, "headers")
		return nil, err
	}
	if t.Embedding && resp.StatusCode == 429 {
		_ = resp.Body.Close()
		finish()
		resp.Body = http.NoBody
		return resp, nil
	}
	if g.ProviderFailuresIsolated() && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		t.tripHTTP(g, req, resp) // audited local failure; original SDK status survives
		if resp.Body == nil {
			finish()
		} else {
			resp.Body = &guardedBody{
				ReadCloser: resp.Body, finish: finish, guard: g, caller: caller, execution: ctx,
				embedding: t.Embedding, sourceHTTP: !t.Embedding && !t.BackgroundModel,
			}
		}
		return resp, nil
	}
	// Source refusals and known provider availability faults belong to the
	// connector's bounded retries or the document failure path. Preserve the
	// status/body without publishing it or stopping independent sources. Model
	// image calls have the same per-document isolation; embedding accounting
	// retains its separate fail-closed contract below.
	if !t.Embedding && (resp.StatusCode == http.StatusBadRequest ||
		resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusRequestTimeout ||
		resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode >= 500 && resp.StatusCode <= 599)) {
		if resp.Body == nil {
			finish()
		} else {
			resp.Body = &guardedBody{
				ReadCloser: resp.Body, finish: finish, guard: g, caller: caller, execution: ctx, embedding: t.Embedding,
				sourceHTTP: !t.Embedding && !t.BackgroundModel,
			}
		}
		return resp, nil
	}
	// Fail closed for all non-2xx, including quota errors not expressed as 429.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		finish()
		t.tripHTTP(g, req, resp)
		return nil, ErrClosed
	}
	if resp.Body == nil {
		finish()
		return resp, nil
	}
	resp.Body = &guardedBody{
		ReadCloser: resp.Body, finish: finish, guard: g, caller: caller, execution: ctx, embedding: t.Embedding,
		sourceHTTP: !t.Embedding && !t.BackgroundModel,
	}
	return resp, nil
}

// The base transport has returned and finish has closed the local request and
// released its slot. No response or vectors are accepted. Keep the RPM/TPM
// charge and require the exact shared fence before treating this as retryable.
func embeddingHeaderTimeoutIsLocal(caller context.Context, g *Guard, err error) bool {
	var networkError net.Error
	deadline, hasDeadline := caller.Deadline()
	expired := errors.Is(caller.Err(), context.DeadlineExceeded) ||
		(hasDeadline && !time.Now().Before(deadline) && !errors.Is(err, io.ErrUnexpectedEOF))
	timedOut := errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &networkError) && networkError.Timeout()) || expired
	if !timedOut {
		return false
	}
	if g == nil || g.localClosed.Load() || errors.Is(caller.Err(), context.Canceled) {
		return false
	}
	check, cancel := context.WithTimeout(context.WithoutCancel(caller), 200*time.Millisecond)
	defer cancel()
	return g.checkRuntime(check, true) == nil
}

// The source response has failed and its body/slot has already been drained.
// No bytes are accepted here. A healthy exact runtime fence allows the original
// read error to reach the connector's existing bounded retry policy without
// stopping unrelated sources. Missing permits/accounting remain fail-closed.
func sourceBodyFailureIsLocal(caller context.Context, g *Guard) bool {
	if g == nil || g.localClosed.Load() {
		return false
	}
	check, cancel := context.WithTimeout(context.WithoutCancel(caller), 200*time.Millisecond)
	defer cancel()
	return g.checkRuntime(check, true) == nil
}

type guardedBody struct {
	io.ReadCloser
	finish     func()
	guard      *Guard
	caller     context.Context
	execution  context.Context
	embedding  bool
	sourceHTTP bool
}

func (b *guardedBody) Read(p []byte) (int, error) {
	if denial := canceledAdmission(b.execution); denial != nil {
		b.finish()
		return 0, canceledAdmissionError(b.guard, denial)
	}
	n, err := b.ReadCloser.Read(p)
	if denial := canceledAdmission(b.execution); denial != nil {
		b.finish()
		return 0, canceledAdmissionError(b.guard, denial)
	}
	if err != nil {
		b.finish()
		if err != io.EOF {
			if b.sourceHTTP && sourceBodyFailureIsLocal(b.caller, b.guard) {
				return n, err
			}
			tripRequestFailure(b.caller, b.guard, err, b.embedding, "response")
		}
	}
	return n, err
}
func (b *guardedBody) Close() error { err := b.ReadCloser.Close(); b.finish(); return err }

func canceledAdmission(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	cause := context.Cause(ctx)
	if errors.Is(cause, ErrControlTemporarilyUnavailable) {
		return ErrControlTemporarilyUnavailable
	}
	if errors.Is(cause, ErrSourceValidationUnavailable) {
		return ErrSourceValidationUnavailable
	}
	if errors.Is(cause, ErrSourceAdmissionChanged) {
		return ErrSourceAdmissionChanged
	}
	if errors.Is(cause, ErrClosed) {
		return ErrClosed
	}
	return nil
}

func canceledAdmissionError(g *Guard, denial error) error {
	if errors.Is(denial, ErrControlTemporarilyUnavailable) ||
		(errors.Is(denial, ErrClosed) && g.DependencySuspended()) {
		return ErrControlTemporarilyUnavailable
	}
	// A verified slow-source cancellation leaves the request's complete RPM/TPM
	// charge in the shared window. Releasing its concurrency slot does not refund
	// tokens, even if the provider processed the canceled embedding. The separate
	// atomic check already confirmed the permit; unknown transport/accounting
	// failures still take their ordinary global-stop path.
	local := errors.Is(denial, ErrSourceAdmissionChanged) ||
		errors.Is(denial, ErrSourceValidationUnavailable)
	if !local && !g.localClosed.Load() {
		trip(g, "feishu_request_permit_unconfirmed")
	}
	return fmt.Errorf("%w: request_permit_check_failed", denial)
}
