package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// Regression test for #4607: the KB settings modal calls
// POST /api/v1/knowledge-bases/:id/rebuild-index after an indexing-strategy
// change, but the route did not exist on the backend.

type rebuildIndexKnowledge struct {
	interfaces.KnowledgeService
	rows []*types.Knowledge
	err  error
}

func (s *rebuildIndexKnowledge) ListKnowledgeByKnowledgeBaseID(
	context.Context, string,
) ([]*types.Knowledge, error) {
	return s.rows, s.err
}

type rebuildIndexEnqueuer struct{ tasks []*asynq.Task }

func (q *rebuildIndexEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.tasks = append(q.tasks, task)
	return &asynq.TaskInfo{ID: fmt.Sprintf("rebuild-task-%d", len(q.tasks))}, nil
}

func rebuildIndexKB(strategy types.IndexingStrategy) *stubKBService {
	return &stubKBService{get: func(_ context.Context, id string) (*types.KnowledgeBase, error) {
		kb := &types.KnowledgeBase{ID: id, TenantID: 7, CreatorID: "user", IndexingStrategy: strategy}
		kb.EnsureDefaults() // Match GetKnowledgeBaseByID for a KB without an explicit strategy.
		return kb, nil
	}}
}

func rebuildIndexTestHandler(kg *rebuildIndexKnowledge, q *rebuildIndexEnqueuer) *KnowledgeHandler {
	return &KnowledgeHandler{
		cfg:         transferHandlerConfig(),
		kbService:   rebuildIndexKB(types.IndexingStrategy{}),
		kgService:   kg,
		asynqClient: q,
	}
}

func serveRebuildIndex(t *testing.T, h *KnowledgeHandler, reqBody ...string) (int, map[string]any) {
	t.Helper()
	r := documentHandlerRouter()
	r.POST("/:id/rebuild-index", h.RebuildKnowledgeBaseIndex)
	w := mutationRequest(r, http.MethodPost, "/kb/rebuild-index", strings.Join(reqBody, ""))
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	return w.Code, body
}

func rebuildIndexDocs(n int) []*types.Knowledge {
	rows := make([]*types.Knowledge, 0, n)
	for i := 0; i < n; i++ {
		rows = append(rows, &types.Knowledge{
			ID:              fmt.Sprintf("doc-%03d", i),
			TenantID:        7,
			KnowledgeBaseID: "kb",
		})
	}
	return rows
}

func decodeReparsePayload(t *testing.T, task *asynq.Task) types.KnowledgeListReparsePayload {
	t.Helper()
	var payload types.KnowledgeListReparsePayload
	require.NoError(t, json.Unmarshal(task.Payload(), &payload))
	return payload
}

func TestRebuildKnowledgeBaseIndexEnqueuesAllDocuments(t *testing.T) {
	kg := &rebuildIndexKnowledge{rows: rebuildIndexDocs(3)}
	q := &rebuildIndexEnqueuer{}
	code, body := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q))

	require.Equal(t, http.StatusOK, code, body)
	require.Equal(t, true, body["success"])
	data := body["data"].(map[string]any)
	require.Equal(t, float64(3), data["document_count"])
	require.Len(t, data["task_ids"].([]any), 1)

	require.Equal(t, types.RebuildIndexModeReparse, data["mode"])
	require.Len(t, q.tasks, 1)
	require.Equal(t, types.TypeKnowledgeListReparse, q.tasks[0].Type(), "no body keeps the reparse behaviour")
	payload := decodeReparsePayload(t, q.tasks[0])
	require.Equal(t, "kb", payload.KnowledgeBaseID)
	require.Equal(t, uint64(7), payload.TenantID)
	require.Equal(t, []string{"doc-000", "doc-001", "doc-002"}, payload.KnowledgeIDs)
}

