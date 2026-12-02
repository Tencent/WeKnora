package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func manualChunkFixture(t *testing.T) *documentWriteFixture {
	t.Helper()
	f := newDocumentWriteFixture(t)
	f.ctx = context.WithValue(f.ctx, types.UserIDContextKey, "editor")
	f.chunks.chunkRepository = repository.NewChunkRepository(f.db)
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Updates(map[string]any{
		"parse_status": types.ParseStatusCompleted, "enable_status": "enabled",
	}).Error)
	require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").Updates(map[string]any{
		"status": types.ChunkStatusDefault, "chunk_index": 4,
	}).Error)
	return f
}

func TestCreateDocumentChunkGuards(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setup   func(*documentWriteFixture)
		content string
		enabled *bool
	}{
		{name: "empty", content: "  "},
		{name: "too large", content: strings.Repeat("x", maxEditableChunkLength+1)},
		{name: "new image", content: "![new](https://example.com/image.png)"},
		{name: "parsing", content: "note", setup: func(f *documentWriteFixture) {
			require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").
				Update("parse_status", types.ParseStatusProcessing).Error)
		}},
		{name: "FAQ", content: "note", setup: func(f *documentWriteFixture) {
			f.kbs.values["kb"].Type = types.KnowledgeBaseTypeFAQ
		}},
		{name: "read only grant", content: "note", setup: func(f *documentWriteFixture) {
			grant := &access.KBAccess{
				KnowledgeBase: f.kbs.values["kb"], Caller: types.CallerFromContext(f.ctx),
				EffectiveTenantID: 7, Permission: types.OrgRoleViewer,
			}
			f.ctx = grant.Context(types.WithCaller(context.Background(), types.CallerFromContext(f.ctx)))
		}},
		{name: "wrong KB grant", content: "note", setup: func(f *documentWriteFixture) {
			grant := &access.KBAccess{
				KnowledgeBase: f.kbs.values["other"], Caller: types.CallerFromContext(f.ctx),
				EffectiveTenantID: 7, Permission: types.OrgRoleEditor,
			}
			f.ctx = grant.Context(types.WithCaller(context.Background(), types.CallerFromContext(f.ctx)))
		}},
		{name: "disabled parent", content: "note", enabled: boolPointer(true), setup: func(f *documentWriteFixture) {
			require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").
				Update("enable_status", "disabled").Error)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := manualChunkFixture(t)
			if tc.setup != nil {
				tc.setup(f)
			}
			_, err := f.chunks.CreateDocumentChunk(f.ctx, "doc", tc.content, tc.enabled)
			require.Error(t, err)
			var count int64
			require.NoError(t, f.db.Model(&types.Chunk{}).Count(&count).Error)
			require.EqualValues(t, 2, count, "rejected create must not write any chunk")
		})
	}
}

func boolPointer(v bool) *bool { return &v }

func TestCreateDocumentChunkAppendsAndPreservesDisabledState(t *testing.T) {
	f := manualChunkFixture(t)
	chunk, err := f.chunks.CreateDocumentChunk(f.ctx, "doc", "  curated note  ", boolPointer(false))
	require.NoError(t, err)
	require.Equal(t, "curated note", chunk.Content)
	require.Equal(t, 5, chunk.ChunkIndex)
	require.Equal(t, "chunk", chunk.PreChunkID)
	require.Equal(t, "editor", chunk.LastEditorID)
	require.Equal(t, uint64(7), chunk.TenantID, "use the shared KB's execution tenant")
	require.Empty(t, chunk.ParentChunkID)
	require.Empty(t, chunk.SourceLocators)
	require.Equal(t, "ready", chunk.IndexStatus)
	meta, err := chunk.DocumentMetadata()
	require.NoError(t, err)
	require.True(t, meta.CreatedManually)
	persisted, err := f.chunks.chunkRepository.GetChunkByID(f.ctx, 7, chunk.ID)
	require.NoError(t, err)
	require.False(t, persisted.IsEnabled, "Gorm default:true must not replace explicit false")
	previous, err := f.chunks.chunkRepository.GetChunkByID(f.ctx, 7, "chunk")
	require.NoError(t, err)
	require.Equal(t, chunk.ID, previous.NextChunkID)
	other, err := f.chunks.chunkRepository.GetChunkByID(f.ctx, 7, "other-chunk")
	require.NoError(t, err)
	require.Empty(t, other.NextChunkID)
}

