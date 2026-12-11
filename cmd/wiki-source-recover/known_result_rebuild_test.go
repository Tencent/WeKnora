package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestKnownResultRebuildTaskKeepsPlanAndBudgetIdentity(t *testing.T) {
	p := &sourcePreview{Plan: repository.WikiSourceRecoveryPlan{
		PlanID: strings.Repeat("a", 64), MaxModelCalls: 5,
	}}
	before := sourceRecoveryTaskID(p)
	p.Plan.RebuildKnownResults = []string{strings.Repeat("b", 32)}
	after := sourceRecoveryTaskID(p)
	require.NotEqual(t, before, after)
	require.Equal(t, after, sourceRecoveryTaskID(p), "the same reviewed rebuild has one stable trigger")
	require.Equal(t, strings.Repeat("a", 64), p.Plan.PlanID, "rebuild cannot create a new call-budget pool")
	require.Equal(t, 5, p.Plan.MaxModelCalls)
}

func testKnownResultRebuildPreview(t *testing.T, db *gorm.DB, audit *repository.WikiRecoveryAudit) {
	t.Helper()
	base, err := preview(db, audit, "public-two-doc", 1, 4)
	require.NoError(t, err)
	ids := []string{strings.Repeat("b", 32), strings.Repeat("c", 32)}
	recorder := repository.NewPhysicalModelRecorder(db)
	ctx := context.Background()
	status, in, out := 200, int64(100), int64(20)
	for i, id := range ids {
		m := physicalcall.Metadata{
			TenantID: 1, ModelID: "synthetic", LogicalOperationID: "candidate",
			KnowledgeBaseID: audit.KBID, DocumentIDs: []string{"public-two-doc"},
			RecoveryPlanID: base.Plan.PlanID, RecoveryKnowledgeID: "public-two-doc",
			RecoverySourceVersion: base.Plan.SourceVersion, SourceContentHash: strings.Repeat("1", 64),
			ContextHash: strings.Repeat("2", 64), PromptHash: strings.Repeat(string(rune('3'+i)), 64),
			PromptVersion: strings.Repeat("5", 64), ModelConfigFingerprint: strings.Repeat("6", 64),
		}
		m.ReplayKey = physicalcall.ReplayKey(m)
		require.NoError(t, recorder.Start(ctx, physicalcall.Started{
			PhysicalCallID: id, Metadata: m, StartedAt: time.Now().UTC(),
		}))
		require.NoError(t, recorder.Finish(ctx, physicalcall.Finished{
			PhysicalCallID: id,
			FinishedAt:     time.Now().UTC(), HTTPStatus: &status, Outcome: "http_success", BodyComplete: true,
			ResponseHash: strings.Repeat("7", 64), Usage: physicalcall.Usage{InputTokens: &in, OutputTokens: &out},
		}))
	}
	reviewed, err := preview(db, audit, "public-two-doc", 1, 4, ids...)
	require.NoError(t, err)
	require.Equal(t, base.Plan.PlanID, reviewed.Plan.PlanID)
	require.Len(t, reviewed.KnownResultRebuilds, 2)
	// A late evidence change invalidates the reviewed snapshot rather than
	// silently applying a new authority or creating a fresh payment pool.
	require.NoError(t, db.Table("physical_model_calls").Where("physical_call_id=?", ids[0]).
		UpdateColumn("output_tokens", 21).Error)
	require.Error(t, persistPlan(ctx, db, audit, reviewed))
	reviewed, err = preview(db, audit, "public-two-doc", 1, 4, ids...)
	require.NoError(t, err)
	require.NoError(t, persistPlan(ctx, db, audit, reviewed))
	inherited, err := preview(db, audit, "public-two-doc", 1, 4)
	require.NoError(t, err)
	require.Equal(t, ids, inherited.Plan.RebuildKnownResults, "ordinary continuations retain reviewed history")
	require.Equal(t, base.Plan.PlanID, inherited.Plan.PlanID)
	require.Equal(t, 4, inherited.Plan.MaxModelCalls)
	subset, err := preview(db, audit, "public-two-doc", 1, 4, ids[0])
	require.NoError(t, err)
	require.Error(t, persistPlan(ctx, db, audit, subset), "reviewed paid history cannot be erased")
	var stored types.TaskPendingOp
	require.NoError(t, db.Where("scope='wiki_source_recovery_plan' AND dedup_key=?", base.Plan.PlanID).
		Take(&stored).Error)
	var plan repository.WikiSourceRecoveryPlan
	require.NoError(t, json.Unmarshal(stored.Payload, &plan))
	require.Equal(t, ids, plan.RebuildKnownResults)
	var calls int64
	require.NoError(t, db.Table("physical_model_calls").Count(&calls).Error)
	require.EqualValues(t, 2, calls, "CLI review never sends a model request")
}

func TestKnownResultRebuildRequiresCanonicalExactPhysicalIDs(t *testing.T) {
	ids, err := repository.CanonicalWikiKnownResultCalls([]string{strings.Repeat("B", 32), strings.Repeat("a", 32)})
	require.NoError(t, err)
	require.Equal(t, []string{strings.Repeat("a", 32), strings.Repeat("b", 32)}, ids)
	for _, ids := range [][]string{{""}, {"unverified"}, {strings.Repeat("a", 32), strings.Repeat("A", 32)}} {
		_, err := repository.CanonicalWikiKnownResultCalls(ids)
		require.Error(t, err)
	}
}
