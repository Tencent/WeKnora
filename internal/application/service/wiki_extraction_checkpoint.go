package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"
)

var errWikiCandidateCheckpoint = errors.New("wiki candidate extraction incomplete")

// Only candidate outputs are stored here. Once the document plan exists,
// the ordinary page progress path takes over without calling Pass 0.
type wikiCandidateCheckpoint struct {
	Signature string                     `json:"signature"`
	Parts     map[string]json.RawMessage `json:"parts"`
}

func candidateSignature(segments []string, settings ...string) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(segments)
	_ = enc.Encode(settings)
	_ = enc.Encode(wikiLLMMaxTokens)
	return fmt.Sprintf("%x", h.Sum(nil))
}

type candidateCall func(context.Context, string) (string, error)

// Calls for different parent segments already share the upstream worker limit.
// Process smaller retry pieces serially inside a slot. A crash between pieces
// must not cause a completed sibling to be requested again.
func resumeWikiCandidates(saved *wikiCandidateCheckpoint, signature string, retry bool,
	oldSlugs map[string]bool, call candidateCall, save func(context.Context, json.RawMessage) error,
) candidateCall {
	if saved == nil || saved.Signature != signature || saved.Parts == nil {
		saved = &wikiCandidateCheckpoint{Signature: signature, Parts: make(map[string]json.RawMessage)}
	}
	var mu sync.Mutex
	lookup := func(key string) string {
		mu.Lock()
		defer mu.Unlock()
		return string(saved.Parts[key])
	}
	one := func(ctx context.Context, key, text string) (string, error) {
		if raw := lookup(key); raw != "" {
			return raw, nil
		}
		raw, err := call(ctx, text)
		if err != nil {
			return "", err
		}
		raw = cleanLLMJSON(raw)
		var result combinedExtraction
		if err = json.Unmarshal([]byte(raw), &result); err != nil {
			return "", err
		}
		if result.Entities == nil || result.Concepts == nil {
			return "", errors.New("expected entities and concepts arrays")
		}
		mu.Lock()
		defer mu.Unlock()
		saved.Parts[key] = json.RawMessage(raw)
		data, err := json.Marshal(saved)
		if err == nil {
			err = save(ctx, data)
		}
		if err != nil {
			delete(saved.Parts, key)
			return "", err
		}
		return raw, nil
	}
	return func(ctx context.Context, text string) (out string, err error) {
		defer func() {
			if err != nil {
				err = fmt.Errorf("%w: %w", errWikiCandidateCheckpoint, err)
			}
		}()
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
		if raw := lookup(key); raw != "" {
			return raw, nil
		}
		if !retry {
			return one(ctx, key, text)
		}
		// A retry must not split an image that fit in the parent segment.
		const retryRunes = 2600
		spans, _ := findOuterImageSpans(text, len(text))
		for _, span := range spans {
			if utf8.RuneCountInString(text[span[0]:span[1]]) > retryRunes {
				return one(ctx, key, text)
			}
		}
		parts := splitWikiContentSegments(text, retryRunes)
		if len(parts) == 1 {
			return one(ctx, key, text)
		}
		results := make([]combinedExtraction, len(parts))
		for i, part := range parts {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			prompt := formatSegmentForExtraction(part, i, len(parts))
			raw, err := one(ctx, fmt.Sprintf("%s/%x", key, sha256.Sum256([]byte(prompt))), prompt)
			if err != nil {
				return "", err
			}
			if err = json.Unmarshal([]byte(raw), &results[i]); err != nil {
				return "", err
			}
		}
		entities, concepts := mergeSegmentedExtractions(results, false, oldSlugs)
		data, err := json.Marshal(combinedExtraction{Entities: entities, Concepts: concepts})
		return string(data), err
	}
}
