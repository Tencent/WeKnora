package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiInputTracePostgresOrdinaryMapResumesZeroFailureHandoff(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	addWikiSelectionDocument(t, f.DB, "co-source", "web", "completed", "enabled")
	pages := &wikiPageService{repo: repository.NewWikiPageRepository(f.DB)}
	begin := func() context.Context {
		ctx, _, err := repository.BeginWikiDocumentRefreshGeneration(
			context.Background(), pages.repo, "public-two",
		)
		require.NoError(t, err)
		return ctx
	}
	row := types.TaskPendingOp{
		TenantID: 1, Scope: "knowledge_base", ScopeID: "public-two",
		TaskType: "wiki:ingest", Op: "ingest", DedupKey: "public-two-doc",
		Payload: json.RawMessage(`{"op":"ingest","knowledge_id":"public-two-doc","attempt":1}`),
	}
	require.NoError(t, f.DB.Create(&row).Error)
	op := WikiPendingOp{Op: WikiOpIngest, KnowledgeID: "public-two-doc", Attempt: 1, dbID: row.ID}
	payload := WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "public-two"}
	batch := &WikiBatchContext{}
	chat := &wikiStageChat{}
	model := &usageRecordingChat{inner: chat, modelID: "capture", modelFingerprint: strings.Repeat("a", 64)}
	service := func() *wikiIngestService { return &wikiIngestService{wikiService: pages} }
	ctx, _ := repository.StartWikiInputTrace(begin(), "public-two-doc", "co-source")
	key, err := service().wikiSourceMapKey(ctx, model, payload, op, batch)
	require.NoError(t, err)
	require.Len(t, key, 64, "ordinary owned operations need a durable Map plan too")
	result := &docIngestResult{KnowledgeID: op.KnowledgeID, DocTitle: "Synthetic source"}
	updates := []SlugUpdate{{
		Slug: "concept/committed", Type: "concept", KnowledgeID: op.KnowledgeID, OperationID: row.ID,
	}}
	require.NoError(t, service().saveSourceMap(ctx, key, result, updates))
	page := &types.WikiPage{
		ID: "committed", TenantID: 1, KnowledgeBaseID: "public-two", Slug: updates[0].Slug,
		Title: "Committed", Content: "Verified contribution", Status: "published", PageType: "concept",
		Version: 1, LastEditSource: "pipeline", SourceRefs: types.StringArray{op.KnowledgeID},
	}
	require.NoError(t, pages.repo.Create(ctx, page))
	// This control/lifecycle write changes admission epochs, not actual inputs.
	// A deadline handoff deliberately leaves the original failure count at zero.
	require.NoError(t, f.DB.Exec("UPDATE knowledges SET updated_at=updated_at + interval '1 second' "+
		"WHERE id='public-two-doc'").Error)
	resumed := begin()
	resumedKey, err := service().wikiSourceMapKey(resumed, model, payload, op, batch)
	require.NoError(t, err)
	require.Equal(t, key, resumedKey)
	restored, replay, err := service().mapOneDocumentRecovered(resumed, model, payload, op, batch)
	require.NoError(t, err)
	require.Equal(t, result.KnowledgeID, restored.KnowledgeID)
	require.Len(t, replay, 1)
	require.True(t, replay[0].RetryExisting, "resumption is independent of fail_count")
	require.True(t, wikiOnlyRetryContributions(resumed, page, replay))
	require.Zero(t, chat.calls, "a completed Map and current page must not repeat a paid call")
	var kept types.TaskPendingOp
	require.NoError(t, f.DB.First(&kept, row.ID).Error)
	require.Zero(t, kept.FailCount)
	require.Equal(t, "knowledge_base", kept.Scope)
	require.JSONEq(t, string(row.Payload), string(kept.Payload))
	for _, change := range []string{"operation", "attempt", "model", "instructions"} {
		t.Run(change, func(t *testing.T) {
			changedOp, changedModel := op, *model
			changedBatch := &WikiBatchContext{ContentInstructions: batch.ContentInstructions}
			switch change {
			case "operation":
				changedOp.dbID++
			case "attempt":
				changedOp.Attempt++
			case "model":
				changedModel.modelFingerprint = strings.Repeat("b", 64)
			case "instructions":
				changedBatch.ContentInstructions = "Changed verified instruction"
			}
			changedKey, err := service().wikiSourceMapKey(resumed, &changedModel, payload, changedOp, changedBatch)
			require.NoError(t, err)
			require.NotEqual(t, key, changedKey)
		})
	}
	_, err = service().wikiSourceMapKey(resumed, model,
		WikiIngestPayload{TenantID: 2, KnowledgeBaseID: "public-two"}, op, batch)
	require.ErrorIs(t, err, repository.ErrWikiMCPInputsChanged)
	legacyKey, err := service().wikiSourceMapKey(context.Background(), model, payload, op, batch)
	require.NoError(t, err)
	require.Empty(t, legacyKey, "unproved legacy contexts must keep their existing behavior")

	// The saved plan's co-source is a real input even though it is not a
	// direct citation. A changed co-source must prevent both plan and page reuse.
	require.NoError(t, f.DB.Exec("UPDATE chunks SET content=content || ' changed co-source' "+
		"WHERE knowledge_id='co-source'").Error)
	changed := begin()
	_, _, found, err := service().loadSourceMap(changed, key, op)
	require.NoError(t, err)
	require.False(t, found)
	require.False(t, wikiOnlyRetryContributions(changed, page, replay))
	require.Zero(t, chat.calls)
	// Human intent remains a separate invalidation fence, even for a row
	// whose old body is no longer readable in generation.
	require.NoError(t, f.DB.Exec("UPDATE wiki_pages SET last_edit_source='user' WHERE id=?", page.ID).Error)
	manualKey, err := service().wikiSourceMapKey(begin(), model, payload, op, batch)
	require.NoError(t, err)
	require.NotEqual(t, key, manualKey)
	require.NoError(t, f.DB.Exec("UPDATE chunks SET content=content || ' changed source' "+
		"WHERE knowledge_id='public-two-doc'").Error)
	changedSourceKey, err := service().wikiSourceMapKey(begin(), model, payload, op, batch)
	require.NoError(t, err)
	require.NotEqual(t, manualKey, changedSourceKey)
	require.NoError(t, f.DB.Exec("UPDATE knowledges SET enable_status='disabled' "+
		"WHERE id='public-two-doc'").Error)
	_, err = service().wikiSourceMapKey(begin(), model, payload, op, batch)
	require.ErrorIs(t, err, repository.ErrWikiMCPInputsChanged)
	require.Zero(t, chat.calls)
}
