package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiModelStagePostgresRecoveryRequiresReceiptedResults(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	pages := &wikiPageService{repo: repository.NewWikiPageRepository(f.DB)}
	begin := func(recovery bool) context.Context {
		ctx, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), pages.repo, "public-two")
		require.NoError(t, err)
		ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(1))
		ctx, _ = repository.StartWikiInputTrace(ctx, "public-two-doc")
		if recovery {
			ctx = physicalcall.WithSourceRecovery(ctx, strings.Repeat("a", 64),
				"public-two-doc", strings.Repeat("b", 64))
		}
		return ctx
	}
	server := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = rc.Close() })
	models := &wikiStageModels{model: &types.Model{
		ID: "capture", TenantID: 1, Name: "checkpoint-model", UpdatedAt: time.Now().UTC(),
	}}
	model := &wikiStageChat{templateCaptureChatModel: templateCaptureChatModel{response: `{"merges":{}}`}}
	svc := &wikiIngestService{redisClient: rc, modelService: models, wikiService: pages}
	data := map[string]string{"Candidates": "same exact rendered request"}
	_, err := svc.generateWithTemplate(begin(false), model, agent.WikiDeduplicationPrompt, data)
	require.NoError(t, err)
	require.Len(t, server.Keys(), 1, "the ordinary best-effort cache remains available")
	require.Equal(t, 1, model.calls)
	_, err = svc.generateWithTemplate(begin(true), model, agent.WikiDeduplicationPrompt, data)
	require.NoError(t, err)
	require.Equal(t, 2, model.calls, "an unreceipted cache entry cannot become a durable generation proof")
	server.FlushAll()
	_, err = svc.generateWithTemplate(begin(true), model, agent.WikiDeduplicationPrompt, data)
	require.NoError(t, err)
	require.Equal(t, 2, model.calls, "the actual protected SQL receipt remains reusable across delivery")
}

