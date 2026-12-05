package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func evaluationOriginFixture(t *testing.T) (string, []evaldata.Passage, *evaluationOriginInput, []*types.Chunk) {
	t.Helper()
	reference := "jsonl:origin-fixture:" + strings.Repeat("a", 64)
	text := " \nR1 | code 00123 | rate 12.50% | date 2026-01-02\t"
	corpus := []evaldata.Passage{
		{
			ID: strings.Repeat("p", 100), Title: "specification", Text: text,
			Source:        evaldata.Citation{DocumentID: "spec", DocumentVersion: "version-1"},
			ContentSHA256: evaluationTextSHA(text),
		},
		{
			ID: "unrelated-record", Title: "distractor", Text: text,
			Source:        evaldata.Citation{DocumentID: "test", DocumentVersion: "version-2"},
			ContentSHA256: evaluationTextSHA(text),
		},
	}
	origins, err := prepareEvaluationOrigins(reference, corpus)
	require.NoError(t, err)
	input := &evaluationOriginInput{tenant: 7, runID: "run", kb: "isolated", reference: reference, origins: origins}
	var chunks []*types.Chunk
	for i, origin := range origins {
		raw, err := json.Marshal(origin)
		require.NoError(t, err)
		chunks = append(chunks, &types.Chunk{
			ID: uuid.NewString(), TenantID: 7, KnowledgeBaseID: "isolated", KnowledgeID: "document",
			Content: strings.TrimSpace(corpus[i].Text), ChunkIndex: 99,
			ChunkType: types.ChunkTypeText, IsEnabled: true,
			Metadata: mergeParserChunkMetadata(nil, map[string]string{"evaluation_origin": string(raw)}),
		})
	}
	return reference, corpus, input, chunks
}

func TestEvaluationOriginPreservesIdentityAndHonestTrimMapping(t *testing.T) {
	reference, corpus, input, chunks := evaluationOriginFixture(t)
	// The actual IDs and metadata bind records; neither duplicate text nor
	// synthetic chunk indexes identify which original passage supplied a row.
	manifest, err := buildEvaluationManifest(input, "document", []*types.Chunk{chunks[1], chunks[0]})
	require.NoError(t, err)
	require.Equal(t, chunks[0].ID, manifest.Entries[0].ChunkID)
	require.Equal(t, corpus[0].ID, manifest.Entries[0].Origin.PassageID)
	require.NotEqual(t, manifest.Entries[0].ChunkID, manifest.Entries[0].Origin.PassageID)
	require.Equal(t, "trim-space-v1", manifest.Entries[0].Origin.TextTransform)
	require.Equal(t, corpus[0].ContentSHA256, manifest.Entries[0].Origin.OriginalSHA256)
	require.Equal(t, evaluationTextSHA(chunks[0].Content), manifest.Entries[0].Origin.StoredSHA256)
	require.NotEqual(t, manifest.Entries[0].Origin.OriginalSHA256, manifest.Entries[0].Origin.StoredSHA256)
	ctx := types.WithExecutionTenant(t.Context(), 7)
	ctx = context.WithValue(ctx, evaluationRunKey{}, &evaluationRunBinding{
		row:    &runs.Run{ID: "run", TenantID: 7, KBID: "isolated"},
		config: interfaces.EvaluationRunConfig{DatasetID: reference},
	})
	require.NoError(t, validateEvaluationManifest(ctx, manifest, "isolated", "document", reference, corpus))
	manifest.Entries[0].Origin.Source.DocumentVersion = "changed"
	require.Error(t, validateEvaluationManifest(ctx, manifest, "isolated", "document", reference, corpus))
}

func TestEvaluationOriginRejectsForeignMissingAndChangedStoredRows(t *testing.T) {
	for _, name := range []string{
		"tenant", "kb", "knowledge", "content", "disabled", "metadata", "duplicate-id", "missing",
	} {
		t.Run(name, func(t *testing.T) {
			_, _, input, chunks := evaluationOriginFixture(t)
			switch name {
			case "tenant":
				chunks[0].TenantID = 8
			case "kb":
				chunks[0].KnowledgeBaseID = "foreign"
			case "knowledge":
				chunks[0].KnowledgeID = "foreign"
			case "content":
				chunks[0].Content = "R1 | code 123 | rate 12.5%"
			case "disabled":
				chunks[0].IsEnabled = false
			case "metadata":
				chunks[0].Metadata = nil
			case "duplicate-id":
				chunks[1].ID = chunks[0].ID
			case "missing":
				chunks = chunks[:1]
			}
			_, err := buildEvaluationManifest(input, "document", chunks)
			require.Error(t, err)
		})
	}
}

