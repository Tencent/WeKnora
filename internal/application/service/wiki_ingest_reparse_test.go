package service

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type wikiReparseChunks struct {
	citedChunkRepo
}

func (wikiReparseChunks) ListChunksByKnowledgeIDAndTypes(
	context.Context, uint64, string, []types.ChunkType,
) ([]*types.Chunk, error) {
	return []*types.Chunk{citationChunk("chunk-1",
		"The PMP certification requires professional project management experience and a qualifying examination.")}, nil
}

// Route by prompt purpose because summary and citation calls run concurrently.
type wikiReparseModel struct {
	templateCaptureChatModel
	candidates   string
	summaryLinks string
}

func (m *wikiReparseModel) Chat(
	ctx context.Context, _ []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	purpose, _ := types.LLMCallMetadataFromContext(ctx)
	var content string
	switch purpose {
	case "wiki_candidate_slug":
		content = m.candidates
		if content == "" {
			content = `{"entities": [], "concepts": []}`
		}
	case "wiki_summary":
		content = "SUMMARY: Updated certification requirements\n# Certification\n\n" +
			"PMP requires experience and an examination." + m.summaryLinks
	case "wiki_chunk_citation":
		content = `{"citations": {}, "new_slugs": []}`
	default:
		return nil, fmt.Errorf("unexpected prompt purpose: %s", purpose)
	}
	return &types.ChatResponse{Content: content}, nil
}

func TestWikiReparsePreservesPagesOmittedByExtraction(t *testing.T) {
	for _, refs := range []types.StringArray{{"kn-1"}, {"kn-1|Certification", "kn-2"}} {
		t.Run(fmt.Sprintf("sources=%d", len(refs)), func(t *testing.T) {
			ctx := context.Background()
			const body = "# PMP\n\nPMP requires professional project management experience."
			pageSvc, page := newWikiWriteGuardStore(t, body)
			page.SourceRefs = refs
			require.NoError(t, pageSvc.UpdatePageMeta(ctx, page))
			svc := &wikiIngestService{
				wikiService: pageSvc,
				chunkRepo:   &wikiReparseChunks{},
				knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
					return &types.Knowledge{ID: "kn-1", Title: "Certification"}, nil
				}},
			}
			batchCtx := &WikiBatchContext{
				SummaryContentByKnowledgeID: func(context.Context, string) string { return body },
				SlugTitleMany:               func(context.Context, []string) map[string]string { return nil },
			}
			result, updates, err := svc.mapOneDocument(ctx,
				&wikiReparseModel{},
				WikiIngestPayload{TenantID: 1, KnowledgeBaseID: page.KnowledgeBaseID},
				WikiPendingOp{KnowledgeID: "kn-1", Op: WikiOpIngest}, batchCtx)
			require.NoError(t, err)
			require.NotNil(t, result)
			for _, update := range updates {
				require.NotEqual(t, page.Slug, update.Slug,
					"missing extraction is not evidence that the source was deleted")
			}
			require.Len(t, updates, 1, "the document summary should still be refreshed")
			require.Equal(t, types.WikiPageTypeSummary, updates[0].Type)

			after, err := pageSvc.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
			require.NoError(t, err)
			require.Equal(t, body, after.Content)
			require.Equal(t, refs, after.SourceRefs)
		})
	}
}

