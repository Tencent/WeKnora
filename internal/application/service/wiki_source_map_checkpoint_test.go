package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiSourceRecoveryMapFailureDiagnosticsKeepCodesWithoutErrorBodies(t *testing.T) {
	ctx := physicalcall.WithSourceRecovery(context.Background(), "plan", "source", "version")
	privateError := fmt.Errorf("private document preview: %w", repository.ErrWikiMCPInputsChanged)
	noteWikiSourceMapFailure(ctx, "map_plan_identity", privateError)
	noteWikiSourceMapFailure(ctx, "map_saved_plan_lookup", context.DeadlineExceeded)
	stats := physicalcall.SourceRecoveryCounters(ctx)
	require.Equal(t, []physicalcall.SourceRecoveryFailure{
		{Stage: "map_plan_identity", Reason: "source_inputs_changed"},
		{Stage: "map_saved_plan_lookup", Reason: "deadline_exceeded"},
	}, stats.Failures)
	raw, err := json.Marshal(stats)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private document preview")
}

func TestWikiSourceRecoveryMapReplayDiagnosticsRetainOnlyPhysicalIdentity(t *testing.T) {
	ctx := physicalcall.WithSourceRecovery(context.Background(), "plan", "source", "version")
	err := fmt.Errorf("private model message: %w", &physicalcall.ReplayBlockedError{
		PhysicalCallID: strings.Repeat("a", 32), Outcome: "http_success", ProviderRequestID: "private gateway value",
	})
	noteWikiSourceMapFailure(ctx, "map_source_processing", err)
	stats := physicalcall.SourceRecoveryCounters(ctx)
	require.Equal(t, []physicalcall.SourceRecoveryFailure{{
		Stage: "map_source_processing", Reason: "model_result_unresolved",
		PhysicalCallID: strings.Repeat("a", 32), PhysicalOutcome: "http_success",
	}}, stats.Failures)
	raw, err := json.Marshal(stats)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private model message")
	require.NotContains(t, string(raw), "private gateway value")
}

func TestWikiInputTracePostgresDurableMapRestoresTransitiveInputs(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	addWikiSelectionDocument(t, f.DB, "map-co-source", "web", "completed", "enabled")
	repo := repository.NewWikiPageRepository(f.DB)
	begin := func() context.Context {
		ctx, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
		require.NoError(t, err)
		return ctx
	}
	ctx := begin()
	coTrace, _ := repository.StartWikiInputTrace(ctx, "map-co-source")
	co := &types.WikiPage{
		ID:              "map-co-page",
		TenantID:        1,
		KnowledgeBaseID: "public-two",
		Slug:            "concept/map-co",
		Title:           "Shared metadata",
		Content:         "Verified co-source facts",
		Status:          "published",
		PageType:        "concept",
		Version:         1,
		SourceRefs:      types.StringArray{"map-co-source"},
	}
	require.NoError(t, repo.Create(coTrace, co))
	mapCtx, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	_, err := repo.GetBySlug(mapCtx, "public-two", co.Slug)
	require.NoError(t, err)
	key := strings.Repeat("a", 64)
	content := json.RawMessage(`{"result":{"source":"public-two-doc"},"updates":[{"fact":"verified map output"}]}`)
	require.NoError(t, repository.SaveWikiSourceMapCheckpoint(mapCtx, repo, key, content))
	require.NoError(
		t,
		repository.SaveWikiSourceMapCheckpoint(mapCtx, repo, key, content),
		"lost acknowledgements must not duplicate Map receipts",
	)
	ctx = begin()
	restored, _ := repository.StartWikiInputTrace(ctx, "public-two-doc")
	raw, found, err := repository.LoadWikiSourceMapCheckpoint(restored, repo, key)
	require.NoError(t, err)
	require.True(t, found)
	require.JSONEq(t, string(content), string(raw))
	page := &types.WikiPage{
		ID:              "map-restored-page",
		TenantID:        1,
		KnowledgeBaseID: "public-two",
		Slug:            "concept/map-restored",
		Title:           "Restored plan",
		Content:         "New page from saved Map facts",
		Status:          "published",
		PageType:        "concept",
		Version:         1,
		SourceRefs:      types.StringArray{"public-two-doc"},
	}
	require.NoError(t, repo.Create(restored, page))
	var sources int
	require.NoError(
		t,
		f.DB.Raw("SELECT count(*) FROM wiki_mcp_provenance "+
			"v,jsonb_object_keys(v.source_versions::jsonb) WHERE v.page_id=?", page.ID).
			Scan(&sources).
			Error,
	)
	require.Equal(t, 2, sources, "a single citation must not drop the actual cached co-source closure")
	// Exercise the mandatory production query guard as well as model hooks.
	types.EnableLegacyReadGuards(f.DB)
	before, err := repository.WikiSourceManualIntent(ctx, repo)
	require.NoError(t, err)
	// Revision metadata must invalidate reuse without authorizing its old body.
	history := &types.WikiPageRevision{
		ID: "manual-intent-revision", TenantID: 1, KnowledgeBaseID: "public-two",
		PageID: co.ID, Slug: co.Slug, Version: 2, EditSource: "user",
		Content: "Historical private body must remain denied",
	}
	require.NoError(t, f.DB.Create(history).Error)
	withHistory, err := repository.WikiSourceManualIntent(ctx, repo)
	require.NoError(t, err)
	require.NotEqual(t, before, withHistory)
	var denied types.WikiPageRevision
	require.ErrorIs(t, f.DB.WithContext(ctx).Where("id=?", history.ID).Take(&denied).Error,
		types.ErrLegacySourceRestricted)
	require.Empty(t, denied.Content)
	before = withHistory
	require.NoError(
		t,
		f.DB.Exec("UPDATE wiki_pages SET title='User renamed title',last_edit_source='user' WHERE id=?", co.ID).Error,
	)
	after, err := repository.WikiSourceManualIntent(begin(), repo)
	require.NoError(t, err)
	require.NotEqual(t, before, after)
	require.NoError(
		t,
		f.DB.Exec(
			"UPDATE chunks SET content=content || ' changed actual inputs' WHERE "+
				"knowledge_id='map-co-source'",
		).Error,
	)
	changed, _ := repository.StartWikiInputTrace(begin(), "public-two-doc")
	raw, found, err = repository.LoadWikiSourceMapCheckpoint(changed, repo, key)
	require.NoError(t, err)
	require.False(t, found)
	require.Empty(t, raw, "changed actual co-source inputs must not reuse a saved plan")
	var rows int64
	require.NoError(
		t,
		f.DB.Model(&types.TaskPendingOp{}).Where("scope='wiki_source_map_checkpoint'").Count(&rows).Error,
	)
	require.EqualValues(t, 1, rows)
}