func TestRebuildKnowledgeBaseIndexChunksLargeKBs(t *testing.T) {
	kg := &rebuildIndexKnowledge{rows: rebuildIndexDocs(250)}
	q := &rebuildIndexEnqueuer{}
	code, body := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q))

	require.Equal(t, http.StatusOK, code, body)
	data := body["data"].(map[string]any)
	require.Equal(t, float64(250), data["document_count"])
	require.Len(t, data["task_ids"].([]any), 2)

	// Same per-task admission cap as /knowledge/batch-reparse.
	require.Len(t, q.tasks, 2)
	first := decodeReparsePayload(t, q.tasks[0])
	second := decodeReparsePayload(t, q.tasks[1])
	require.Len(t, first.KnowledgeIDs, 200)
	require.Len(t, second.KnowledgeIDs, 50)
	require.Equal(t, "doc-000", first.KnowledgeIDs[0])
	require.Equal(t, "doc-249", second.KnowledgeIDs[49])
}

func TestRebuildKnowledgeBaseIndexRejectsMovingDocument(t *testing.T) {
	rows := rebuildIndexDocs(1)
	rows[0].Metadata = []byte(`{"_knowledge_transfer":{"operation":"move","phase":"moving"}}`)
	kg := &rebuildIndexKnowledge{rows: rows}
	q := &rebuildIndexEnqueuer{}
	code, _ := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q))

	require.Equal(t, http.StatusConflict, code)
	require.Empty(t, q.tasks)
}

func TestRebuildKnowledgeBaseIndexRejectsEmptyKB(t *testing.T) {
	kg := &rebuildIndexKnowledge{rows: nil}
	q := &rebuildIndexEnqueuer{}
	code, _ := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q))

	require.Equal(t, http.StatusBadRequest, code)
	require.Empty(t, q.tasks)
}

func TestRebuildKnowledgeBaseIndexReembedModeEnqueuesReembedTasks(t *testing.T) {
	kg := &rebuildIndexKnowledge{rows: rebuildIndexDocs(250)}
	q := &rebuildIndexEnqueuer{}
	code, body := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q), `{"mode":"reembed"}`)

	require.Equal(t, http.StatusOK, code, body)
	data := body["data"].(map[string]any)
	require.Equal(t, types.RebuildIndexModeReembed, data["mode"])
	require.Len(t, q.tasks, 2, "same per-task cap as reparse")
	for _, task := range q.tasks {
		require.Equal(t, types.TypeKnowledgeListReembed, task.Type())
	}
	var payload types.KnowledgeListReembedPayload
	require.NoError(t, json.Unmarshal(q.tasks[1].Payload(), &payload))
	require.Equal(t, "kb", payload.KnowledgeBaseID)
	require.Equal(t, uint64(7), payload.TenantID)
	require.Len(t, payload.KnowledgeIDs, 50)
}

func TestRebuildKnowledgeBaseIndexReembedReportsSkippedDocuments(t *testing.T) {
	rows := rebuildIndexDocs(3)
	rows[0].ParseStatus = types.ParseStatusCompleted
	rows[1].ParseStatus = types.ParseStatusCompleted
	rows[2].ParseStatus = types.ParseStatusProcessing
	kg := &rebuildIndexKnowledge{rows: rows}
	q := &rebuildIndexEnqueuer{}
	code, body := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q), `{"mode":"reembed"}`)

	require.Equal(t, http.StatusOK, code, body)
	data := body["data"].(map[string]any)
	require.Equal(t, float64(3), data["document_count"], "every document is still submitted")
	require.Equal(t, float64(1), data["skipped_document_count"],
		"the processing document is reported; the task will skip it")

	// The task keeps the full list: a document that finishes parsing before
	// the task runs is still picked up.
	require.Len(t, q.tasks, 1)
	var payload types.KnowledgeListReembedPayload
	require.NoError(t, json.Unmarshal(q.tasks[0].Payload(), &payload))
	require.Equal(t, []string{"doc-000", "doc-001", "doc-002"}, payload.KnowledgeIDs)
}