func TestWikiInputTracePostgresKnownResultRebuildAdmission(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	ctx := context.Background()
	plan := repository.WikiSourceRecoveryPlan{
		PlanID: strings.Repeat("a", 64), KnowledgeID: "public-two-doc", OperationID: 42,
		Attempt: 1, SourceVersion: strings.Repeat("b", 64), MaxModelCalls: 3,
	}
	encoded, err := json.Marshal(plan)
	require.NoError(t, err)
	row := &types.TaskPendingOp{
		TenantID: 1, TaskType: "wiki:source_recovery", Scope: "wiki_source_recovery_plan",
		ScopeID: "public-two", DedupKey: plan.PlanID, Op: "planned", Payload: encoded, EnqueuedAt: time.Now(),
	}
	require.NoError(t, f.DB.Create(row).Error)
	m := physicalcall.Metadata{
		TenantID: 1, ModelID: "known-result-model", LogicalOperationID: "candidate", KnowledgeBaseID: "public-two",
		DocumentIDs: []string{plan.KnowledgeID}, RecoveryPlanID: plan.PlanID,
		RecoveryKnowledgeID: plan.KnowledgeID, RecoverySourceVersion: plan.SourceVersion,
		SourceRevision: strings.Repeat("c", 64), SourceContentHash: strings.Repeat("d", 64),
		ContextHash: strings.Repeat("e", 64), PromptHash: strings.Repeat("f", 64),
		ModelConfigFingerprint: strings.Repeat("1", 64), PromptVersion: strings.Repeat("2", 64),
	}
	m.ReplayKey = physicalcall.ReplayKey(m)
	priorID := strings.Repeat("3", 32)
	old := physicalcall.Started{PhysicalCallID: priorID, Metadata: m, StartedAt: time.Now().UTC()}
	owner := repository.NewPhysicalModelRecorder(f.DB)
	require.NoError(t, owner.Start(ctx, old))
	status := 200
	in, out := int64(100), int64(20)
	require.NoError(t, owner.Finish(ctx, physicalcall.Finished{
		PhysicalCallID: priorID, FinishedAt: time.Now().UTC(),
		HTTPStatus: &status, Outcome: "http_success", BodyComplete: true, ResponseHash: strings.Repeat("4", 64),
		Usage: physicalcall.Usage{InputTokens: &in, OutputTokens: &out},
	}))
	m.MapStageReceiptKey = strings.Repeat("5", 64)
	newCall := func(id string) physicalcall.Started {
		return physicalcall.Started{PhysicalCallID: id, Metadata: m, StartedAt: time.Now().UTC()}
	}
	err = repository.NewPhysicalModelRecorder(f.DB).Start(ctx, newCall(strings.Repeat("6", 32)))
	require.ErrorIs(t, err, physicalcall.ErrOutcomeUnknown, "ordinary successful paid responses still block replay")
	plan.RebuildKnownResults = []string{priorID}
	encoded, err = json.Marshal(plan)
	require.NoError(t, err)
	require.NoError(t, f.DB.Model(row).UpdateColumn("payload", types.JSON(encoded)).Error)
	evidence, err := repository.ReviewWikiKnownResultRebuild(f.DB, 1, "public-two", plan)
	require.NoError(t, err)
	require.Len(t, evidence, 1)
	require.EqualValues(t, 100, evidence[0].InputTokens)
	require.Len(t, evidence[0].EvidenceSHA256, 64)
	limited := plan
	limited.MaxModelCalls = 1
	limitedJSON, err := json.Marshal(limited)
	require.NoError(t, err)
	require.NoError(t, f.DB.Model(row).UpdateColumn("payload", types.JSON(limitedJSON)).Error)
	err = repository.NewPhysicalModelRecorder(f.DB).Start(ctx, newCall(strings.Repeat("8", 32)))
	require.ErrorIs(t, err, physicalcall.ErrRecoveryBudgetExhausted, "reviewing a lost result cannot add budget")
	require.NoError(t, f.DB.Model(row).UpdateColumn("payload", types.JSON(encoded)).Error)
	// Missing attribution is not proof that an otherwise identical uncertain
	// call belongs to another source. It must block the reviewed rebuild too.
	unattributed := newCall(strings.Repeat("f", 32))
	unattributed.Metadata.DocumentIDs = nil
	unattributed.Metadata.ReplayKey = physicalcall.ReplayKey(unattributed.Metadata)
	require.NoError(t, repository.NewPhysicalModelRecorder(f.DB).Start(ctx, unattributed))
	err = repository.NewPhysicalModelRecorder(f.DB).Start(ctx, newCall(strings.Repeat("e", 32)))
	require.ErrorIs(t, err, physicalcall.ErrOutcomeUnknown)
	require.NoError(t, f.DB.Exec("DELETE FROM physical_model_calls WHERE physical_call_id=?",
		unattributed.PhysicalCallID).Error)
	unattributed.Metadata.KnowledgeBaseID = ""
	unattributed.Metadata.RecoveryPlanID = ""
	unattributed.Metadata.RecoveryKnowledgeID = ""
	unattributed.Metadata.RecoverySourceVersion = ""
	unattributed.Metadata.ReplayKey = physicalcall.ReplayKey(unattributed.Metadata)
	require.NoError(t, repository.NewPhysicalModelRecorder(f.DB).Start(ctx, unattributed))
	err = repository.NewPhysicalModelRecorder(f.DB).Start(ctx, newCall(strings.Repeat("e", 32)))
	require.ErrorIs(t, err, physicalcall.ErrOutcomeUnknown, "missing KB attribution is not an unrelated-call proof")
	require.NoError(t, f.DB.Exec("DELETE FROM physical_model_calls WHERE physical_call_id=?",
		unattributed.PhysicalCallID).Error)
	missingReceipt := newCall(strings.Repeat("7", 32))
	missingReceipt.Metadata.MapStageReceiptKey = ""
	err = repository.NewPhysicalModelRecorder(f.DB).Start(ctx, missingReceipt)
	require.ErrorIs(t, err, physicalcall.ErrOutcomeUnknown, "approval cannot enable a non-durable generation path")
	unrelated := unattributed
	unrelated.PhysicalCallID = strings.Repeat("c", 32)
	unrelated.Metadata.KnowledgeBaseID = "public-two"
	unrelated.Metadata.DocumentIDs = []string{"another-known-document"}
	unrelated.Metadata.ReplayKey = physicalcall.ReplayKey(unrelated.Metadata)
	require.NoError(t, repository.NewPhysicalModelRecorder(f.DB).Start(ctx, unrelated))
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results <- repository.NewPhysicalModelRecorder(f.DB).Start(ctx, newCall(fmt.Sprintf("%032x", i+16)))
		}(i)
	}
	wg.Wait()
	close(results)
	admitted := 0
	for err := range results {
		if err == nil {
			admitted++
		} else {
			require.True(t, errors.Is(err, physicalcall.ErrOutcomeUnknown), "unexpected rejection: %v", err)
		}
	}
	require.Equal(t, 1, admitted, "explicit approval is not an unlimited retry grant")
	require.NoError(t, f.DB.Exec("DELETE FROM physical_model_calls WHERE physical_call_id=?",
		unrelated.PhysicalCallID).Error)
	var count int64
	require.NoError(t, f.DB.Table("physical_model_calls").Count(&count).Error)
	require.EqualValues(t, 2, count, "the new dispatch consumes the original plan's cumulative budget")
	var linked int64
	require.NoError(t, f.DB.Raw(`SELECT count(*) FROM physical_model_calls
 WHERE metadata->'rebuilt_known_result_calls' @> CAST(? AS jsonb)`, `["`+priorID+`"]`).Scan(&linked).Error)
	require.EqualValues(t, 1, linked)
	require.NoError(t, f.DB.Table("physical_model_calls").Where("physical_call_id<>?", priorID).
		Updates(map[string]any{
			"outcome": "http_success", "http_status": 200, "body_complete": true,
			"response_received_at": time.Now().UTC(), "response_hash": strings.Repeat("9", 64),
			"input_tokens": 100, "output_tokens": 20,
		}).Error)
	err = repository.NewPhysicalModelRecorder(f.DB).Start(ctx, newCall(strings.Repeat("a", 32)))
	require.ErrorIs(t, err, physicalcall.ErrOutcomeUnknown, "the replacement's own paid response is not approved again")
	var prior struct {
		Outcome, PersistenceStatus string
		InputTokens, OutputTokens  int64
	}
	require.NoError(t, f.DB.Table("physical_model_calls").Where("physical_call_id=?", priorID).Take(&prior).Error)
	require.Equal(t, "http_success", prior.Outcome)
	require.Equal(t, "not_observed", prior.PersistenceStatus)
	require.EqualValues(t, 100, prior.InputTokens)
}