func TestWikiReparseSwapPreservesSourceAndDoesNotRequestRemovalNotice(t *testing.T) {
	ctx := context.Background()
	pageSvc, page := newWikiWriteGuardStore(t, "# PMP\n\nPrevious certification requirements.")
	page.SourceRefs = types.StringArray{"kn-1|Certification"}
	require.NoError(t, pageSvc.UpdatePageMeta(ctx, page))
	svc := &wikiIngestService{
		wikiService: pageSvc,
		knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
			return &types.Knowledge{ID: "kn-1"}, nil
		}},
	}
	const updatedBody = "# PMP\n\nUpdated certification requirements."
	model := &templateCaptureChatModel{response: "SUMMARY: Certification\n" + updatedBody}
	batchCtx := &WikiBatchContext{
		SummaryContentByKnowledgeID: func(context.Context, string) string { return "Other source contribution." },
		SlugTitleMany:               func(context.Context, []string) map[string]string { return nil },
	}
	updates := []SlugUpdate{
		{
			Slug: page.Slug, Type: "retract", KnowledgeID: "kn-1",
			RetractDocContent: "Previous certification requirements.",
		},
		{
			Slug: page.Slug, Type: types.WikiPageTypeEntity, KnowledgeID: "kn-1", SourceRef: "kn-1",
			Item: extractedItem{Name: "PMP", Details: "Updated certification requirements."},
		},
	}
	changed, _, failed, deferred, err := svc.reduceSlugUpdates(
		ctx, model, page.KnowledgeBaseID, page.Slug, updates, 1, batchCtx, nil)
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, failed)
	require.False(t, deferred)
	require.Len(t, model.messages, 2)
	prompt := model.messages[1].Content
	require.Contains(t, prompt, "Previous certification requirements.")
	require.Contains(t, prompt, "Updated certification requirements.")
	require.Contains(t, prompt, "(no remaining sources)")
	require.NotContains(t, prompt, "This page's primary source document was removed.")
	after, err := pageSvc.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
	require.NoError(t, err)
	require.Equal(t, updatedBody, after.Content)
	require.Equal(t, types.StringArray{"kn-1"}, after.SourceRefs)
}

func TestWikiSourceDeletionStillReconcilesPages(t *testing.T) {
	for _, refs := range []types.StringArray{{"kn-1"}, {"kn-1", "kn-2"}} {
		t.Run(fmt.Sprintf("sources=%d", len(refs)), func(t *testing.T) {
			ctx := context.Background()
			pageSvc, page := newWikiWriteGuardStore(t, "# PMP\n\nCertification requirements.")
			page.SourceRefs = refs
			require.NoError(t, pageSvc.UpdatePageMeta(ctx, page))
			svc, wikiRepo, _, _ := newMoveWikiService(t)
			svc.wikiService = pageSvc
			wikiRepo.pages = []*types.WikiPage{page}
			require.NoError(t, svc.cleanupWikiReferences(ctx, &types.Knowledge{
				ID: "kn-1", KnowledgeBaseID: page.KnowledgeBaseID,
			}, nil))
			after, err := pageSvc.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
			if len(refs) == 1 {
				require.Error(t, err, "deleting the only source must still delete the page")
			} else {
				require.NoError(t, err)
				require.Equal(t, types.StringArray{"kn-2"}, after.SourceRefs)
			}
		})
	}
}

func TestWikiIngestPageLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		limit   int
		pages   []string
		retract bool
	}{
		{name: "unlimited", pages: []string{"summary/kn-1", "entity/pmp", "entity/zeta-controls"}, retract: true},
		{name: "summary only", limit: 1, pages: []string{"summary/kn-1"}},
		{name: "one entity", limit: 2, pages: []string{"summary/kn-1", "entity/pmp"}, retract: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			const priorSummary = "Prior certification requirements."
			pageSvc, page := newWikiWriteGuardStore(t, "# PMP\n\n"+priorSummary)
			sourceRefs := types.StringArray{"kn-1|Certification"}
			page.SourceRefs = sourceRefs
			require.NoError(t, pageSvc.UpdatePageMeta(ctx, page))
			_, err := pageSvc.CreatePage(ctx, &types.WikiPage{
				TenantID:        page.TenantID,
				KnowledgeBaseID: page.KnowledgeBaseID,
				Slug:            "summary/kn-1",
				Title:           "Certification",
				PageType:        types.WikiPageTypeSummary,
				Status:          types.WikiPageStatusPublished,
				Content:         priorSummary,
				SourceRefs:      sourceRefs,
			})
			require.NoError(t, err)
			svc := &wikiIngestService{
				wikiService: pageSvc,
				chunkRepo:   &wikiReparseChunks{},
				knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
					return &types.Knowledge{ID: "kn-1", Title: "Certification"}, nil
				}},
			}
			batchCtx := svc.newWikiBatchContext(page.KnowledgeBaseID, &types.WikiConfig{
				MaxPagesPerIngest: tc.limit,
			})

			result, updates, err := svc.mapOneDocument(ctx,
				&wikiReparseModel{
					candidates: `{
						"entities": [
							{"slug": "entity/zeta-controls", "name": "Zeta Controls"},
							{"slug": "entity/pmp", "name": "PMP"}
						],
						"concepts": []
					}`,
					summaryLinks: " [[entity/pmp|PMP]] and [[entity/zeta-controls|Zeta Controls]].",
				},
				WikiIngestPayload{TenantID: 1, KnowledgeBaseID: page.KnowledgeBaseID},
				WikiPendingOp{KnowledgeID: "kn-1", Op: WikiOpIngest}, batchCtx)
			require.NoError(t, err)
			require.NotNil(t, result)

			var reported, additions, retractions []string
			var summary string
			for _, ref := range result.Pages {
				reported = append(reported, ref.Slug)
			}
			for _, update := range updates {
				if update.Type == "retract" {
					retractions = append(retractions, update.Slug)
					require.Equal(t, priorSummary, update.RetractDocContent)
					continue
				}
				additions = append(additions, update.Slug)
				if update.Type == types.WikiPageTypeSummary {
					summary = update.SummaryBody
				}
			}
			require.ElementsMatch(t, tc.pages, additions)
			require.ElementsMatch(t, tc.pages, reported)
			if tc.retract {
				require.Equal(t, []string{page.Slug}, retractions)
			} else {
				require.Empty(t, retractions)
			}
			require.Contains(t, summary, "[[entity/pmp|PMP]]", "preserve links to existing pages")
			if tc.limit > 0 {
				require.Contains(t, summary, "Zeta Controls")
				require.NotContains(t, summary, "[[entity/zeta-controls")
			}
		})
	}
}