func TestRebuildKnowledgeBaseIndexReembedSkipsByStrategy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		strategy types.IndexingStrategy
		skipped  int
	}{
		{"wiki only", types.IndexingStrategy{WikiEnabled: true}, 2},
		{"graph only", types.IndexingStrategy{GraphEnabled: true}, 2},
		{"keyword only", types.IndexingStrategy{KeywordEnabled: true}, 1},
		{"vector only", types.IndexingStrategy{VectorEnabled: true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := rebuildIndexDocs(2)
			rows[0].ParseStatus = types.ParseStatusCompleted
			rows[1].ParseStatus = types.ParseStatusProcessing
			q := &rebuildIndexEnqueuer{}
			h := rebuildIndexTestHandler(&rebuildIndexKnowledge{rows: rows}, q)
			h.kbService = rebuildIndexKB(tc.strategy)
			code, body := serveRebuildIndex(t, h, `{"mode":"reembed"}`)

			require.Equal(t, http.StatusOK, code, body)
			data := body["data"].(map[string]any)
			require.Equal(t, float64(2), data["document_count"])
			require.Equal(t, float64(tc.skipped), data["skipped_document_count"])
			require.Len(t, q.tasks, 1)
			var payload types.KnowledgeListReembedPayload
			require.NoError(t, json.Unmarshal(q.tasks[0].Payload(), &payload))
			require.Equal(t, []string{"doc-000", "doc-001"}, payload.KnowledgeIDs)
		})
	}
}

func TestRebuildKnowledgeBaseIndexReembedAllCompletedReportsZeroSkipped(t *testing.T) {
	rows := rebuildIndexDocs(2)
	rows[0].ParseStatus = types.ParseStatusCompleted
	rows[1].ParseStatus = types.ParseStatusCompleted
	kg := &rebuildIndexKnowledge{rows: rows}
	q := &rebuildIndexEnqueuer{}
	code, body := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q), `{"mode":"reembed"}`)

	require.Equal(t, http.StatusOK, code, body)
	data := body["data"].(map[string]any)
	require.Equal(t, float64(0), data["skipped_document_count"])
}

// Reparse does not skip by parse status, so the field stays out of that
// response instead of promising a count it does not compute.
func TestRebuildKnowledgeBaseIndexReparseOmitsSkippedCount(t *testing.T) {
	rows := rebuildIndexDocs(1)
	rows[0].ParseStatus = types.ParseStatusProcessing
	kg := &rebuildIndexKnowledge{rows: rows}
	q := &rebuildIndexEnqueuer{}
	code, body := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q))

	require.Equal(t, http.StatusOK, code, body)
	data := body["data"].(map[string]any)
	require.NotContains(t, data, "skipped_document_count")
	require.Equal(t, float64(1), data["document_count"])
}

func TestRebuildKnowledgeBaseIndexReparseBodies(t *testing.T) {
	// "{}" is what the KB settings modal sends.
	for _, reqBody := range []string{`{}`, `{"mode":"reparse"}`} {
		kg := &rebuildIndexKnowledge{rows: rebuildIndexDocs(1)}
		q := &rebuildIndexEnqueuer{}
		code, body := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q), reqBody)

		require.Equal(t, http.StatusOK, code, body)
		require.Len(t, q.tasks, 1, reqBody)
		require.Equal(t, types.TypeKnowledgeListReparse, q.tasks[0].Type(), reqBody)
	}
}

func TestRebuildKnowledgeBaseIndexRejectsUnknownMode(t *testing.T) {
	for _, reqBody := range []string{`{"mode":"rebuild"}`, `{"mode":`} {
		kg := &rebuildIndexKnowledge{rows: rebuildIndexDocs(1)}
		q := &rebuildIndexEnqueuer{}
		code, _ := serveRebuildIndex(t, rebuildIndexTestHandler(kg, q), reqBody)

		require.Equal(t, http.StatusBadRequest, code, reqBody)
		require.Empty(t, q.tasks, reqBody)
	}
}

func TestRebuildKnowledgeBaseIndexSkipsManualDraft(t *testing.T) {
	rows := rebuildIndexDocs(2)
	rows[0].Type = types.KnowledgeTypeManual
	rows[0].ParseStatus = types.ManualKnowledgeStatusDraft
	q := &rebuildIndexEnqueuer{}
	code, body := serveRebuildIndex(t, rebuildIndexTestHandler(&rebuildIndexKnowledge{rows: rows}, q))
	require.Equal(t, http.StatusOK, code, body)
	require.Len(t, q.tasks, 1)
	require.Equal(t, []string{"doc-001"}, decodeReparsePayload(t, q.tasks[0]).KnowledgeIDs)
}
