package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type derivedRefreshModel struct {
	templateCaptureChatModel
	answer string
	fail   bool
	calls  int
	hook   func()
}

func TestWikiDerivedRefreshOutputContract(t *testing.T) {
	for _, tc := range []struct {
		name, answer     string
		supported, valid bool
	}{
		{
			"json_supported",
			`{"supported":true,"summary":"Current facts","markdown":"# Subject\n\nCurrent verified facts."}`,
			true, true,
		},
		{"json_historical", `{"supported":false,"summary":"","markdown":""}`, false, true},
		{
			"fenced_json",
			"```json\n{\"supported\":true,\"summary\":\"事实\",\"markdown\":\"# 主题\\n\\n当前事实\"}\n```",
			true, true,
		},
		{"legacy_ascii", "SUMMARY: Facts\n# Subject\nCurrent verified facts.", true, true},
		{"legacy_fullwidth", "  SUMMARY：事实\n# 主题\n当前事实。  ", true, true},
		{"legacy_historical", "WIKI_SUBJECT_UNSUPPORTED", false, true},
		{"summary_without_body", "SUMMARY: Facts", false, false},
		{"missing_support_decision", `{"summary":"Facts","markdown":"# Subject"}`, false, false},
		{"unsupported_with_prose", `{"supported":false,"summary":"","markdown":"Old unsupported prose"}`, false, false},
		{"supported_without_body", `{"supported":true,"summary":"Facts","markdown":""}`, false, false},
		{
			"extra_fields",
			`{"supported":true,"summary":"Facts","markdown":"# Subject","sources":["unknown"]}`,
			false, false,
		},
		{"trailing_object", `{"supported":false,"summary":"","markdown":""}{"supported":true}`, false, false},
		{"unstructured_output", "# Subject\nUnclassified response", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			supported, summary, body, err := parseWikiDerivedRefreshResult(tc.answer)
			if !tc.valid {
				require.ErrorContains(t, err, "wiki_derived_refresh_invalid_output")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.supported, supported)
			if supported {
				require.NotEmpty(t, summary)
				require.NotEmpty(t, body)
			} else {
				require.Empty(t, summary)
				require.Empty(t, body)
			}
		})
	}
}

func checkDerivedSQLiteRefusal(t *testing.T, db *gorm.DB, old *types.WikiPage, err error) bool {
	t.Helper()
	if db.Name() != "sqlite" {
		return false
	}
	// SQLite cannot retain the atomic published presentation snapshot. Keep
	// that production fence: this fixture proves refusal, while native PG
	// exercises successful draft replacement and subsequent publication.
	require.ErrorContains(t, err, "published Wiki snapshot requires PostgreSQL")
	var retained types.WikiPage
	require.NoError(t, db.First(&retained, "id=?", old.ID).Error)
	require.Equal(t, old.Content, retained.Content)
	require.Equal(t, old.Version, retained.Version)
	var revisions int64
	require.NoError(t, db.Model(&types.WikiPageRevision{}).Where("page_id=?", old.ID).Count(&revisions).Error)
	require.Zero(t, revisions)
	return true
}

func (m *derivedRefreshModel) Chat(
	_ context.Context, msg []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	m.calls++
	m.messages = msg
	if m.hook != nil {
		m.hook()
	}
	if m.fail {
		return nil, errors.New("temporary test provider failure")
	}
	return &types.ChatResponse{Content: m.answer}, nil
}

func TestWikiDerivedRefreshSchedulesOmittedSealedPages(t *testing.T) {
	_, svc, old := wikiPublishedSourceRefreshFixture(t, false)
	ctx, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	updates := reconcileWikiDerivedRefresh(ctx, WikiPendingOp{KnowledgeID: "public-two-doc", Op: WikiOpIngest}, nil)
	require.Len(t, updates, 1, "extraction omission cannot leave an invalid current page without durable reduce work")
	require.Equal(t, old.Slug, updates[0].Slug)
	require.True(t, updates[0].DerivedRefresh)
	_, err = svc.wikiService.GetPageBySlug(ctx, "public-two", old.Slug)
	require.ErrorIs(t, err, repository.ErrWikiPageNotFound, "scheduling metadata must not expose stale prose")
}

