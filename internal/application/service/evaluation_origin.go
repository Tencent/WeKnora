package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
)

const (
	evaluationOriginContract = "evaluation-passage-origin-v1"
	evaluationOriginBudget   = 2 << 20
)

type evaluationOriginKey struct{}

type evaluationOriginInput struct {
	tenant    uint64
	runID     string
	kb        string
	reference string
	origins   []types.EvaluationPassageOrigin
}

func evaluationTextSHA(text string) string {
	digest := sha256.Sum256([]byte(text))
	return hex.EncodeToString(digest[:])
}

func prepareEvaluationOrigins(reference string, corpus []evaldata.Passage) ([]types.EvaluationPassageOrigin, error) {
	parts := strings.Split(reference, ":")
	if len(parts) != 3 || parts[0] != "jsonl" || !evaldata.ValidName(parts[1]) || !evaldata.ValidVersion(parts[2]) {
		return nil, errors.New("evaluation origins require an immutable dataset reference")
	}
	if err := evaldata.ValidatePassageCorpus(corpus); err != nil {
		return nil, err
	}
	origins := make([]types.EvaluationPassageOrigin, len(corpus))
	total := 0
	for i, passage := range corpus {
		stored, valid := secutils.ValidateInputSyntax(passage.Text)
		if !valid || stored == "" {
			return nil, errors.New("evaluation origin passage cannot be stored without content loss")
		}
		transform := "identity"
		if stored != passage.Text {
			if stored != strings.TrimSpace(passage.Text) {
				return nil, errors.New("evaluation origin text transformation is unsupported")
			}
			transform = "trim-space-v1"
		}
		origins[i] = types.EvaluationPassageOrigin{
			Contract: evaluationOriginContract, DatasetReference: reference, DatasetVersion: parts[2],
			PassageID: passage.ID, Ordinal: i, Title: passage.Title, Source: passage.Source,
			FixtureScope:   passage.FixtureScope,
			OriginalSHA256: passage.ContentSHA256, StoredSHA256: evaluationTextSHA(stored), TextTransform: transform,
		}
		raw, err := json.Marshal(origins[i])
		if err != nil {
			return nil, err
		}
		var roundtrip types.EvaluationPassageOrigin
		if json.Unmarshal(raw, &roundtrip) != nil || roundtrip != origins[i] {
			return nil, errors.New("evaluation source metadata cannot be serialized without loss")
		}
		// Leave room below the retained step's existing 4 MiB outcome limit.
		total += len(raw) + 256
		if total > evaluationOriginBudget {
			return nil, errors.New("evaluation origin metadata exceeds the receipt budget")
		}
	}
	return origins, nil
}

func evaluationParsedOrigin(
	ctx context.Context, kb *types.KnowledgeBase, ordinal int, text string,
) (map[string]string, error) {
	input, ok := ctx.Value(evaluationOriginKey{}).(*evaluationOriginInput)
	if !ok {
		return nil, nil
	}
	tenant, _ := types.TenantIDFromContext(ctx)
	if kb == nil || input.tenant != tenant || kb.TenantID != tenant || input.kb != kb.ID ||
		ordinal < 0 || ordinal >= len(input.origins) || input.origins[ordinal].StoredSHA256 != evaluationTextSHA(text) {
		return nil, errors.New("evaluation passage origin scope or stored text differs")
	}
	raw, err := json.Marshal(input.origins[ordinal])
	if err != nil {
		return nil, err
	}
	return map[string]string{"evaluation_origin": string(raw)}, nil
}