// TestWikiReparseRetractionWithSurvivingSourceDoesNotRequestRemovalNotice pins
// the gate on the empty-page escape hatch: a page that still has a source
// document after a retraction must not be told it may collapse to the
// "(empty page)" notice. Only a page whose sources are all gone qualifies.
func TestWikiReparseRetractionWithSurvivingSourceDoesNotRequestRemovalNotice(t *testing.T) {
	ctx := context.Background()
	pageSvc, page := newWikiWriteGuardStore(t, "# PMP\n\nCertification requirements.")
	page.SourceRefs = types.StringArray{"kn-1|Certification", "kn-2|Handbook"}
	require.NoError(t, pageSvc.UpdatePageMeta(ctx, page))
	svc := &wikiIngestService{
		wikiService: pageSvc,
		knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
			return &types.Knowledge{ID: "kn-1"}, nil
		}},
	}
	const updatedBody = "# PMP\n\nCertification requirements, now from the handbook."
	model := &templateCaptureChatModel{response: "SUMMARY: Certification\n" + updatedBody}
	batchCtx := &WikiBatchContext{
		SummaryContentByKnowledgeID: func(_ context.Context, id string) string {
			if id == "kn-2" {
				return "Handbook contribution."
			}
			return ""
		},
		SlugTitleMany: func(context.Context, []string) map[string]string { return nil },
	}
	updates := []SlugUpdate{{
		Slug: page.Slug, Type: "retract", KnowledgeID: "kn-1",
		RetractDocContent: "Certification requirements.",
	}}
	changed, _, failed, deferred, err := svc.reduceSlugUpdates(
		ctx, model, page.KnowledgeBaseID, page.Slug, updates, 1, batchCtx, nil)
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, failed)
	require.False(t, deferred)
	require.NotEmpty(t, model.messages)
	prompt := model.messages[len(model.messages)-1].Content
	require.Contains(t, prompt, "Handbook contribution.")
	require.NotContains(t, prompt, "(no remaining sources)")
	require.NotContains(t, prompt, "This page's primary source document was removed.")
	after, err := pageSvc.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
	require.NoError(t, err)
	require.Equal(t, updatedBody, after.Content)
	require.Equal(t, types.StringArray{"kn-2|Handbook"}, after.SourceRefs)
}