func TestWikiDerivedRefreshKeepsStaleTitleIdentityWithoutReadingBody(t *testing.T) {
	_, svc, old := wikiPublishedSourceRefreshFixture(t, false)
	ctx, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	updates := reconcileWikiDerivedRefresh(ctx, WikiPendingOp{KnowledgeID: "public-two-doc"}, []SlugUpdate{
		{Slug: "concept/another-romanization", Type: old.PageType, Item: extractedItem{Name: " " + old.Title + " "}},
		{Slug: "entity/different-type", Type: types.WikiPageTypeEntity, Item: extractedItem{Name: old.Title}},
		{Slug: "concept/distinct-subject", Type: old.PageType, Item: extractedItem{Name: old.Title + " distinct"}},
	})
	require.Len(t, updates, 3)
	require.NotContains(t, []string{updates[0].Slug, updates[1].Slug, updates[2].Slug}, "concept/another-romanization")
	require.Equal(t, old.Slug, updates[2].Slug)
	require.True(t, updates[2].DerivedRefresh)
	_, err = svc.wikiService.GetPageBySlug(ctx, "public-two", old.Slug)
	require.ErrorIs(t, err, repository.ErrWikiPageNotFound)
}

// This regression uses only pre-existing APIs and fails on main 1bd713001:
// the model omits a slug, and the old producer emits only a summary update.
func TestWikiNormalRefreshQueuesOmittedSealedPage(t *testing.T) {
	db, svc, old := wikiPublishedSourceRefreshFixture(t, false)
	svc.knowledgeSvc.(*knowledgeService).repo = repository.NewKnowledgeRepository(db)
	svc.chunkRepo = repository.NewChunkRepository(db)
	ctx, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	_, updates, err := svc.mapOneDocumentRecovered(ctx, &wikiReparseModel{},
		WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "public-two"},
		WikiPendingOp{KnowledgeID: "public-two-doc", Op: WikiOpIngest},
		svc.newWikiBatchContext("public-two", nil))
	require.NoError(t, err)
	var queued bool
	for _, update := range updates {
		queued = queued || update.Slug == old.Slug
	}
	require.True(t, queued, "stale sealed page omitted by extraction must retain concrete per-page work")
}

