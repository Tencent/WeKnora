package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiInputTracePostgresRecoveryBudgetIsDurableAndAtomic(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	repo := repository.NewWikiPageRepository(f.DB)
	ctx, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	audit, err := repository.AuditWikiRecovery(context.Background(), f.DB, 1, "public-two")
	require.NoError(t, err)
	operation := &types.TaskPendingOp{
		TenantID:   1,
		Scope:      "knowledge_base",
		ScopeID:    "public-two",
		TaskType:   "wiki:ingest",
		Op:         "ingest",
		DedupKey:   "public-two-doc",
		Payload:    json.RawMessage(`{"knowledge_id":"public-two-doc","attempt":1,"op":"ingest"}`),
		EnqueuedAt: time.Now(),
	}
	require.NoError(t, f.DB.Create(operation).Error)
	plan := repository.WikiSourceRecoveryPlan{
		PlanID:        strings.Repeat("a", 64),
		KnowledgeID:   "public-two-doc",
		OperationID:   operation.ID,
		Attempt:       1,
		SourceVersion: audit.SourceVersion["public-two-doc"],
		MaxModelCalls: 2,
	}
	raw, err := json.Marshal(plan)
	require.NoError(t, err)
	require.NoError(
		t,
		f.DB.Create(
			&types.TaskPendingOp{
				TenantID:   1,
				Scope:      "wiki_source_recovery_plan",
				ScopeID:    "public-two",
				TaskType:   "wiki:source_recovery",
				Op:         "planned",
				DedupKey:   plan.PlanID,
				Payload:    raw,
				EnqueuedAt: time.Now(),
			},
		).Error,
	)
	active, err := repository.ActivateWikiSourceRecovery(ctx, repo, plan.PlanID, plan.KnowledgeID, plan.OperationID)
	require.NoError(t, err)
	_, err = repository.ActivateWikiSourceRecovery(ctx, repo, plan.PlanID, "other-source", plan.OperationID)
	require.Error(t, err)
	_, err = repository.ActivateWikiSourceRecovery(ctx, repo, plan.PlanID, plan.KnowledgeID, plan.OperationID+1)
	require.Error(t, err)
	var admitted, refused atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			metadata := physicalcall.Metadata{
				TenantID:           1,
				KnowledgeBaseID:    "public-two",
				ModelID:            "model",
				LogicalOperationID: fmt.Sprintf("logical-%d", i),
			}
			physicalcall.ApplySourceRecovery(active, &metadata)
			err := repository.NewPhysicalModelRecorder(f.DB).
				Start(active, physicalcall.Started{
					PhysicalCallID: fmt.Sprintf("budget-call-%d", i), Metadata: metadata, StartedAt: time.Now(),
				})
			if err == nil {
				admitted.Add(1)
			} else if errors.Is(err, physicalcall.ErrRecoveryBudgetExhausted) {
				refused.Add(1)
			} else {
				t.Errorf("unexpected admission error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	require.EqualValues(t, 2, admitted.Load())
	require.EqualValues(t, 6, refused.Load())
	metadata := physicalcall.Metadata{
		TenantID:           1,
		KnowledgeBaseID:    "public-two",
		ModelID:            "model",
		LogicalOperationID: "restart",
	}
	physicalcall.ApplySourceRecovery(active, &metadata)
	err = repository.NewPhysicalModelRecorder(f.DB).
		Start(active, physicalcall.Started{PhysicalCallID: "after-restart", Metadata: metadata, StartedAt: time.Now()})
	require.ErrorIs(
		t,
		err,
		physicalcall.ErrRecoveryBudgetExhausted,
		"unknown outcomes and worker restarts retain their budget reservations",
	)
	var count int64
	require.NoError(t, f.DB.Table("physical_model_calls").Count(&count).Error)
	require.EqualValues(t, 2, count)
	physicalcall.NoteSourceRecoveryReuse(active, "summary")
	require.NoError(
		t,
		repository.RecordWikiSourceRecoveryAttempt(
			active,
			repo,
			plan.PlanID,
			"",
			physicalcall.SourceRecoveryCounters(active),
			physicalcall.ErrRecoveryBudgetExhausted,
			true,
		),
	)
	var stored types.TaskPendingOp
	require.NoError(t, f.DB.Where("scope='wiki_source_recovery_plan' AND dedup_key=?", plan.PlanID).Take(&stored).Error)
	require.Equal(
		t,
		"planned",
		stored.Op,
		"an already-completed document is not proof its historical operation finished",
	)
	stored = types.TaskPendingOp{}
	require.NoError(t, f.DB.Where("scope='wiki_source_recovery_audit'").Take(&stored).Error)
	var receipt map[string]any
	require.NoError(t, json.Unmarshal(stored.Payload, &receipt))
	require.Equal(t, "budget_deferred", receipt["status"])
	require.EqualValues(t, 1, receipt["unfinished_count"])
	physicalStats := receipt["physical"].(map[string]any)
	require.EqualValues(t, 2, physicalStats["admitted_physical_calls"])
	require.EqualValues(t, 0, physicalStats["confirmed_sent_calls"])
	require.Nil(t, physicalStats["known_input_tokens"], "unknown usage must remain null")
	require.EqualValues(t, 1, receipt["reused"].(map[string]any)["reused_verified_summaries"])
}