func TestWikiInputTracePostgresKnownResultRebuildRejectsUncertainOrForeignCalls(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	id := strings.Repeat("a", 32)
	plan := repository.WikiSourceRecoveryPlan{
		PlanID: strings.Repeat("b", 64), KnowledgeID: "public-two-doc",
		SourceVersion: strings.Repeat("c", 64), MaxModelCalls: 5, RebuildKnownResults: []string{id},
	}
	m := physicalcall.Metadata{
		TenantID: 1, ModelID: "model", KnowledgeBaseID: "public-two",
		RecoveryPlanID: plan.PlanID, RecoveryKnowledgeID: plan.KnowledgeID, RecoverySourceVersion: plan.SourceVersion,
		DocumentIDs: []string{plan.KnowledgeID}, ReplayKey: strings.Repeat("d", 64),
		SourceContentHash: strings.Repeat("1", 64), ContextHash: strings.Repeat("2", 64),
		PromptHash: strings.Repeat("3", 64), ModelConfigFingerprint: strings.Repeat("4", 64),
		PromptVersion: strings.Repeat("5", 64),
	}
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	now := time.Now().UTC()
	require.NoError(t, f.DB.Exec(`INSERT INTO physical_model_calls
 (physical_call_id,owner_instance_id,tenant_id,logical_operation_id,model_id,metadata,request_started_at)
 VALUES (?, 'synthetic-owner',1,'candidate','model',CAST(? AS jsonb),?)`, id, string(raw), now).Error)
	require.NoError(t, f.DB.Table("physical_model_calls").Where("physical_call_id=?", id).Updates(map[string]any{
		"outcome": "http_success", "body_complete": true, "http_status": 200, "response_received_at": now,
		"response_hash": strings.Repeat("f", 64), "input_tokens": 100, "output_tokens": 20,
	}).Error)
	_, err = repository.ReviewWikiKnownResultRebuild(f.DB, 1, "public-two", plan)
	require.NoError(t, err, "the control record is eligible before each individual rejection is tested")
	for _, tc := range []struct {
		name    string
		changes map[string]any
		mutate  func(*physicalcall.Metadata)
	}{
		{name: "unknown", changes: map[string]any{"outcome": "outcome_unknown", "response_received_at": nil}},
		{name: "incomplete", changes: map[string]any{"body_complete": false}},
		{name: "unknown_usage", changes: map[string]any{"input_tokens": nil}},
		{name: "already_persisted", changes: map[string]any{"persistence_status": "persisted"}},
		{name: "provider_error", changes: map[string]any{"outcome": "http_error", "http_status": 500}},
		{name: "missing_response_hash", changes: map[string]any{"response_hash": ""}},
		{name: "missing_input_fence", mutate: func(m *physicalcall.Metadata) { m.ContextHash = "" }},
		{name: "foreign_tenant", mutate: func(m *physicalcall.Metadata) { m.TenantID = 2 }},
		{name: "foreign_kb", mutate: func(m *physicalcall.Metadata) { m.KnowledgeBaseID = "other" }},
		{name: "foreign_plan", mutate: func(m *physicalcall.Metadata) { m.RecoveryPlanID = strings.Repeat("a", 64) }},
		{name: "foreign_source", mutate: func(m *physicalcall.Metadata) { m.RecoveryKnowledgeID = "another-source" }},
		{name: "changed_version", mutate: func(m *physicalcall.Metadata) {
			m.RecoverySourceVersion = strings.Repeat("e", 64)
		}},
		{name: "page_generation", mutate: func(m *physicalcall.Metadata) { m.GenerationID = "page-generation" }},
		{name: "partial_generation_owner", mutate: func(m *physicalcall.Metadata) { m.GenerationOwner = "owner" }},
		{name: "page_identity", mutate: func(m *physicalcall.Metadata) { m.WikiPageID = "page" }},
		{name: "multiple_documents", mutate: func(m *physicalcall.Metadata) {
			m.DocumentIDs = append(m.DocumentIDs, "other")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := map[string]any{
				"outcome": "http_success", "body_complete": true, "http_status": 200,
				"response_received_at": now, "response_hash": strings.Repeat("f", 64),
				"input_tokens": 100, "output_tokens": 20, "persistence_status": "not_observed",
				"metadata": gorm.Expr("CAST(? AS jsonb)", string(raw)),
			}
			for key, value := range tc.changes {
				base[key] = value
			}
			if tc.mutate != nil {
				copyOf := m
				copyOf.DocumentIDs = append([]string(nil), m.DocumentIDs...)
				tc.mutate(&copyOf)
				changed, err := json.Marshal(copyOf)
				require.NoError(t, err)
				base["metadata"] = gorm.Expr("CAST(? AS jsonb)", string(changed))
			}
			require.NoError(t, f.DB.Table("physical_model_calls").Where("physical_call_id=?", id).Updates(base).Error)
			_, err := repository.ReviewWikiKnownResultRebuild(f.DB, 1, "public-two", plan)
			require.Error(t, err)
		})
	}
}
