// Package embedding implements WeKnora's text embedding providers, batching,
// and embedding configuration.
package embedding

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/models/api"
)

const (
	// Leave headroom below Ollama's 2048-token physical batch. The estimate
	// is a packing hint and cannot guarantee that an input fits the model.
	defaultEmbedBatchTokens = 1600
	// A runner may log a size error without ever returning HTTP headers.
	// Bound the whole attempt, including any transport backoff.
	overBudgetTimeout = 15 * time.Second
	// Every input can add BOS/EOS and a tokenizer prefix token that are not
	// present in the text itself; leave a little extra room for tokenizer
	// differences.
	embedBatchInputOverheadTokens = 4
)

// ErrEmbeddingInputTooLarge marks a deterministic size rejection from a
// provider or a provider-declared request limit. Retrying the same input
// cannot succeed, so the indexing retry loop treats it as permanent.
var ErrEmbeddingInputTooLarge = errors.New("embedding input too large")

// ErrOverBudgetTimeout stops immediate replays of the same batch. A timeout
// alone cannot establish that the provider rejected the input as too large.
var ErrOverBudgetTimeout = errors.New("isolated embedding input timed out above the estimated batch budget")

// The OpenAI wire format alone does not identify Ollama. Recognize the
// standard listener and the configured service, including its /v1 alias.
// Other gateways can opt in explicitly via max_batch_tokens.
func isOllamaEndpoint(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Port() == "11434" || strings.EqualFold(u.Hostname(), "ollama") {
		return true
	}
	configured := strings.TrimRight(strings.TrimSpace(os.Getenv("OLLAMA_BASE_URL")), "/")
	base := strings.TrimRight(baseURL, "/")
	return configured != "" && (base == configured || base == configured+"/v1")
}

// estimateEmbedBatchTokens gives a deliberately conservative token estimate
// for an embedding input without depending on a model tokenizer.
//
// One token is budgeted per ASCII rune, since byte-level fallback can emit up
// to one token per byte and dense ASCII (base64, hashes) tokenizes much more
// densely than prose. CJK runes also count one token each; other Unicode
// characters use their UTF-8 byte length as an upper bound. Four tokens are
// reserved per input for BOS/EOS and tokenizer prefix/merge differences. The
// estimate is not exact, which is why this is a batch-packing budget rather
// than a hard per-input rejection threshold.
func estimateEmbedBatchTokens(text string) int {
	tokens := embedBatchInputOverheadTokens
	for _, r := range text {
		switch {
		case r < utf8.RuneSelf:
			tokens++
		case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hangul, r) ||
			unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			tokens++
		default:
			tokens += utf8.RuneLen(r)
		}
	}
	return tokens
}

// parseEmbedBatchTokens reads the optional per-model override. Empty uses the
// supplied default.
func parseEmbedBatchTokens(raw string, defaultValue int) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultValue, nil
	}
	budget, err := strconv.Atoi(raw)
	if err != nil || budget <= 0 {
		return 0, fmt.Errorf(
			"invalid embedding max_batch_tokens %q: must be a positive integer",
			raw,
		)
	}
	return budget, nil
}

type embedBatch struct {
	Start  int
	Items  []string
	Tokens int
}

// Give a single estimated oversize input one bounded chance to succeed,
// preserving the text and any shorter provider or caller deadline. Keep the
// deadline inside the metered request so waiting for a reservation is free.
func runEmbedBatch[T any](
	ctx context.Context, batch embedBatch, budget int, timeout time.Duration,
	send func(context.Context) (T, error),
) (T, error) {
	if budget <= 0 || len(batch.Items) != 1 || batch.Tokens <= budget {
		return api.RunBatch(ctx, "", batch.Items, 0, send)
	}
	if timeout <= 0 || timeout > overBudgetTimeout {
		timeout = overBudgetTimeout
	}
	return api.RunBatch(ctx, "", batch.Items, 0, func(sub context.Context) (T, error) {
		attempt, cancel := context.WithTimeout(sub, timeout)
		defer cancel()
		result, err := send(attempt)
		if errors.Is(err, context.DeadlineExceeded) && sub.Err() == nil && attempt.Err() == context.DeadlineExceeded {
			return result, fmt.Errorf("%w (estimated %d, budget %d): %w",
				ErrOverBudgetTimeout, batch.Tokens, budget, err)
		}
		return result, err
	})
}

// planEmbedBatches groups consecutive inputs while their estimated token
// total fits the budget, preserving order.
//
// A single input whose estimate exceeds the budget is kept as its own batch
// rather than rejected: the estimate is a scheduling heuristic, not a hard
// provider limit, and refusing valid text on a character estimate would break
// inputs the model may accept. The provider remains the source of truth; a
// deterministic provider size rejection is surfaced as an error instead.
//
// When truncateTokens is set at or below the budget, the provider truncates
// each input to that context cap before embedding, so a long input costs no
// more than truncateTokens. A larger cap does not make an oversized input fit
// the physical batch and is therefore not treated as a safety net.
func planEmbedBatches(texts []string, budget, truncateTokens int) []embedBatch {
	if len(texts) == 0 {
		return nil
	}
	if budget <= 0 {
		return []embedBatch{{Start: 0, Items: texts}}
	}

	batches := make([]embedBatch, 0, len(texts))
	start, total := 0, 0
	for i, text := range texts {
		estimated := estimateEmbedBatchTokens(text)
		effective := estimated
		if truncateTokens > 0 && truncateTokens <= budget && effective > truncateTokens {
			effective = truncateTokens
		}
		if i > start && total+effective > budget {
			batches = append(batches, embedBatch{
				Start:  start,
				Items:  texts[start:i],
				Tokens: total,
			})
			start, total = i, 0
		}
		total += effective
	}
	batches = append(batches, embedBatch{
		Start:  start,
		Items:  texts[start:],
		Tokens: total,
	})
	return batches
}

// embeddingBatchError ties a provider/sub-batch failure to the original input
// range. BatchEmbedWithPool offsets Start by the chunk offset so retry and
// caller diagnostics name the input the caller actually supplied.
type embeddingBatchError struct {
	Start int
	Count int
	Err   error
}

func (e *embeddingBatchError) Error() string {
	if e.Count <= 1 && e.Start == 0 {
		return e.Err.Error()
	}
	if e.Count <= 1 {
		return fmt.Sprintf("embedding input %d: %v", e.Start, e.Err)
	}
	return fmt.Sprintf("embedding inputs %d-%d: %v", e.Start, e.Start+e.Count-1, e.Err)
}

func (e *embeddingBatchError) Unwrap() error { return e.Err }

func annotateEmbeddingBatchError(start, count int, err error) error {
	if err == nil {
		return nil
	}
	var existing *embeddingBatchError
	if errors.As(err, &existing) {
		return err
	}
	return &embeddingBatchError{Start: start, Count: count, Err: err}
}

func offsetEmbeddingBatchError(err error, offset int) error {
	if err == nil || offset == 0 {
		return err
	}
	var existing *embeddingBatchError
	if errors.As(err, &existing) {
		return &embeddingBatchError{
			Start: existing.Start + offset,
			Count: existing.Count,
			Err:   existing.Err,
		}
	}
	return err
}