func TestWikiDerivedRefreshCurrentSourcesHistoryAndIdempotency(t *testing.T) {
	for _, unsupported := range []bool{false, true} {
		t.Run(map[bool]string{false: "supported", true: "historical"}[unsupported], func(t *testing.T) {
			db, svc, old := wikiPublishedSourceRefreshFixture(t, false)
			svc.knowledgeSvc.(*knowledgeService).repo = repository.NewKnowledgeRepository(db)
			svc.chunkRepo = repository.NewChunkRepository(db)
			ctx, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
			require.NoError(t, err)
			updates := reconcileWikiDerivedRefresh(ctx,
				WikiPendingOp{KnowledgeID: "public-two-doc", Op: WikiOpIngest}, nil)
			model := &derivedRefreshModel{
				answer: "SUMMARY: Current supported subject\n# Before\n\nCurrent verified source facts.",
			}
			if unsupported {
				model.answer = "WIKI_SUBJECT_UNSUPPORTED"
			}
			changed, _, _, err := svc.reduceSlugUpdates(
				ctx, model, "public-two", old.Slug, updates, 1, &WikiBatchContext{}, nil)
			if !unsupported && checkDerivedSQLiteRefusal(t, db, old, err) {
				return
			}
			require.NoError(t, err)
			require.True(t, changed)
			require.NotContains(t, model.messages[0].Content, old.Content)
			require.Contains(t, model.messages[0].Content, "current_verified_sources")
			var page types.WikiPage
			require.NoError(t, db.First(&page, "id=?", old.ID).Error)
			require.Equal(t, old.Slug, page.Slug)
			require.Equal(t, old.SourceRefs, page.SourceRefs)
			require.Greater(t, page.Version, old.Version)
			var history types.WikiPageRevision
			require.NoError(t, db.First(&history, "page_id=? AND version=?", old.ID, old.Version).Error)
			require.Equal(t, old.Content, history.Content)
			var metadata struct {
				Proofs []struct {
					RevisionID     string            `json:"revision_id"`
					Version        int               `json:"version"`
					SourceVersions map[string]string `json:"source_versions"`
					SourceRefs     types.StringArray `json:"source_refs"`
				} `json:"wiki_derived_revision_proofs"`
			}
			require.NoError(t, json.Unmarshal(page.PageMetadata, &metadata))
			require.Len(t, metadata.Proofs, 1)
			require.Equal(t, history.ID, metadata.Proofs[0].RevisionID)
			require.Equal(t, old.Version, metadata.Proofs[0].Version)
			require.Equal(t, old.SourceRefs, metadata.Proofs[0].SourceRefs)
			require.NotEmpty(t, metadata.Proofs[0].SourceVersions["public-two-doc"])
			if unsupported {
				require.Equal(t, types.WikiPageStatusArchived, page.Status)
				require.NotContains(t, page.Content, old.Content)
			}
			calls := model.calls
			changed, _, _, err = svc.reduceSlugUpdates(
				ctx, model, "public-two", old.Slug, updates, 1, &WikiBatchContext{}, nil)
			require.NoError(t, err)
			require.False(t, changed)
			require.Equal(t, calls, model.calls, "already valid page cannot incur another model call")
		})
	}
}

func TestWikiDerivedRefreshHistoricalSubjectReevaluatesWhenSourceChanges(t *testing.T) {
	db, svc, old := wikiPublishedSourceRefreshFixture(t, false)
	svc.knowledgeSvc.(*knowledgeService).repo = repository.NewKnowledgeRepository(db)
	svc.chunkRepo = repository.NewChunkRepository(db)
	ctx, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	model := &derivedRefreshModel{answer: "WIKI_SUBJECT_UNSUPPORTED"}
	updates := reconcileWikiDerivedRefresh(ctx, WikiPendingOp{KnowledgeID: "public-two-doc"}, nil)
	changed, _, _, err := svc.reduceSlugUpdates(
		ctx, model, "public-two", old.Slug, updates, 1, &WikiBatchContext{}, nil)
	require.NoError(t, err)
	require.True(t, changed)
	var archived types.WikiPage
	require.NoError(t, db.First(&archived, "id=?", old.ID).Error)
	require.Equal(t, types.WikiPageStatusArchived, archived.Status)

	unchanged, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	require.Empty(t, reconcileWikiDerivedRefresh(unchanged, WikiPendingOp{KnowledgeID: "public-two-doc"}, nil),
		"unchanged historical notices cannot repeatedly incur generation work")
	require.NoError(t, db.Model(&types.Chunk{}).Where("knowledge_id=?", "public-two-doc").
		Update("content", "Current source explicitly supports this subject and its relationship.").Error)
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id=?", "public-two-doc").
		Update("title", "A new verified source revision").Error)
	current, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	updates = reconcileWikiDerivedRefresh(current, WikiPendingOp{KnowledgeID: "public-two-doc"}, nil)
	require.Len(t, updates, 1, "a new source revision must reconsider its historical topic")
	require.Equal(t, old.Slug, updates[0].Slug)
	model.answer = "SUMMARY: Current supported relationship\n# Before\nThe current source supports this relationship."
	changed, _, _, err = svc.reduceSlugUpdates(current, model, "public-two", old.Slug, updates, 1,
		&WikiBatchContext{}, nil)
	if db.Name() == "sqlite" && err != nil {
		require.ErrorContains(t, err, "published Wiki snapshot requires PostgreSQL")
		var retained types.WikiPage
		require.NoError(t, db.First(&retained, "id=?", old.ID).Error)
		require.Equal(t, archived.Content, retained.Content)
		require.Equal(t, archived.Version, retained.Version)
		return
	}
	require.NoError(t, err)
	require.True(t, changed)
	var restored types.WikiPage
	require.NoError(t, db.First(&restored, "id=?", old.ID).Error)
	require.Equal(t, old.Slug, restored.Slug)
	require.Equal(t, types.WikiPageStatusDraft, restored.Status)
	require.Greater(t, restored.Version, archived.Version)
	require.Contains(t, model.messages[0].Content, "Current source explicitly supports")
	require.NotContains(t, model.messages[0].Content, archived.Content)
	var metadata struct {
		Lifecycle struct {
			State string `json:"state"`
		} `json:"wiki_derived_refresh"`
		Proofs []json.RawMessage `json:"wiki_derived_revision_proofs"`
	}
	require.NoError(t, json.Unmarshal(restored.PageMetadata, &metadata))
	require.Equal(t, "current", metadata.Lifecycle.State)
	require.Len(t, metadata.Proofs, 2, "retain both original-body and historical-notice evidence")
	var history types.WikiPageRevision
	require.NoError(t, db.First(&history, "page_id=? AND version=?", old.ID, old.Version).Error)
	require.Equal(t, old.Content, history.Content)
	require.NoError(t, db.First(&types.WikiPageRevision{}, "page_id=? AND version=?", old.ID, archived.Version).Error)
}