// TestWikiSourceRefFlowsEndToEndOnSQLite verifies the three top-level Lite/Desktop
// workflows backed by real SQLite repositories (delete knowledge with Wiki,
// reparse existing-slug lookup, and retract batch summary resolution).
func TestWikiSourceRefFlowsEndToEndOnSQLite(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "wiki-e2e.db") + "?_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(
		&types.Tenant{},
		&types.WikiFolder{},
		&types.WikiPage{},
		&types.WikiPageRevision{},
		&types.TaskPendingOp{},
	))

	const (
		tenantID uint64 = 1
		kbID            = "kb-sqlite-e2e"
	)
	require.NoError(t, db.Create(&types.Tenant{ID: tenantID, Name: "sqlite-e2e"}).Error)
	seedWikiTestKnowledgeBase(t, db, kbID, tenantID)

	wikiRepo := repository.NewWikiPageRepository(db)
	pendingRepo := repository.NewTaskPendingOpsRepository(db)
	wikiSvc := NewWikiPageService(wikiRepo, nil, nil, nil, nil, nil)

	createPage := func(slug, pageType, content string, refs types.StringArray) *types.WikiPage {
		t.Helper()
		page, createErr := wikiSvc.CreatePage(ctx, &types.WikiPage{
			TenantID:        tenantID,
			KnowledgeBaseID: kbID,
			Slug:            slug,
			Title:           slug,
			PageType:        pageType,
			Status:          types.WikiPageStatusPublished,
			Content:         content,
			Summary:         "summary of " + slug,
			SourceRefs:      refs,
		})
		require.NoError(t, createErr)
		return page
	}

	// Seed:
	// - single-source summary for doc-1 (bare ref)
	// - shared entity referencing doc-1 (titled) and doc-2 (titled)
	// - surviving summary for doc-2 (titled)
	// - unrelated entity for doc-2 only
	// - index page (must be excluded by reparse/delete)
	createPage("summary/doc-1", types.WikiPageTypeSummary, "Doc 1 summary", types.StringArray{"doc-1"})
	createPage("entity/shared", types.WikiPageTypeEntity, "# Shared\n\nFrom doc-1 and doc-2.",
		types.StringArray{"doc-1|Doc One", "doc-2|Doc Two"})
	createPage("summary/doc-2", types.WikiPageTypeSummary, "Doc 2 summary body",
		types.StringArray{"doc-2|Doc Two"})
	createPage("entity/doc-2-only", types.WikiPageTypeEntity, "# Doc Two Only",
		types.StringArray{"doc-2|Doc Two"})
	createPage("index", types.WikiPageTypeIndex, "# Index", nil)

	// 1) Reparse path: getExistingPageSlugsForKnowledge -> real SQLite ListSlugsBySourceRef.
	ingestSvc := &wikiIngestService{
		wikiService: wikiSvc,
		knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
			return &types.Knowledge{ID: "doc-1", Title: "Doc One"}, nil
		}},
	}
	existingSlugs := ingestSvc.getExistingPageSlugsForKnowledge(ctx, kbID, "doc-1")
	require.Equal(t, map[string]bool{
		"summary/doc-1": true,
		"entity/shared": true,
	}, existingSlugs)

	// 2) Retract path: live ListPagesBySourceRef + newWikiBatchContext
	// (real SQLite ListSummariesByKnowledgeIDs) during reduceSlugUpdates.
	livePages, err := wikiSvc.ListPagesBySourceRef(ctx, kbID, "doc-1")
	require.NoError(t, err)
	require.Len(t, livePages, 2)

	batchCtx := ingestSvc.newWikiBatchContext(kbID, nil)
	model := &templateCaptureChatModel{
		response: "SUMMARY: Shared updated\n# Shared\n\nNow sourced only from Doc Two.",
	}
	changed, _, failed, deferred, err := ingestSvc.reduceSlugUpdates(
		ctx, model, kbID, "entity/shared",
		[]SlugUpdate{{
			Slug:              "entity/shared",
			Type:              "retract",
			KnowledgeID:       "doc-1",
			DocTitle:          "Doc One",
			RetractDocContent: "Doc 1 summary",
		}},
		tenantID, batchCtx, nil,
	)
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, failed)
	require.False(t, deferred)
	require.NotEmpty(t, model.messages)
	// Surviving sibling doc-2's summary must have been fetched via SQLite ListSummariesByKnowledgeIDs.
	prompt := model.messages[len(model.messages)-1].Content
	require.Contains(t, prompt, "Doc 2 summary body")
	require.NotContains(t, prompt, "(no remaining sources)")

	retractedShared, err := wikiSvc.GetPageBySlug(ctx, kbID, "entity/shared")
	require.NoError(t, err)
	require.Equal(t, types.StringArray{"doc-2|Doc Two"}, retractedShared.SourceRefs)

	// Re-attach doc-1 to entity/shared to verify the synchronous delete path next.
	retractedShared.SourceRefs = types.StringArray{"doc-1|Doc One", "doc-2|Doc Two"}
	require.NoError(t, wikiSvc.UpdatePageMeta(ctx, retractedShared))

	// 3) Delete knowledge path: cleanupWikiReferences -> real SQLite ListBySourceRef,
	// deleting single-source pages, stripping shared refs, and persisting retract op.
	delCtx := context.WithValue(ctx, types.TenantIDContextKey, tenantID)
	ks := &knowledgeService{
		wikiRepo:        wikiRepo,
		wikiService:     wikiSvc,
		taskPendingRepo: pendingRepo,
		task:            &folderPruneTaskStub{},
	}
	require.NoError(t, ks.cleanupWikiReferences(delCtx, &types.Knowledge{
		ID:              "doc-1",
		TenantID:        tenantID,
		KnowledgeBaseID: kbID,
		Title:           "Doc One",
	}, nil))

	_, err = wikiSvc.GetPageBySlug(ctx, kbID, "summary/doc-1")
	require.Error(t, err, "single-source summary page must be deleted")

	afterShared, err := wikiSvc.GetPageBySlug(ctx, kbID, "entity/shared")
	require.NoError(t, err)
	require.Equal(t, types.StringArray{"doc-2|Doc Two"}, afterShared.SourceRefs)

	afterUnrelated, err := wikiSvc.GetPageBySlug(ctx, kbID, "entity/doc-2-only")
	require.NoError(t, err)
	require.Equal(t, types.StringArray{"doc-2|Doc Two"}, afterUnrelated.SourceRefs)

	rows, err := pendingRepo.PeekBatch(ctx, wikiTaskType, wikiTaskScope, kbID, 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, WikiOpRetract, rows[0].Op)
	var retractPayload WikiRetractPayload
	require.NoError(t, json.Unmarshal(rows[0].Payload, &retractPayload))
	require.ElementsMatch(t, []string{"summary/doc-1", "entity/shared"}, retractPayload.PageSlugs)
}

