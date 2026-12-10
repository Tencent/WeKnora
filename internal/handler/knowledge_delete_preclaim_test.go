package handler

import (
	"context"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// preclaimRecordingKnowledge records every preclaim the handlers make, and
// answers the lookups each delete route performs while admitting the request.
type preclaimRecordingKnowledge struct {
	interfaces.KnowledgeService
	rows      []*types.Knowledge
	preclaims [][]string
}

func (s *preclaimRecordingKnowledge) GetKnowledgeByIDOnly(
	context.Context, string,
) (*types.Knowledge, error) {
	return s.rows[0], nil
}

func (s *preclaimRecordingKnowledge) GetKnowledgeByID(
	context.Context, string,
) (*types.Knowledge, error) {
	return s.rows[0], nil
}

func (s *preclaimRecordingKnowledge) GetKnowledgeBatch(
	context.Context, uint64, []string,
) ([]*types.Knowledge, error) {
	return s.rows, nil
}

func (s *preclaimRecordingKnowledge) ListKnowledgeByKnowledgeBaseID(
	context.Context, string,
) ([]*types.Knowledge, error) {
	return s.rows, nil
}

func (s *preclaimRecordingKnowledge) PreclaimKnowledgeDeletion(
	_ context.Context, knowledgeList []*types.Knowledge,
) {
	ids := make([]string, 0, len(knowledgeList))
	for _, knowledge := range knowledgeList {
		ids = append(ids, knowledge.ID)
	}
	s.preclaims = append(s.preclaims, ids)
}

// Every delete route must claim its rows on the request path. Leaving it to the
// worker means the claim waits behind the whole low priority backlog, and until
// it lands the row still reads 'processing' so enrichment keeps fanning out
// subtasks the delete then has to sweep.
func TestEveryDeleteRouteClaimsBeforeTheWorkerRuns(t *testing.T) {
	for _, route := range []string{"single", "batch", "clear"} {
		t.Run(route, func(t *testing.T) {
			kg := &preclaimRecordingKnowledge{rows: []*types.Knowledge{
				{ID: "doc", TenantID: 7, KnowledgeBaseID: "kb"},
				{ID: "other", TenantID: 7, KnowledgeBaseID: "kb"},
			}}
			queue := &documentDeleteEnqueuer{}
			h := &KnowledgeHandler{
				cfg:         transferHandlerConfig(),
				kbService:   admissionKB("user"),
				kgService:   kg,
				asynqClient: queue,
			}
			r := documentHandlerRouter()
			method, path, body := http.MethodDelete, "/doc", ""
			switch route {
			case "single":
				r.DELETE("/:id", h.DeleteKnowledge)
			case "batch":
				r.POST("/batch", h.BatchDeleteKnowledge)
				method, path, body = http.MethodPost, "/batch", `{"kb_id":"kb","ids":["doc","other"]}`
			case "clear":
				r.DELETE("/:id", h.ClearKnowledgeBaseContents)
				path = "/kb"
			}

			w := mutationRequest(r, method, path, body)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.NotNil(t, queue.task, "the delete task must still be enqueued first")
			require.Len(t, kg.preclaims, 1,
				"the route must claim on the request path instead of waiting for the worker")
			require.NotEmpty(t, kg.preclaims[0])
		})
	}
}

// The capability is optional: Lite mode and light doubles do not implement it,
// and the route must still admit the delete because the worker claims anyway.
func TestDeleteRouteAdmitsWhenPreclaimIsUnsupported(t *testing.T) {
	kg := &mutationAdmissionKnowledge{rows: []*types.Knowledge{
		{ID: "doc", TenantID: 7, KnowledgeBaseID: "kb"},
	}}
	queue := &documentDeleteEnqueuer{}
	h := &KnowledgeHandler{
		cfg:         transferHandlerConfig(),
		kbService:   admissionKB("user"),
		kgService:   kg,
		asynqClient: queue,
	}
	r := documentHandlerRouter()
	r.DELETE("/:id", h.DeleteKnowledge)

	w := mutationRequest(r, http.MethodDelete, "/doc", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotNil(t, queue.task, "a backend without the capability still deletes")
}