func TestWikiDerivedRefreshHistoricalSubjectRequiresAllChangedSources(t *testing.T) {
	db, svc, old := wikiPublishedSourceRefreshFixture(t, true)
	svc.knowledgeSvc.(*knowledgeService).repo = repository.NewKnowledgeRepository(db)
	svc.chunkRepo = repository.NewChunkRepository(db)
	ctx, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	model := &derivedRefreshModel{answer: "WIKI_SUBJECT_UNSUPPORTED"}
	updates := reconcileWikiDerivedRefresh(ctx, WikiPendingOp{KnowledgeID: "public-two-doc"}, nil)
	changed, _, _, err := svc.reduceSlugUpdates(
		ctx, model, "public-two", old.Slug, updates, 1, &WikiBatchContext{}, nil)
	require.NoError(t, err)
	require.True(t, changed)
	var archived types.WikiPage
	require.NoError(t, db.First(&archived, "id=?", old.ID).Error)
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id=?", "other-current").
		Update("title", "A different dependency changed").Error)
	_, err = svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.ErrorIs(t, err, repository.ErrWikiMCPUnverified,
		"a delivery cannot authorize a different changed dependency")
	var retained types.WikiPage
	require.NoError(t, db.First(&retained, "id=?", old.ID).Error)
	require.Equal(t, archived.Content, retained.Content)
	require.Equal(t, archived.Version, retained.Version)
	require.Equal(t, 1, model.calls)
}

