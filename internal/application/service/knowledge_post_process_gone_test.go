package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type goneKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	err error
}

func (r *goneKnowledgeRepo) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return nil, r.err
}

// A datasource replacement hard-deletes the retired row while its post-process
// task may still be queued. Not-found must terminate the fan-out silently —
// retrying spawned the summary/question/graph "not found" dead-letter storm.
func TestPostProcessSkipsKnowledgeGoneAfterReplacement(t *testing.T) {
	svc := &KnowledgePostProcessService{knowledgeRepo: &goneKnowledgeRepo{err: apprepo.ErrKnowledgeNotFound}}
	payload, err := json.Marshal(types.KnowledgePostProcessPayload{
		TenantID: 7, KnowledgeID: "gone", KnowledgeBaseID: "kb", Attempt: 1,
	})
	require.NoError(t, err)
	require.NoError(t, svc.Handle(context.Background(), asynq.NewTask(types.TypeKnowledgePostProcess, payload)))
}

// Transient load failures stay retryable.
func TestPostProcessRetriesTransientKnowledgeLoadFailure(t *testing.T) {
	svc := &KnowledgePostProcessService{knowledgeRepo: &goneKnowledgeRepo{err: errors.New("connection reset")}}
	payload, err := json.Marshal(types.KnowledgePostProcessPayload{
		TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb", Attempt: 1,
	})
	require.NoError(t, err)
	require.Error(t, svc.Handle(context.Background(), asynq.NewTask(types.TypeKnowledgePostProcess, payload)))
}