func TestEvaluationOriginRankSlotsAndIndependentCitationBodies(t *testing.T) {
	_, _, input, chunks := evaluationOriginFixture(t)
	manifest, err := buildEvaluationManifest(input, "document", chunks)
	require.NoError(t, err)
	row := &types.SearchResult{
		ID: chunks[0].ID, KnowledgeID: "document", KnowledgeBaseID: "isolated",
		Content: chunks[0].Content, ChunkMetadata: chunks[0].Metadata,
	}
	foreign := *row
	foreign.KnowledgeBaseID = "foreign"
	changed := *row
	changed.Content += " changed"
	metadata := *row
	metadata.ChunkMetadata = nil
	expanded := *row
	expanded.CitationSources = []*types.SearchResult{row, row}
	results := []*types.SearchResult{row, row, nil, &foreign, &changed, &metadata, &expanded}
	origins := evaluationResultOrigins(manifest, results)
	require.Len(t, origins, len(results), "preserve duplicate and unresolved rank slots")
	statuses := make([]string, len(origins))
	for i := range origins {
		statuses[i] = origins[i].Status
	}
	require.Equal(t, []string{
		"verified_stored_chunk", "verified_stored_chunk", "missing_result", "unbound_result",
		"expanded_or_changed_body", "origin_metadata_mismatch", "expanded_or_changed_body",
	}, statuses)
	require.Nil(t, origins[6].EntryIndex, "a main chunk cannot bless an expanded multi-source body")
	citations := evaluationResultOrigins(manifest, expanded.CitationSources)
	require.Len(t, citations, 2)
	require.Equal(t, "verified_stored_chunk", citations[0].Status)
	require.Equal(t, "not_recorded", evaluationResultOrigins(nil, []*types.SearchResult{row})[0].Status)
}

func TestEvaluationOriginContextCannotFollowTenantKBOrTextChanges(t *testing.T) {
	_, _, input, chunks := evaluationOriginFixture(t)
	kb := &types.KnowledgeBase{ID: "isolated", TenantID: 7}
	ctx := types.WithExecutionTenant(t.Context(), 7)
	plain, err := evaluationParsedOrigin(ctx, kb, 0, chunks[0].Content)
	require.NoError(t, err)
	require.Nil(t, plain, "ordinary passage API keeps its existing metadata")
	ctx = context.WithValue(ctx, evaluationOriginKey{}, input)
	origin, err := evaluationParsedOrigin(ctx, kb, 0, chunks[0].Content)
	require.NoError(t, err)
	require.NotEmpty(t, origin["evaluation_origin"])
	_, err = evaluationParsedOrigin(types.WithExecutionTenant(ctx, 8), kb, 0, chunks[0].Content)
	require.Error(t, err)
	_, err = evaluationParsedOrigin(ctx, &types.KnowledgeBase{ID: "other", TenantID: 7}, 0, chunks[0].Content)
	require.Error(t, err)
	_, err = evaluationParsedOrigin(ctx, kb, 0, "changed")
	require.Error(t, err)
}

func TestEvaluationOriginReceiptReferencesDoNotMultiplyLargeSources(t *testing.T) {
	reference, corpus, input, chunks := evaluationOriginFixture(t)
	for i := range corpus {
		corpus[i].Title = strings.Repeat("t", 800<<10)
	}
	origins, err := prepareEvaluationOrigins(reference, corpus)
	require.NoError(t, err, "legal large source declarations fit the single index manifest")
	input.origins = origins
	var rows []*types.SearchResult
	for i := range chunks {
		raw, err := json.Marshal(origins[i])
		require.NoError(t, err)
		encoded, err := json.Marshal(string(raw))
		require.NoError(t, err)
		metadata, err := json.Marshal(map[string]json.RawMessage{
			"technical_id": json.RawMessage(`123456789012345678901234567890`), "evaluation_origin": encoded,
		})
		require.NoError(t, err)
		chunks[i].Metadata = types.JSON(metadata)
		rows = append(rows, &types.SearchResult{
			ID: chunks[i].ID, KnowledgeID: "document", KnowledgeBaseID: "isolated",
			Content: chunks[i].Content, ChunkMetadata: chunks[i].Metadata,
		})
	}
	manifest, err := buildEvaluationManifest(input, "document", chunks)
	require.NoError(t, err)
	index, err := json.Marshal(manifest)
	require.NoError(t, err)
	require.Greater(t, len(index), 1<<20, "the fixture must actually retain its large declared sources")
	require.Less(t, len(index), evaluationOriginBudget)
	resolved := evaluationResultOrigins(manifest, rows)
	require.Equal(t, "verified_stored_chunk", resolved[0].Status)
	stored := evaluationOriginReceiptResults(rows)
	for i := range rows {
		var before, after map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(rows[i].ChunkMetadata, &before))
		require.NoError(t, json.Unmarshal(stored[i].ChunkMetadata, &after))
		require.NotEmpty(t, before["evaluation_origin"], "runtime and original chunk metadata remain intact")
		require.NotContains(t, after, "evaluation_origin")
		require.Equal(t, "123456789012345678901234567890", string(after["technical_id"]))
		require.Equal(t, rows[i].Content, stored[i].Content)
	}
	question, err := json.Marshal(evaluationObservation{
		OriginContract: evaluationOriginContract, Search: stored, Rerank: stored, CitationBodies: stored,
		SearchOrigins: resolved, RerankOrigins: resolved, CitationOrigins: resolved,
	})
	require.NoError(t, err)
	require.Less(t, len(question), 64<<10,
		"rank lists must reference the index manifest rather than copying declarations")
}
