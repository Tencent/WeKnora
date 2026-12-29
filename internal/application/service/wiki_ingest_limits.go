package service

import (
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/agent/token"
	"github.com/Tencent/WeKnora/internal/models/chat"
)

var (
	errWikiModelWindow = errors.New("wiki request exceeds model context")
	wikiEstimator      = sync.OnceValues(token.NewEstimator)
)

// Plain clients may have no declared context size. A governed client resolves
// explicit model settings and catalog defaults in the same place as failover.
func wikiModelLimits(model chat.Chat) (window, output int) {
	if limits, ok := model.(interface{ TokenLimits() (int, int) }); ok {
		window, output = limits.TokenLimits()
	}
	if output <= 0 || output > wikiLLMMaxTokens {
		output = wikiLLMMaxTokens
	}
	return
}

func wikiSegmentBudget(model chat.Chat) int {
	window, _ := wikiModelLimits(model)
	if window <= 0 {
		return maxContentForWiki
	}
	// Reserve space for prompt instructions, multi-token runes and output.
	return min(maxContentForWiki, max(512, window/3))
}

func wikiMessageTokens(messages []chat.Message) int {
	estimator, err := wikiEstimator()
	n := 8
	for _, msg := range messages {
		n += 8
		if err != nil {
			n += len(msg.Content)
			continue
		}
		// Bound tokenizer work on long unbroken strings (base64, identifiers).
		for text := msg.Content; text != ""; {
			end := min(len(text), 1024)
			for end > 0 && end < len(text) && !utf8.RuneStart(text[end]) {
				end--
			}
			if end == 0 {
				end = min(len(text), 1024)
			}
			n += estimator.EstimateString(text[:end])
			text = text[end:]
		}
	}
	return n
}

// Recompute the available output on each continuation. A zero MaxTokens
// usually means "provider default", so never emit it on exhaustion.
func wikiOutputBudget(model chat.Chat, messages []chat.Message) (int, error) {
	window, output := wikiModelLimits(model)
	if window <= 0 {
		return output, nil
	}
	input := wikiMessageTokens(messages)
	available := window - input - max(64, input/10)
	if available < min(128, output) {
		return 0, fmt.Errorf("%w: estimated input %d, window %d", errWikiModelWindow, input, window)
	}
	return min(output, available), nil
}
