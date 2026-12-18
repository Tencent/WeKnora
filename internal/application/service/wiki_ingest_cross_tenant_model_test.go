package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wikiTenantScopedModelService only resolves a chat model for the tenant that
// owns the row, mirroring modelRepository.GetByID.
type wikiTenantScopedModelService struct {
	interfaces.ModelService
	ownerTenant uint64
	seenTenants []uint64
}

func (s *wikiTenantScopedModelService) GetChatModel(ctx context.Context, _ string) (chat.Chat, error) {
	tenantID := types.MustTenantIDFromContext(ctx)
	s.seenTenants = append(s.seenTenants, tenantID)
	if tenantID != s.ownerTenant {
		return nil, ErrModelNotFound
	}
	return nil, nil
}

type wikiCrossTenantPendingRepo struct {
	interfaces.TaskPendingOpsRepository
	drained []string
}

func (r *wikiCrossTenantPendingRepo) DrainUnclaimedAndRelease(
	_ context.Context, taskType, scope, scopeID, op string, _ time.Time,
) ([]string, error) {
	r.drained = append(r.drained, taskType+"|"+scope+"|"+scopeID+"|"+op)
	return []string{"k-1"}, nil
}

func (r *wikiCrossTenantPendingRepo) PeekBatch(
	context.Context, string, string, string, int,
) ([]*types.TaskPendingOp, error) {
	return nil, nil
}

func (r *wikiCrossTenantPendingRepo) PendingCount(context.Context, string, string, string) (int64, error) {
	return 0, nil
}

// A wiki batch can be triggered from a principal in a different tenant than
// the knowledge base (for example a shared KB). Its synthesis_model_id still
// belongs to the KB's workspace, so resolving it with the trigger tenant
// reports the model as missing and silently releases the queued ingest ops.
func TestWikiIngestResolvesSynthesisModelInKnowledgeBaseTenant(t *testing.T) {
	payload, err := json.Marshal(WikiIngestPayload{TenantID: 9, KnowledgeBaseID: "kb-1"})
	require.NoError(t, err)
	const kbTenant = uint64(3)
	pending := &wikiCrossTenantPendingRepo{}
	models := &wikiTenantScopedModelService{ownerTenant: kbTenant}
	svc := &wikiIngestService{
		kbService: &wikiGuardKBService{kb: &types.KnowledgeBase{
			ID: "kb-1", TenantID: kbTenant,
			IndexingStrategy: types.IndexingStrategy{WikiEnabled: true},
			WikiConfig:       &types.WikiConfig{SynthesisModelID: "m-1"},
		}},
		modelService: models,
		pendingRepo:  pending,
	}

	err = svc.ProcessWikiIngest(context.Background(), asynq.NewTask(types.TypeWikiIngest, payload))

	require.NoError(t, err)
	assert.Equal(t, []uint64{kbTenant}, models.seenTenants,
		"the synthesis model must be resolved in the knowledge base's tenant")
	assert.Empty(t, pending.drained,
		"a model visible to the KB must not release the queued ingest ops")
}
