package modelgov

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

var errInterrupted = errors.New(types.StreamEndedEarlyError)

func classify(err error) string {
	var httpErr *api.HTTPError
	var gwErr *api.GatewayError
	var transport *api.TransportError
	var network net.Error
	var op *net.OpError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrBudget):
		return "budget"
	case errors.Is(err, ErrUnpriced):
		return "unpriced"
	case errors.Is(err, ErrCircuit):
		return "circuit"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &httpErr):
		switch {
		case httpErr.StatusCode == 429:
			return "rate_limit"
		case httpErr.StatusCode == 408:
			return "timeout"
		case httpErr.StatusCode >= 500 && httpErr.StatusCode < 600:
			return "server"
		default:
			return "http"
		}
	case errors.As(err, &gwErr):
		switch {
		case gwErr.HTTPStatus == 429:
			return "rate_limit"
		case gwErr.HTTPStatus == 408:
			return "timeout"
		case gwErr.HTTPStatus >= 500 && gwErr.HTTPStatus < 600:
			return "server"
		case gwErr.HTTPStatus == 403 && isGatewayRateLimitText(gwErr.Error()):
			return "rate_limit"
		case gwErr.HTTPStatus >= 400 && gwErr.HTTPStatus < 500:
			return "http"
		case isGatewayRateLimitText(gwErr.Error()):
			return "rate_limit"
		case isGatewayOverloadText(gwErr.Error()):
			return "server"
		default:
			return "error"
		}
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "early_eof"
	case errors.Is(err, api.ErrEmptyResponse):
		return "empty_response"
	case errors.As(err, &transport):
		return "transport"
	case errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.As(err, &op):
		return "transport"
	default:
		return "error"
	}
}

