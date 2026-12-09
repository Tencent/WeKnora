package service

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/stretchr/testify/require"
)

func TestWikiInputTracePostgresUnknownPaidResultSurvivesUnrelatedEpochChanges(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	ctx := context.Background()
	recorder := repository.NewPhysicalModelRecorder(f.DB)
	m := physicalcall.Metadata{
		TenantID: 1, KnowledgeBaseID: "public-two", DocumentIDs: []string{"public-two-doc"}, ModelID: "model", LogicalOperationID: "original-operation",
		SourceContentHash: strings.Repeat(
			"a",
			64,
		), SourceRevision: strings.Repeat("b", 64), SourceSetFingerprint: strings.Repeat("c", 64),
		PromptHash: strings.Repeat(
			"d",
			64,
		), ContextHash: strings.Repeat("e", 64), ModelConfigFingerprint: strings.Repeat("f", 64), PromptVersion: strings.Repeat("1", 64),
	}
	start := func(id string, metadata physicalcall.Metadata) error {
		metadata.ReplayKey = physicalcall.ReplayKey(metadata)
		return recorder.Start(ctx, physicalcall.Started{PhysicalCallID: id, Metadata: metadata, StartedAt: time.Now()})
	}
	require.NoError(t, start("unknown-original", m))
	require.NoError(t, recorder.RequestWritten(ctx, "unknown-original", time.Now(), ""))
	require.NoError(
		t,
		recorder.ResponseHeaders(
			ctx,
			physicalcall.Headers{
				PhysicalCallID:    "unknown-original",
				ReceivedAt:        time.Now(),
				HTTPStatus:        200,
				ProviderRequestID: "original-provider-request",
			},
		),
	)
	next := m
	next.SourceRevision = strings.Repeat("2", 64)
	next.SourceSetFingerprint = strings.Repeat("3", 64)
	err := start("must-not-replay", next)
	var blocked *physicalcall.ReplayBlockedError
	require.ErrorAs(t, err, &blocked)
	require.Equal(t, "unknown-original", blocked.PhysicalCallID)
	require.Equal(t, "original-provider-request", blocked.ProviderRequestID)
	// Actual new request data has an independent identity. No authority gate
	// or cached-output restoration rule is changed by this denial-only guard.
	next.PromptHash = strings.Repeat("4", 64)
	next.ContextHash = strings.Repeat("5", 64)
	require.NoError(t, start("actual-new-context", next))
	// Complete explicit rejection with zero usage remains safely retryable.
	safe := m
	safe.PromptHash = strings.Repeat("6", 64)
	safe.ContextHash = strings.Repeat("7", 64)
	require.NoError(t, start("safe-rejection", safe))
	status := 429
	zero := int64(0)
	require.NoError(
		t,
		recorder.Finish(
			ctx,
			physicalcall.Finished{
				PhysicalCallID: "safe-rejection",
				FinishedAt:     time.Now(),
				HTTPStatus:     &status,
				Outcome:        "http_error",
				BodyComplete:   true,
				Usage:          physicalcall.Usage{InputTokens: &zero, OutputTokens: &zero},
			},
		),
	)
	safe.SourceRevision = next.SourceRevision
	safe.SourceSetFingerprint = next.SourceSetFingerprint
	require.NoError(t, start("safe-retry", safe))
	// HTTP success alone is not a persisted generation result.
	for _, key := range []string{strings.Repeat("8", 64), strings.Repeat("9", 64)} {
		require.NoError(t, f.DB.Exec(`INSERT INTO wiki_generation_checkpoints
 (checkpoint_key,application_key,tenant_id,knowledge_base_id,page_slug,input_fingerprints,state,owner_token,batch_token)
 VALUES (?,?,1,'public-two','concept/private-result','{}'::jsonb,'generating','owner','batch')`, key, key).Error)
	}
	lost := m
	lost.PromptHash = strings.Repeat("0", 64)
	lost.ContextHash = strings.Repeat("a", 64)
	lost.GenerationID = strings.Repeat("8", 64)
	lost.GenerationOwner = "owner"
	require.NoError(t, start("http-success-result-lost", lost))
	status = 200
	require.NoError(
		t,
		recorder.Finish(
			ctx,
			physicalcall.Finished{
				PhysicalCallID:    "http-success-result-lost",
				FinishedAt:        time.Now(),
				HTTPStatus:        &status,
				Outcome:           "http_success",
				BodyComplete:      true,
				ProviderRequestID: "paid-success-result-unresolved",
			},
		),
	)
	lost.GenerationID = strings.Repeat("9", 64)
	lost.SourceRevision = next.SourceRevision
	lost.SourceSetFingerprint = next.SourceSetFingerprint
	err = start("must-not-repeat-lost-success", lost)
	require.ErrorAs(t, err, &blocked)
	require.Equal(t, "paid-success-result-unresolved", blocked.ProviderRequestID)
}