func TestWikiDerivedRefreshFailureAndConcurrentChangeKeepOldPage(t *testing.T) {
	for _, mode := range []string{"provider", "source", "page"} {
		t.Run(mode, func(t *testing.T) {
			db, svc, old := wikiPublishedSourceRefreshFixture(t, false)
			svc.knowledgeSvc.(*knowledgeService).repo = repository.NewKnowledgeRepository(db)
			svc.chunkRepo = repository.NewChunkRepository(db)
			ctx, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
			require.NoError(t, err)
			updates := reconcileWikiDerivedRefresh(ctx,
				WikiPendingOp{KnowledgeID: "public-two-doc", Op: WikiOpIngest}, nil)
			model := &derivedRefreshModel{answer: "SUMMARY: verified\n# Before\nNew body", fail: mode == "provider"}
			if mode != "provider" {
				model.hook = func() {
					if mode == "source" {
						require.NoError(t, db.Model(&types.Knowledge{}).Where("id=?", "public-two-doc").
							Update("title", "concurrent source revision").Error)
					} else {
						require.NoError(t, db.Exec("UPDATE wiki_pages SET summary=? WHERE id=?",
							"concurrent human metadata", old.ID).Error)
					}
				}
			}
			changed, _, _, err := svc.reduceSlugUpdates(
				ctx, model, "public-two", old.Slug, updates, 1, &WikiBatchContext{}, nil)
			require.Error(t, err)
			require.False(t, changed)
			var page types.WikiPage
			require.NoError(t, db.First(&page, "id=?", old.ID).Error)
			require.Equal(t, old.Content, page.Content)
			require.Equal(t, old.Version, page.Version)
			var count int64
			require.NoError(t, db.Model(&types.WikiPageRevision{}).Where("page_id=?", old.ID).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}

func TestWikiDerivedRefreshChecksEveryDependency(t *testing.T) {
	for _, changedOther := range []bool{false, true} {
		name := map[bool]string{false: "complete_closure", true: "concurrent_other_source"}[changedOther]
		t.Run(name, func(t *testing.T) {
			db, svc, old := wikiPublishedSourceRefreshFixture(t, true)
			svc.knowledgeSvc.(*knowledgeService).repo = repository.NewKnowledgeRepository(db)
			svc.chunkRepo = repository.NewChunkRepository(db)
			ctx, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
			require.NoError(t, err)
			updates := reconcileWikiDerivedRefresh(ctx,
				WikiPendingOp{KnowledgeID: "public-two-doc", Op: WikiOpIngest}, nil)
			model := &derivedRefreshModel{answer: "SUMMARY: shared subject\n# Before\nCurrent facts from both sources."}
			if changedOther {
				model.hook = func() {
					require.NoError(t, db.Model(&types.Knowledge{}).
						Where("id=?", "other-current").
						Update("title", "other dependency changed during model call").Error)
				}
			}
			changed, _, _, err := svc.reduceSlugUpdates(
				ctx, model, "public-two", old.Slug, updates, 1, &WikiBatchContext{}, nil)
			if changedOther {
				require.Error(t, err)
				require.False(t, changed)
			} else {
				if checkDerivedSQLiteRefusal(t, db, old, err) {
					return
				}
				require.NoError(t, err)
				require.True(t, changed)
				require.Contains(t, model.messages[0].Content, "other-current")
				require.Contains(t, model.messages[0].Content, "public-two-doc")
				var current types.WikiPage
				require.NoError(t, db.First(&current, "id=?", old.ID).Error)
				require.Equal(t, old.SourceRefs, current.SourceRefs)
			}
		})
	}
}

func TestWikiDerivedRefreshCannotSupersedeBusinessWork(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ops     []WikiPendingOp
		want    int64
		refresh bool
	}{
		{"queued_ingest_then_repair", []WikiPendingOp{
			{Op: WikiOpIngest, KnowledgeID: "source", Attempt: 7},
			{Op: WikiOpIngest, KnowledgeID: "source", DerivedRefreshOnly: true},
		}, 1, false},
		{"queued_retract_then_repair", []WikiPendingOp{
			{Op: WikiOpRetract, KnowledgeID: "source"},
			{Op: WikiOpIngest, KnowledgeID: "source", DerivedRefreshOnly: true},
		}, 1, false},
		{"repair_then_business", []WikiPendingOp{
			{Op: WikiOpIngest, KnowledgeID: "source", DerivedRefreshOnly: true},
			{Op: WikiOpIngest, KnowledgeID: "source", Attempt: 8},
		}, 2, false},
		{"latest_business_preserved", []WikiPendingOp{
			{Op: WikiOpIngest, KnowledgeID: "source", Attempt: 7},
			{Op: WikiOpRetract, KnowledgeID: "source"},
			{Op: WikiOpIngest, KnowledgeID: "source", DerivedRefreshOnly: true},
		}, 2, false},
		{"repair_only_idempotent", []WikiPendingOp{
			{Op: WikiOpIngest, KnowledgeID: "source", DerivedRefreshOnly: true},
			{Op: WikiOpIngest, KnowledgeID: "source", DerivedRefreshOnly: true},
		}, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rows []*types.TaskPendingOp
			for i, op := range tc.ops {
				payload, err := json.Marshal(op)
				require.NoError(t, err)
				rows = append(rows, &types.TaskPendingOp{ID: int64(i + 1), Payload: payload})
			}
			svc := &wikiIngestService{}
			ops, ids := svc.decodePendingRows(context.Background(), rows)
			require.Len(t, ops, 1)
			require.Len(t, ids, len(rows))
			require.Equal(t, tc.want, ops[0].dbID)
			require.Equal(t, tc.refresh, ops[0].DerivedRefreshOnly)
			require.Equal(t, tc.ops[tc.want-1].Attempt, ops[0].Attempt)
			require.Equal(t, tc.ops[tc.want-1].Op, ops[0].Op)
		})
	}
}

func TestWikiDerivedRefreshRetryReusesValidPageWithoutModel(t *testing.T) {
	db, svc, old := wikiPublishedSourceRefreshFixture(t, false)
	svc.knowledgeSvc.(*knowledgeService).repo = repository.NewKnowledgeRepository(db)
	svc.chunkRepo = repository.NewChunkRepository(db)
	ctx, err := svc.personalWikiProofContext(context.Background(), "public-two", "public-two-doc")
	require.NoError(t, err)
	updates := reconcileWikiDerivedRefresh(ctx,
		WikiPendingOp{KnowledgeID: "public-two-doc", Op: WikiOpIngest}, nil)
	model := &derivedRefreshModel{answer: "SUMMARY: repaired subject\n# Before\nCurrent verified facts."}
	_, _, _, err = svc.reduceSlugUpdates(
		ctx, model, "public-two", old.Slug, updates, 1, &WikiBatchContext{}, nil)
	if checkDerivedSQLiteRefusal(t, db, old, err) {
		return
	}
	require.NoError(t, err)
	calls := model.calls
	retry := []SlugUpdate{{
		Slug: old.Slug, Type: types.WikiPageTypeConcept,
		KnowledgeID: "public-two-doc", SourceRef: "public-two-doc", RetryExisting: true,
	}}
	changed, _, _, err := svc.reduceSlugUpdates(
		ctx, model, "public-two", old.Slug, retry, 1, &WikiBatchContext{}, nil)
	require.NoError(t, err)
	require.True(t, changed, "a completed draft must still reach publication")
	require.Equal(t, calls, model.calls, "valid completed pages must not repeat model generation on sibling failure")
	page, err := svc.wikiService.GetPageBySlug(ctx, "public-two", old.Slug)
	require.NoError(t, err)
	page.Status = types.WikiPageStatusPublished
	require.NoError(t, svc.wikiService.UpdatePageMeta(ctx, page))
	changed, action, _, err := svc.reduceSlugUpdates(
		ctx, model, "public-two", old.Slug, retry, 1, &WikiBatchContext{}, nil)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, "reuse", action, "current producer proof must still reach a lost finalize handoff")
	require.Equal(t, calls, model.calls)
	require.False(t, wikiOnlyRetryContributions(ctx, page, []SlugUpdate{
		{KnowledgeID: "public-two-doc"},
	}), "a fresh source operation is not an idempotent retry")
	require.False(t, wikiOnlyRetryContributions(ctx, page, []SlugUpdate{
		{KnowledgeID: "unknown-new-contribution", RetryExisting: true},
	}), "an unrepresented contribution cannot be skipped")
}