func TestCreateDocumentChunkIsRetrievableAndReparseReplacesIt(t *testing.T) {
	h := newReparseE2EHarness(t)
	doc, _ := h.ingestPDF("manual-doc", "manual.pdf", "original source paragraph", "summary")
	s := &chunkService{
		chunkRepository: h.svc.chunkRepo, knowledgeRepo: h.svc.repo,
		kbRepository: repository.NewKnowledgeBaseRepository(h.db), modelService: h.models,
		retrieveEngine: h.svc.retrieveEngine,
	}
	created, err := s.CreateDocumentChunk(h.writeCtx(), doc.ID, "curated-note-5675", nil)
	require.NoError(t, err)
	require.Equal(t, "ready", created.IndexStatus)
	require.Equal(t, int(types.ChunkStatusIndexed), created.Status)
	require.NotEmpty(t, created.PreChunkID, "link to the parser's existing default-status text chunk")
	hits := h.vectorSearchWithModel("embed-4d", "curated-note-5675")
	require.Contains(t, chunkResultIDs(hits), created.ID, "saved text must reach the real SQLite vector retrieval path")

	_, err = h.svc.ReparseKnowledge(h.writeCtx(), doc.ID, nil)
	require.NoError(t, err)
	tasks := h.queue.takeTasks(types.TypeDocumentProcess)
	require.Len(t, tasks, 1)
	h.docReader.markdown = "replacement original source"
	require.NoError(t, h.svc.ProcessDocument(context.Background(), tasks[0]))
	var count int64
	require.NoError(t, h.db.Model(&types.Chunk{}).Where("id = ?", created.ID).Count(&count).Error)
	require.Zero(t, count, "a successful source reparse replaces manual additions")
	require.NotContains(t, chunkResultIDs(h.vectorSearchWithModel("embed-4d", "curated-note-5675")), created.ID)
}

func chunkResultIDs(hits []*types.SearchResult) []string {
	ids := make([]string, 0, len(hits))
	for _, hit := range hits {
		ids = append(ids, hit.ID)
	}
	return ids
}

func TestCreateDocumentChunkIndexFailureCanRetry(t *testing.T) {
	f := manualChunkFixture(t)
	f.kbs.values["kb"].IndexingStrategy = types.IndexingStrategy{VectorEnabled: true}
	engine := &imageEditEngine{fail: true}
	f.chunks.modelService = imageEditModels{embedding: &imageEditEmbedding{}}
	f.chunks.retrieveEngine = imageEditRegistry{engine: engine}
	f.ctx = context.WithValue(f.ctx, types.TenantInfoContextKey, &types.Tenant{RetrieverEngines: types.RetrieverEngines{
		Engines: []types.RetrieverEngineParams{{
			RetrieverType: types.VectorRetrieverType, RetrieverEngineType: types.SQLiteRetrieverEngineType,
		}},
	}})
	chunk, err := f.chunks.CreateDocumentChunk(f.ctx, "doc", "retry this note", nil)
	require.NoError(t, err)
	require.Equal(t, "failed", chunk.IndexStatus)
	persisted, err := f.chunks.chunkRepository.GetChunkByID(f.ctx, 7, chunk.ID)
	require.NoError(t, err)
	require.Equal(t, "retry this note", persisted.Content)
	require.Equal(t, "failed", persisted.IndexStatus)
	engine.fail = false
	updated, err := f.chunks.UpdateDocumentChunk(f.ctx, chunk.ID, nil, nil, &chunk.ContentRevision)
	require.NoError(t, err)
	require.Equal(t, "ready", updated.IndexStatus)
	require.Equal(t, 0, updated.ContentRevision, "retry must not invent a content edit")
	require.Contains(t, engine.indexed[chunk.ID], chunk.Content)
}

type cancelAfterAppend struct {
	interfaces.ChunkRepository
	appender interfaces.DocumentChunkAppender
	cancel   context.CancelFunc
}

func (r cancelAfterAppend) AppendDocumentChunk(ctx context.Context, chunk *types.Chunk) error {
	err := r.appender.AppendDocumentChunk(ctx, chunk)
	if err == nil {
		r.cancel()
	}
	return err
}

func TestCreateDocumentChunkCancellationLeavesRetryableRow(t *testing.T) {
	f := manualChunkFixture(t)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	r := f.chunks.chunkRepository
	f.chunks.chunkRepository = cancelAfterAppend{
		ChunkRepository: r, appender: r.(interfaces.DocumentChunkAppender), cancel: cancel,
	}
	_, err := f.chunks.CreateDocumentChunk(ctx, "doc", "saved before cancellation", nil)
	require.Error(t, err)
	var saved types.Chunk
	require.NoError(t, f.db.Where("content = ?", "saved before cancellation").First(&saved).Error)
	require.Equal(t, "failed", saved.IndexStatus, "cancellation after commit must leave the retry path available")
}