// CreateEvaluationCorpus retains origins without changing passage content,
// embedding input or database chunk IDs. Only a live center execution can use it.
func (s *knowledgeService) CreateEvaluationCorpus(
	ctx context.Context, kbID, reference string, corpus []evaldata.Passage,
) (*types.Knowledge, *types.EvaluationCorpusManifest, error) {
	binding := evaluationBinding(ctx)
	tenant, _ := types.TenantIDFromContext(ctx)
	if binding == nil || binding.row == nil || binding.row.TenantID != tenant || binding.row.KBID != kbID ||
		binding.config.DatasetID != reference {
		return nil, nil, errors.New("evaluation origin creation requires its owned isolated run")
	}
	origins, err := prepareEvaluationOrigins(reference, corpus)
	if err != nil {
		return nil, nil, err
	}
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return nil, nil, err
	}
	if kb == nil || kb.TenantID != tenant || kb.Type != "evaluation" {
		return nil, nil, errors.New("evaluation origin creation requires an isolated corpus")
	}
	if s.chunkRepo == nil {
		return nil, nil, errors.New("evaluation origin storage unavailable")
	}
	input := &evaluationOriginInput{
		tenant: tenant, runID: binding.row.ID, kb: kbID, reference: reference, origins: origins,
	}
	ctx = context.WithValue(ctx, evaluationOriginKey{}, input)
	texts := make([]string, len(corpus))
	for i := range corpus {
		texts[i] = corpus[i].Text
	}
	knowledge, err := s.CreateKnowledgeFromPassageSync(ctx, kbID, texts, "")
	if err != nil {
		return knowledge, nil, err
	}
	if knowledge == nil || knowledge.TenantID != tenant || knowledge.KnowledgeBaseID != kbID ||
		knowledge.ParseStatus != types.ParseStatusCompleted {
		return knowledge, nil, errors.New("evaluation corpus completion is unconfirmed; reindex refused")
	}
	chunks, err := s.chunkRepo.ListChunksByKnowledgeID(ctx, tenant, knowledge.ID)
	if err != nil {
		return knowledge, nil, err
	}
	manifest, err := buildEvaluationManifest(input, knowledge.ID, chunks)
	return knowledge, manifest, err
}

func buildEvaluationManifest(
	input *evaluationOriginInput, knowledgeID string, chunks []*types.Chunk,
) (*types.EvaluationCorpusManifest, error) {
	if input == nil || len(chunks) != len(input.origins) {
		return nil, errors.New("evaluation stored chunk count differs; reindex refused")
	}
	manifest := &types.EvaluationCorpusManifest{
		Contract: evaluationOriginContract, RunID: input.runID, TenantID: input.tenant, KnowledgeBaseID: input.kb,
		KnowledgeID: knowledgeID, DatasetReference: input.reference,
		Entries: make([]types.EvaluationCorpusEntry, len(chunks)),
	}
	seen := map[int]bool{}
	ids := map[string]bool{}
	for _, chunk := range chunks {
		if chunk == nil || !chunk.IsEnabled || chunk.DeletedAt.Valid ||
			chunk.TenantID != input.tenant || chunk.KnowledgeBaseID != input.kb ||
			chunk.KnowledgeID != knowledgeID || chunk.ChunkType != types.ChunkTypeText ||
			uuid.Validate(chunk.ID) != nil || ids[chunk.ID] {
			return nil, errors.New("evaluation stored chunk identity differs; reindex refused")
		}
		var metadata map[string]json.RawMessage
		var encoded string
		var origin types.EvaluationPassageOrigin
		if json.Unmarshal(chunk.Metadata, &metadata) != nil ||
			json.Unmarshal(metadata["evaluation_origin"], &encoded) != nil ||
			json.Unmarshal([]byte(encoded), &origin) != nil ||
			origin.Ordinal < 0 || origin.Ordinal >= len(input.origins) ||
			seen[origin.Ordinal] || origin != input.origins[origin.Ordinal] ||
			origin.StoredSHA256 != evaluationTextSHA(chunk.Content) {
			return nil, errors.New("evaluation stored origin differs; reindex refused")
		}
		seen[origin.Ordinal], ids[chunk.ID] = true, true
		manifest.Entries[origin.Ordinal] = types.EvaluationCorpusEntry{ChunkID: chunk.ID, Origin: origin}
	}
	return manifest, nil
}

