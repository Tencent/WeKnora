package chat

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

const maxFallbackChain = 10

// FallbackChain keeps the first model and the ordered backups behind it.
// Duplicates and blanks are dropped and the chain is capped at ten.
func FallbackChain(primary string, backups []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 1+len(backups))
	for _, id := range append([]string{primary}, backups...) {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) == maxFallbackChain {
			break
		}
	}
	return out
}

// Fallback builds a chat client that walks the chain when the vendor is
// unavailable. The first client reports the model name and id.
func Fallback(chain []Chat) Chat {
	live := make([]Chat, 0, len(chain))
	for _, c := range chain {
		if c != nil {
			live = append(live, c)
		}
	}
	if len(live) == 0 {
		return nil
	}
	if len(live) == 1 {
		return live[0]
	}
	return &fallbackChat{chain: live}
}

type fallbackChat struct{ chain []Chat }

func (f *fallbackChat) GetModelName() string { return f.chain[0].GetModelName() }
func (f *fallbackChat) GetModelID() string   { return f.chain[0].GetModelID() }

func (f *fallbackChat) Chat(ctx context.Context, messages []Message, opts *ChatOptions) (*types.ChatResponse, error) {
	var last error
	for i, c := range f.chain {
		resp, err := c.Chat(ctx, messages, opts)
		if err == nil || ctx.Err() != nil || !fallbackable(err) || i == len(f.chain)-1 {
			return resp, err
		}
		last = err
		logger.Warnf(ctx, "chat model %s unavailable (%v), falling back to %s",
			c.GetModelID(), err, f.chain[i+1].GetModelID())
	}
	return nil, last
}

func (f *fallbackChat) ChatStream(
	ctx context.Context, messages []Message, opts *ChatOptions,
) (<-chan types.StreamResponse, error) {
	var last error
	for i, c := range f.chain {
		stream, err := c.ChatStream(ctx, messages, opts)
		if err != nil {
			if ctx.Err() != nil || !fallbackable(err) || i == len(f.chain)-1 {
				return nil, err
			}
			last = err
			logger.Warnf(ctx, "chat model %s stream unavailable (%v), falling back to %s",
				c.GetModelID(), err, f.chain[i+1].GetModelID())
			continue
		}
		// Peek at the first frame: an error before any token still qualifies
		// for the next model. After the first token the answer stays put.
		rest := f.chain[i+1:]
		return f.guard(ctx, stream, func() (<-chan types.StreamResponse, error) {
			if len(rest) == 0 {
				return nil, nil
			}
			return (&fallbackChat{chain: rest}).ChatStream(ctx, messages, opts)
		}), nil
	}
	return nil, last
}

// guard relays frames. Before the first token an error frame may hand over
// the fallback stream; afterwards failures pass through unchanged.
func (f *fallbackChat) guard(
	ctx context.Context,
	stream <-chan types.StreamResponse,
	fallback func() (<-chan types.StreamResponse, error),
) <-chan types.StreamResponse {
	out := make(chan types.StreamResponse)
	go func() {
		defer close(out)
		started := false
		for {
			select {
			case <-ctx.Done():
				return
			case frame, ok := <-stream:
				if !ok {
					return
				}
				if frame.ResponseType == types.ResponseTypeError && !started &&
					fallbackable(errors.New(frame.Content)) {
					next, err := fallback()
					if next != nil && err == nil {
						stream = next
						continue // the nested guard handles subsequent fallbacks
					}
					if err != nil {
						frame.Content = err.Error()
					}
				}
				if frame.Content != "" || len(frame.ToolCalls) > 0 {
					started = true
				}
				select {
				case <-ctx.Done():
					return
				case out <- frame:
				}
			}
		}
	}()
	return out
}

// fallbackable reports whether another model might succeed: the vendor is
// rate limiting, overloaded, or the connection never completed. A 4xx means
// the request itself is wrong and every model would refuse it the same way.
func fallbackable(err error) bool {
	if err == nil {
		return false
	}
	var httpErr *api.HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode == http.StatusTooManyRequests || httpErr.StatusCode == http.StatusServiceUnavailable
	}
	// Stream error frames contain text rather than the original typed error.
	text := err.Error()
	for _, marker := range []string{"status 429", "status 503"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
