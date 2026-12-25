// Package embedding implements WeKnora's text embedding providers, batching,
// and embedding configuration.
package embedding

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// defaultOllamaEmbedBatchTokens leaves headroom below Ollama's default
	// embedding physical batch (DefaultEmbeddingNumBatch = 2048). A request at
	// or below this estimated budget stays under the runner limit even with
	// special tokens and small tokenizer differences.
	defaultOllamaEmbedBatchTokens = 1600
	// Every input can add BOS/EOS and a tokenizer prefix token that are not
	// present in the text itself; leave a little extra room for tokenizer
	// differences.
	ollamaEmbedInputOverheadTokens = 4
)

// estimateOllamaEmbedTokens gives a deliberately conservative token estimate
// for an Ollama embedding input without depending on a model tokenizer.
//
// One token is budgeted per ASCII rune, since byte-level fallback can emit up
// to one token per byte and dense ASCII (base64, hashes) tokenizes much more
// densely than prose. CJK runes also count one token each; other Unicode
// characters use their UTF-8 byte length as an upper bound. Four tokens are
// reserved per input for BOS/EOS and tokenizer prefix/merge differences. The
// estimate is not exact, which is why the default budget keeps a large margin
// below Ollama's batch limit.
func estimateOllamaEmbedTokens(text string) int {
	tokens := ollamaEmbedInputOverheadTokens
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

// parseOllamaEmbedBatchTokens reads the optional per-model override. Empty uses
// the default chosen to stay below Ollama's embedding physical batch.
func parseOllamaEmbedBatchTokens(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultOllamaEmbedBatchTokens, nil
	}
	budget, err := strconv.Atoi(raw)
	if err != nil || budget <= 0 {
		return 0, fmt.Errorf(
			"invalid Ollama embedding max_batch_tokens %q: must be a positive integer",
			raw,
		)
	}
	return budget, nil
}

type ollamaEmbedBatch struct {
	Start  int
	Items  []string
	Tokens int
}

// planOllamaEmbedBatches groups consecutive inputs while their estimated token
// total fits the budget, preserving order. A single input that cannot fit is
// rejected before any provider call: letting Ollama process it would hit the
// runner's physical-batch limit and burn the full request timeout on retries.
//
// When truncateTokens is set at or below the budget, Ollama truncates each
// input to that context cap before embedding, so a long input costs no more
// than truncateTokens. A larger cap does not make an oversized input fit the
// physical batch and is therefore not treated as a safety net.
func planOllamaEmbedBatches(texts []string, budget, truncateTokens int) ([]ollamaEmbedBatch, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if budget <= 0 {
		return nil, fmt.Errorf("invalid Ollama embedding batch token budget %d", budget)
	}

	batches := make([]ollamaEmbedBatch, 0, len(texts))
	start, total := 0, 0
	for i, text := range texts {
		estimated := estimateOllamaEmbedTokens(text)
		effective := estimated
		if truncateTokens > 0 && truncateTokens <= budget && effective > truncateTokens {
			effective = truncateTokens
		}
		if effective > budget {
			return nil, fmt.Errorf(
				"embedding input %d is estimated at %d tokens, above the Ollama embedding batch budget of %d; "+
					"reduce the chunk size, lower truncate_prompt_tokens to at most %d, "+
					"or raise max_batch_tokens if Ollama's num_batch is larger",
				i, estimated, budget, budget,
			)
		}
		if i > start && total+effective > budget {
			batches = append(batches, ollamaEmbedBatch{
				Start:  start,
				Items:  texts[start:i],
				Tokens: total,
			})
			start, total = i, 0
		}
		total += effective
	}
	batches = append(batches, ollamaEmbedBatch{
		Start:  start,
		Items:  texts[start:],
		Tokens: total,
	})
	return batches, nil
}
