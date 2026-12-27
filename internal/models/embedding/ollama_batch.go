// Package embedding implements WeKnora's text embedding providers, batching,
// and embedding configuration.
package embedding

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// defaultEmbedBatchTokens leaves headroom below common embedding physical
	// batch limits (Ollama's default is 2048). A request at or below this
	// estimated budget stays under the runner limit even with special tokens
	// and small tokenizer differences.
	defaultEmbedBatchTokens = 1600
	// Every input can add BOS/EOS and a tokenizer prefix token that are not
	// present in the text itself; leave a little extra room for tokenizer
	// differences.
	embedBatchInputOverheadTokens = 4
)

// ErrEmbeddingInputTooLarge marks a deterministic size rejection from a
// provider or a provider-declared request limit. Retrying the same input
// cannot succeed, so the indexing retry loop treats it as permanent.
var ErrEmbeddingInputTooLarge = errors.New("embedding input too large")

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