func validateEvaluationManifest(
	ctx context.Context, manifest *types.EvaluationCorpusManifest, kb, knowledgeID, reference string,
	corpus []evaldata.Passage,
) error {
	tenant, _ := types.TenantIDFromContext(ctx)
	binding := evaluationBinding(ctx)
	if manifest == nil || manifest.Contract != evaluationOriginContract || manifest.TenantID != tenant || tenant == 0 ||
		binding == nil || binding.row == nil || manifest.RunID == "" || manifest.RunID != binding.row.ID ||
		binding.row.TenantID != tenant || binding.row.KBID != kb || binding.config.DatasetID != reference ||
		manifest.KnowledgeBaseID != kb || manifest.KnowledgeID != knowledgeID ||
		manifest.DatasetReference != reference {
		return errors.New("retained evaluation origin scope differs; reindex refused")
	}
	origins, err := prepareEvaluationOrigins(reference, corpus)
	if err != nil {
		return err
	}
	if len(manifest.Entries) != len(origins) {
		return errors.New("retained evaluation origin count differs; reindex refused")
	}
	seen := map[string]bool{}
	for i, entry := range manifest.Entries {
		if uuid.Validate(entry.ChunkID) != nil || seen[entry.ChunkID] || entry.Origin != origins[i] {
			return errors.New("retained evaluation origin binding differs; reindex refused")
		}
		seen[entry.ChunkID] = true
	}
	return nil
}

func evaluationResultOrigins(
	manifest *types.EvaluationCorpusManifest, results []*types.SearchResult,
) []types.EvaluationOriginResolution {
	byID := map[string]int{}
	if manifest != nil {
		for i, entry := range manifest.Entries {
			byID[entry.ChunkID] = i
		}
	}
	resolved := make([]types.EvaluationOriginResolution, len(results))
	for i, result := range results {
		resolved[i].Status = "not_recorded"
		if result == nil {
			resolved[i].Status = "missing_result"
			continue
		}
		resolved[i].ChunkID = result.ID
		if manifest == nil {
			continue
		}
		entryIndex, found := byID[result.ID]
		if !found || result.KnowledgeBaseID != manifest.KnowledgeBaseID || result.KnowledgeID != manifest.KnowledgeID {
			resolved[i].Status = "unbound_result"
			continue
		}
		origin := manifest.Entries[entryIndex].Origin
		if result.ContentRewritten || len(result.CitationSources) > 1 ||
			evaluationTextSHA(result.Content) != origin.StoredSHA256 {
			resolved[i].Status = "expanded_or_changed_body"
			continue
		}
		var metadata map[string]json.RawMessage
		var encoded string
		var actual types.EvaluationPassageOrigin
		if json.Unmarshal(result.ChunkMetadata, &metadata) != nil ||
			json.Unmarshal(metadata["evaluation_origin"], &encoded) != nil ||
			json.Unmarshal([]byte(encoded), &actual) != nil || actual != origin {
			resolved[i].Status = "origin_metadata_mismatch"
			resolved[i].MetadataSHA256 = evaluationTextSHA(string(result.ChunkMetadata))
			continue
		}
		resolved[i].Status = "verified_stored_chunk"
		index := entryIndex
		resolved[i].EntryIndex = &index
	}
	return resolved
}

// A question receipt references the manifest once retained by index -1. Do not
// duplicate potentially large declared source records across every rank list.
// Runtime results, stored chunks and all other metadata remain unchanged.
func evaluationOriginReceiptResults(results []*types.SearchResult) []*types.SearchResult {
	if results == nil {
		return nil
	}
	copies := make([]*types.SearchResult, len(results))
	for i, result := range results {
		if result == nil {
			continue
		}
		cloned := *result
		var metadata map[string]json.RawMessage
		if json.Unmarshal(result.ChunkMetadata, &metadata) == nil {
			if _, ok := metadata["evaluation_origin"]; ok {
				delete(metadata, "evaluation_origin")
				if raw, err := json.Marshal(metadata); err == nil {
					cloned.ChunkMetadata = types.JSON(raw)
				}
			}
		}
		copies[i] = &cloned
	}
	return copies
}