func TestWikiRetractPreservesLinkedPageWithStaleLastSource(t *testing.T) {
	ctx := context.Background()
	const body = "# Certification\n\nPMP requires project management experience."
	pageSvc, page := newWikiWriteGuardStore(t, body)
	page.SourceRefs = types.StringArray{"kn-1|Certification"}
	require.NoError(t, pageSvc.UpdatePageMeta(ctx, page))
	referrer, err := pageSvc.CreatePage(ctx, &types.WikiPage{
		TenantID: page.TenantID, KnowledgeBaseID: page.KnowledgeBaseID,
		Slug: "concept/credentials", Title: "Credentials", PageType: types.WikiPageTypeConcept,
		Content: "Credentials include [[entity/pmp|PMP]].", SourceRefs: types.StringArray{"kn-2"},
	})
	require.NoError(t, err)

	svc := &wikiIngestService{wikiService: pageSvc}
	model := &templateCaptureChatModel{
		response: "SUMMARY: Removed source\nThis page no longer has its original evidence.",
	}
	batch := &WikiBatchContext{SlugTitleMany: func(context.Context, []string) map[string]string { return nil }}
	updates := []SlugUpdate{{Slug: page.Slug, Type: "retract", KnowledgeID: "kn-1"}}
	changed, _, failed, deferred, err := svc.reduceSlugUpdates(
		ctx, model, page.KnowledgeBaseID, page.Slug, updates, page.TenantID, batch, nil)
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, failed)
	require.False(t, deferred)
	require.Empty(t, model.messages)

	after, err := pageSvc.GetPageBySlug(ctx, page.KnowledgeBaseID, page.Slug)
	require.NoError(t, err)
	require.Equal(t, types.StringArray{}, after.SourceRefs)
	require.Equal(t, types.StringArray{referrer.Slug}, after.InLinks)
	require.Equal(t, body, after.Content)
	require.Equal(t, page.Version, after.Version)
}
