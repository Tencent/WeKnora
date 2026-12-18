package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type wikiMapStepsKey struct{}

// Read once before parallel extraction. Workers only read this snapshot and
// append independent records in storage, never a growing document-sized blob.
type wikiMapSteps struct {
	repo  interfaces.WikiIngestProgressRepository
	claim types.WikiProgressClaim
	saved map[string]wikiTemplateResult
}

func withWikiMapSteps(ctx context.Context) (context.Context, error) {
	meter, _ := ctx.Value(wikiMeterKey{}).(wikiMeter)
	if meter.batch == nil || len(meter.claims) != 1 {
		return ctx, nil
	}
	claim := meter.claims[0]
	steps := &wikiMapSteps{repo: meter.batch.repo, claim: claim}
	if meter.batch.attempts[claim.PendingOpID] > 1 {
		rows, err := steps.repo.LoadWikiMapSteps(ctx, claim)
		if err != nil {
			return ctx, fmt.Errorf("load wiki map steps: %w", err)
		}
		steps.saved = make(map[string]wikiTemplateResult, len(rows))
		for _, row := range rows {
			var res wikiTemplateResult
			if json.Unmarshal(row.Payload, &res) == nil {
				steps.saved[row.RequestHash] = res
			}
		}
	}
	return context.WithValue(ctx, wikiMapStepsKey{}, steps), nil
}

// Include the original image mapping. Two requests can share the same masked
// prompt while the unmasked result belongs to a different image.
func wikiMapRequestHash(model chat.Chat, purpose string, request []byte, urls map[string]string) string {
	hash := sha256.New()
	_ = json.NewEncoder(hash).Encode([]any{"wiki-map-v1", model.GetModelID(), model.GetModelName(), purpose, urls})
	hash.Write(request)
	return hex.EncodeToString(hash.Sum(nil))
}

func validWikiMapStep(purpose string, res wikiTemplateResult) bool {
	if validateSummaryLLMResult(purpose, res) != nil {
		return false
	}
	var target any
	switch purpose {
	case "wiki_summary", "wiki_summary_segment", "wiki_summary_merge":
		return true
	case "wiki_candidate_slug", "wiki_knowledge_extract":
		target = &combinedExtraction{}
	case "wiki_chunk_citation":
		target = &citationBatchResult{}
	case "wiki_deduplication":
		target = &struct {
			Merges map[string]string `json:"merges"`
		}{}
	default:
		return false
	}
	return json.Unmarshal([]byte(cleanLLMJSON(res.Content)), target) == nil
}

func (steps *wikiMapSteps) save(ctx context.Context, key, purpose string, result wikiTemplateResult) error {
	if steps == nil || !validWikiMapStep(purpose, result) {
		return nil
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return steps.repo.SaveWikiMapStep(ctx, steps.claim, key, payload)
}

func wikiStepFenced(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, types.ErrWikiProgressClaimLost) ||
		errors.Is(err, types.ErrWikiProgressOwnerGone)
}