func isGatewayRateLimitText(msg string) bool {
	lower := strings.ToLower(msg)
	for _, needle := range []string{
		"rate limit", "rate_limit", "too many requests", "throttl",
		"qpm", "qps", "调用频率", "频率超限", "请求过于频繁", "繁忙",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func isGatewayOverloadText(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "overloaded") || strings.Contains(lower, "temporarily unavailable")
}

func transient(reason string) bool {
	switch reason {
	case "timeout", "rate_limit", "server", "transport", "early_eof", "empty_response":
		return true
	}
	return false
}

// ChatFactory builds a raw client using the model service's normal credential
// resolution. A backup never recursively inherits another model's route.
type ChatFactory func(context.Context, *types.Model) (chat.Chat, error)

type (
	embeddedChat = chat.Chat
	governedChat struct {
		embeddedChat
		svc     *Service
		primary target
		factory ChatFactory
	}
)

// TokenLimits exposes resolved input-plus-output and completion limits to
// request planners. Zero means the corresponding limit is unknown.
func (g *governedChat) TokenLimits() (window, output int) {
	return g.primary.window, g.primary.maxOutput
}

// Chat decorates a configured chat client with admission, accounting and ordered failover.
func (s *Service) Chat(ctx context.Context, tenant uint64, m *types.Model, c chat.Chat, build ChatFactory) chat.Chat {
	if s == nil {
		return c
	}
	primary := describe(tenant, m, "chat")
	primary.shared = shared(ctx, tenant)
	primary.fixed = primary.shared || fixedModel(ctx)
	return &governedChat{c, s, primary, build}
}

// Both model lookup and invocation may narrow routing. A later context
// with less attribution must never re-enable failover.
func fixedModel(ctx context.Context) bool {
	return types.PrivateEvaluation(ctx) || types.ModelActivityFromContext(ctx).Source == "debug"
}

type request struct {
	owner          *governedChat
	messages       []chat.Message
	opts           *chat.ChatOptions
	input          int
	images, opaque bool
	seq            sequence
	backups        []string
	replayKey      string
}

func (g *governedChat) request(
	ctx context.Context, msgs []chat.Message, opts *chat.ChatOptions,
) (*request, error) {
	var issuer string
	r := &request{owner: g, messages: msgs, opts: opts}
	for _, m := range msgs {
		r.input += 4 + textTokens(m.Content, m.ReasoningContent, m.Name, m.ToolCallID) + 1024*len(m.Images)
		r.images = r.images || len(m.Images) > 0
		opaque := m.ReasoningSignature != "" || len(m.ReasoningMetadata) > 0
		for _, part := range m.MultiContent {
			r.input += textTokens(part.Text)
			if part.ImageURL != nil || part.Type == "image_url" {
				r.images = true
				r.input += 1024
			}
		}
		for _, tc := range m.ToolCalls {
			opaque = opaque || len(tc.ProviderMetadata) > 0
			r.input += textTokens(tc.Function.Arguments, tc.Function.Name)
		}
		if opaque {
			key := m.ReplayModelKey
			if key == "" {
				key = g.primary.replayKey
			}
			if issuer != "" && issuer != key {
				return nil, ErrConflict
			}
			issuer = key
			r.opaque = true
		}
	}
	if opts != nil {
		r.input += textTokens(opts.RuntimeNotice, string(opts.Format))
		for _, tool := range opts.Tools {
			r.input += textTokens(tool.Function.Name, tool.Function.Description, string(tool.Function.Parameters))
		}
	}
	if issuer != "" && issuer != g.primary.replayKey {
		if err := r.pinBackup(ctx, issuer); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// A tool result must go back to the model that signed the preceding call,
// even after a restart or primary recovery. Truncate the route at that model
// so an inactive or incompatible issuer can never advance to another backup.
// Admission rechecks the policy revision and route under the workspace lock.
func (r *request) pinBackup(ctx context.Context, key string) error {
	_, id, ok := strings.Cut(key, ":")
	if !ok || id == "" {
		return ErrConflict
	}
	g := r.owner
	if g.primary.fixed || fixedModel(ctx) || shared(ctx, g.primary.tenant) {
		return ErrConflict
	}
	p, err := g.svc.Policy(ctx, g.primary.tenant)
	if err != nil {
		return err
	}
	for _, route := range p.Routes {
		if route.Primary != g.primary.id {
			continue
		}
		i := slices.Index(route.Backups, id)
		if i < 0 {
			break
		}
		r.replayKey = key
		r.backups = route.Backups[:i+1]
		r.seq = sequence{primary: route.Primary, step: i + 1, revision: p.Revision, reason: "continuation"}
		return nil
	}
	return ErrConflict
}

func textTokens(texts ...string) int {
	n := 0
	for _, s := range texts {
		// A local approximation for providers without usage data. Count non-ASCII
		// characters separately so CJK documents aren't billed as English prose.
		n += (len(s) + utf8.RuneCountInString(s) + 6) / 7
	}
	return n
}

func (r *request) canRetry(ctx context.Context, err error) bool {
	reason := classify(err)
	if ctx.Err() != nil || r.opaque || r.seq.step >= len(r.backups) || (!transient(reason) && reason != "circuit") {
		return false
	}
	r.seq.reason = reason
	r.seq.step++
	return true
}

func (t target) fits(input, output int) bool {
	return (t.window <= 0 || input <= t.window-output) && (t.maxOutput <= 0 || output <= t.maxOutput)
}

type chatAttempt struct {
	*ticket
	release func()
}

func (r *request) next(ctx context.Context) (chat.Chat, *chatAttempt, error) {
	g := r.owner
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		t, c := g.primary, g.embeddedChat
		if r.seq.step > 0 {
			id := r.backups[r.seq.step-1]
			m, err := g.svc.repo.GetByID(ctx, t.tenant, id)
			if err != nil {
				return nil, nil, err
			}
			if m == nil || m.Type != types.ModelTypeKnowledgeQA || m.Status != types.ModelStatusActive {
				if r.seq.step < len(r.backups) {
					r.seq.step++
					continue
				}
				return nil, nil, errors.New("no active backup chat model")
			}
			t = describe(t.tenant, m, "chat")
			if r.replayKey != "" && r.replayKey != t.replayKey {
				return nil, nil, ErrConflict
			}
			budget := r.opts.CompletionBudget()
			if (r.images && !t.vision) || !t.fits(r.input, budget) {
				if r.seq.step < len(r.backups) {
					r.seq.step++
					continue
				}
				return nil, nil, errors.New("no compatible backup chat model")
			}
			c, err = g.factory(ctx, m)
			if err != nil {
				if r.seq.step < len(r.backups) {
					r.seq.step++
					continue
				}
				return nil, nil, err
			}
		}
		output := chat.OutputLimit(c, r.opts)
		if output <= 0 {
			output = t.maxOutput
		}
		if r.seq.step > 0 && !t.fits(r.input, output) {
			if r.seq.step < len(r.backups) {
				r.seq.step++
				continue
			}
			return nil, nil, errors.New("no compatible backup chat model")
		}
		if output <= 0 {
			output = 4096
		}
		c, release := chat.AcquireForCall(ctx, c)
		a, err := g.svc.begin(ctx, t, estimate(r.input, output), r.seq)
		if a != nil {
			r.seq.attempt = a.event.Attempt
			r.seq.callID = a.event.CallID
		}
		if a != nil && r.seq.step == 0 {
			r.seq.primary, r.seq.revision = t.id, a.revision
			r.backups = a.route.Backups
		}
		if err != nil {
			release()
			if errors.Is(err, ErrCircuit) && r.canRetry(ctx, err) {
				continue
			}
			return nil, nil, err
		}
		return c, &chatAttempt{a, release}, nil
	}
}

// Protocol adapters can resend a rejected multimodal request without its
// images. They do so synchronously, before returning a response or stream.
// Keep route index and attempt number independent across those retries.
type chatRetry func(error) error

func (chatRetry) Observe(types.TokenUsage)    {}
func (retry chatRetry) Retry(err error) error { return retry(err) }

func (r *request) withRetries(ctx context.Context, current **ticket) context.Context {
	return api.WithUsageObserver(ctx, chatRetry(func(previous error) error {
		prior := *current
		prior.finish(ctx, usage{}, previous)
		seq := r.seq
		seq.reason = classify(previous)
		next, err := prior.service.begin(ctx, prior.target, prior.hold, seq)
		if err != nil {
			return err
		}
		r.seq.attempt = next.event.Attempt
		*current = next
		return nil
	}))
}

func (g *governedChat) Chat(
	ctx context.Context, msgs []chat.Message, opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	r, err := g.request(ctx, msgs, opts)
	if err != nil {
		return nil, err
	}
	for {
		c, a, err := r.next(ctx)
		if err != nil {
			return nil, err
		}
		callCtx := ctx
		var cancel context.CancelFunc
		if a.route.Timeout > 0 {
			callCtx, cancel = context.WithTimeout(ctx, time.Duration(a.route.Timeout)*time.Second)
		}
		resp, err := c.Chat(r.withRetries(callCtx, &a.ticket), msgs, opts)
		a.release()
		if cancel != nil {
			if err != nil && callCtx.Err() != nil {
				err = callCtx.Err()
			}
			cancel()
		}
		var u usage
		if resp != nil {
			u = reported(resp.Usage)
			if u.quality == "" && err == nil {
				u = estimate(r.input, textTokens(resp.Content, resp.ReasoningContent)+toolTokens(resp.ToolCalls))
			}
		}
		a.finish(ctx, u, err)
		if resp != nil && a.event.PrimaryID != a.event.ModelID &&
			hasProviderState(resp.ReasoningSignature, resp.ReasoningMetadata, resp.ToolCalls) {
			resp.ReplayModelKey = a.target.replayKey
		}
		if resp != nil || !r.canRetry(ctx, err) {
			return resp, err
		}
	}
}

func hasProviderState(signature string, metadata types.ProviderMetadata, calls []types.LLMToolCall) bool {
	return signature != "" || len(metadata) > 0 || slices.ContainsFunc(calls, func(c types.LLMToolCall) bool {
		return len(c.ProviderMetadata) > 0
	})
}

func toolTokens(calls []types.LLMToolCall) int {
	var n int
	for _, call := range calls {
		n += textTokens(call.Function.Name, call.Function.Arguments)
	}
	return n
}

// Start synchronously to preserve ChatStream's startup error contract. The
// failover timer covers connection setup and the first frame only.
type stream struct {
	a      *chatAttempt
	ch     <-chan types.StreamResponse
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
}

func (r *request) start(ctx context.Context) (*stream, error) {
	for {
		c, a, err := r.next(ctx)
		if err != nil {
			return nil, err
		}
		sub, cancel := context.WithCancelCause(ctx)
		s := &stream{a: a, ctx: sub, cancel: cancel}
		if a.route.Timeout > 0 {
			s.timer = time.AfterFunc(time.Duration(a.route.Timeout)*time.Second, func() {
				cancel(context.DeadlineExceeded)
			})
		}
		s.ch, err = c.ChatStream(r.withRetries(sub, &s.a.ticket), r.messages, r.opts)
		if err == nil && s.ch != nil {
			return s, nil
		}
		if s.timer != nil {
			s.timer.Stop()
		}
		if sub.Err() != nil {
			err = context.Cause(sub)
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		cancel(nil)
		s.a.release()
		s.a.finish(ctx, usage{}, err)
		if !r.canRetry(ctx, err) {
			return nil, err
		}
	}
}

func (g *governedChat) ChatStream(ctx context.Context, msgs []chat.Message, opts *chat.ChatOptions) (
	<-chan types.StreamResponse, error,
) {
	r, err := g.request(ctx, msgs, opts)
	if err != nil {
		return nil, err
	}
	s, err := r.start(ctx)
	if err != nil {
		return nil, err
	}
	out := make(chan types.StreamResponse)
	go func() {
		defer close(out)
		for {
			committed, failure := s.forward(ctx, out, r.input)
			if committed || failure == nil || ctx.Err() != nil {
				return
			}
			if !r.canRetry(ctx, failure) {
				err = failure
				break
			}
			s, err = r.start(ctx)
			if err != nil {
				break
			}
		}
		select {
		case out <- streamFailure(err, len(r.backups) > 0):
		case <-ctx.Done():
		}
	}()
	return out, nil
}

func streamFailure(err error, terminal bool) types.StreamResponse {
	message := types.StreamEndedEarlyError
	if errors.Is(err, ErrBudget) || errors.Is(err, ErrUnpriced) || errors.Is(err, ErrConflict) {
		message = err.Error()
	}
	return types.StreamResponse{
		ResponseType: types.ResponseTypeError, Done: true,
		Content: message, FinishReason: types.FinishReasonIncomplete, StreamCause: err, NoReplay: terminal,
	}
}

// The first visible frame (including reasoning and tool notifications) commits
// the provider. Some protocols send several Done frames before the final usage.
func (s *stream) forward(ctx context.Context, out chan<- types.StreamResponse, input int) (sent bool, err error) {
	var u usage
	var done bool
	var textSize, tools int
	defer func() {
		if s.timer != nil {
			s.timer.Stop()
		}
		s.cancel(nil)
		s.a.release()
		if u.quality == "" && done && err == nil {
			u = estimate(input, (textSize+6)/7+tools)
		}
		s.a.finish(ctx, u, err)
	}()
	for {
		select {
		case <-s.ctx.Done():
			return sent, context.Cause(s.ctx)
		case frame, ok := <-s.ch:
			if s.timer != nil {
				s.timer.Stop()
			}
			if s.ctx.Err() != nil {
				return sent, context.Cause(s.ctx)
			}
			if !ok {
				if !done {
					if sent && err == nil {
						select {
						case out <- streamFailure(io.ErrUnexpectedEOF, s.a.route.Threshold > 0):
						case <-ctx.Done():
						}
					}
					return sent, io.ErrUnexpectedEOF
				}
				return sent, err
			}
			textSize += len(frame.Content) + utf8.RuneCountInString(frame.Content)
			// The assembler sends cumulative tool snapshots again at End.
			tools = max(tools, toolTokens(frame.ToolCalls))
			if frame.Usage != nil {
				if latest := reported(*frame.Usage); latest.quality != "" {
					u = latest
				}
			}
			if frame.ResponseType == types.ResponseTypeError {
				err = frame.StreamCause
				if err == nil {
					err = errInterrupted
				}
				if !sent && transient(classify(err)) && len(frame.ToolCalls) == 0 && len(frame.Data) == 0 {
					return false, err
				}
			} else if frame.FinishReason == types.FinishReasonIncomplete {
				err = io.ErrUnexpectedEOF
				if !sent && frame.Content == "" && len(frame.ToolCalls) == 0 && len(frame.Data) == 0 {
					return false, err
				}
			}
			done = done || (frame.Done && frame.ResponseType != types.ResponseTypeThinking)
			if s.a.event.PrimaryID != s.a.event.ModelID {
				signature, _ := frame.Data["reasoning_signature"].(string)
				metadata, _ := frame.Data["reasoning_metadata"].(types.ProviderMetadata)
				if hasProviderState(signature, metadata, frame.ToolCalls) {
					frame.ReplayModelKey = s.a.target.replayKey
				}
			}
			// The route owns retries. A higher-level agent must not replay a
			// committed turn through a freshly opened circuit.
			if s.a.route.Threshold > 0 {
				frame.NoReplay = true
			}
			select {
			case out <- frame:
				sent = true
			case <-ctx.Done():
				return sent, ctx.Err()
			}
		}
	}
}
