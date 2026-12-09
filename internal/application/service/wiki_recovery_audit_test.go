package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiInputTracePostgresRecoveryAudit(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	db := f.DB
	addWikiSelectionDocument(t, db, "audit-pending", "web", "finalizing", "enabled")
	repo := repository.NewWikiPageRepository(db)
	work, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	create := func(ctx context.Context, id string) *types.WikiPage {
		p := &types.WikiPage{
			ID: id, TenantID: 1, KnowledgeBaseID: "public-two", Slug: "concept/" + id,
			Title: id, Content: "PRIVATE_AUDIT_BODY_MUST_NOT_BE_EXPORTED", PageType: "concept",
			Status: "published", Version: 1, SourceRefs: types.StringArray{"public-two-doc"},
		}
		require.NoError(t, repo.Create(ctx, p))
		return p
	}
	narrow, _ := repository.StartWikiInputTrace(work, "public-two-doc")
	valid := create(narrow, "audit-valid")
	broad := create(work, "audit-broad")
	missing := create(narrow, "audit-missing")
	require.NoError(t, db.Exec("DELETE FROM wiki_mcp_provenance WHERE page_id=?", missing.ID).Error)

	before, err := repository.AuditWikiRecovery(context.Background(), db, 1, "public-two")
	require.NoError(t, err)
	byID := map[string]repository.WikiRecoveryPageAudit{}
	for _, p := range before.Pages {
		byID[p.ID] = p
	}
	require.True(t, byID[valid.ID].CompletedValid)
	require.True(t, byID[broad.ID].GenerationValid, "ready raw inputs remain generation inputs")
	require.False(t, byID[broad.ID].CompletedValid, "a pending dependency is not a completed source")
	require.Equal(t, "source_not_completed", byID[broad.ID].Reason)
	require.Equal(t, "missing_provenance", byID[missing.ID].Reason)

	input := repository.WikiCheckpointInput{
		TenantID: 1, KnowledgeBaseID: "public-two", DocumentIDs: []string{"public-two-doc"},
		SourceRevision:    physicalDigest(map[string]string{"public-two-doc": before.SourceEpochs["public-two-doc"]}),
		SourceContentHash: physicalDigest(map[string]string{"public-two-doc": before.SourceVersion["public-two-doc"]}),
		SourceSetFingerprint: physicalDigest([]string{
			physicalDigest(before.SourceEpochs), physicalDigest(before.SourceVersion),
		}),
		PageID: valid.ID, PageSlug: valid.Slug, PageETag: valid.BodyDependencyETag(),
	}
	raw, err := json.Marshal(input)
	require.NoError(t, err)
	result := repository.WikiCheckpointResult{Content: "PRIVATE_SAVED_RESULT_NOT_EXPORTED", FinishReason: "stop"}
	resultJSON, err := json.Marshal(result)
	require.NoError(t, err)
	require.NoError(t, db.Exec(`INSERT INTO wiki_generation_checkpoints
 (checkpoint_key,application_key,tenant_id,knowledge_base_id,page_slug,input_fingerprints,state,
 owner_token,batch_token,result_json,result_sha256,generation_attempts)
 VALUES (?,?,1,'public-two',?,?::jsonb,'generated','synthetic-owner','synthetic-batch',?::jsonb,?,1)`,
		strings.Repeat("a", 64), strings.Repeat("b", 64), valid.Slug, string(raw), string(resultJSON),
		physicalDigest(result)).Error)
	audit, err := repository.AuditWikiRecovery(context.Background(), db, 1, "public-two")
	require.NoError(t, err)
	require.Len(t, audit.Checkpoints, 1)
	checkpoint := audit.Checkpoints[0]
	require.True(t, checkpoint.SourceInputsMatch)
	require.True(t, checkpoint.FullSourceFenceMatch)
	require.True(t, checkpoint.InputPageMatch)
	require.True(t, checkpoint.ResultHashValid)
	require.Equal(t, "generated", checkpoint.State, "audit never applies the saved result")
	encoded, err := json.Marshal(audit)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "PRIVATE_AUDIT_BODY")
	require.NotContains(t, string(encoded), "PRIVATE_SAVED_RESULT")
	require.NotContains(t, string(encoded), "synthetic-owner")
	again, err := repository.AuditWikiRecovery(context.Background(), db, 1, "public-two")
	require.NoError(t, err)
	require.Equal(t, audit.Snapshot, again.Snapshot, "read-only repeat does not alter page or recovery state")
	_, err = repository.AuditWikiRecovery(context.Background(), db, 2, "public-two")
	require.Error(t, err, "audit cannot cross its exact tenant anchor")

	// Verify database enforcement, rather than trusting a read_only label.
	type writeProbe struct{}
	var tried atomic.Bool
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("synthetic-audit-write", func(tx *gorm.DB) {
		if tx.Statement.Context.Value(writeProbe{}) == true && tried.CompareAndSwap(false, true) {
			probe := tx.Session(&gorm.Session{NewDB: true})
			_ = tx.AddError(
				probe.Exec("UPDATE knowledges SET title='MUST_NOT_BE_WRITTEN' WHERE id='public-two-doc'").Error,
			)
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove("synthetic-audit-write") })
	_, err = repository.AuditWikiRecovery(
		context.WithValue(context.Background(), writeProbe{}, true),
		db,
		1,
		"public-two",
	)
	require.ErrorContains(t, err, "read-only")
	require.True(t, tried.Load())
	var title string
	require.NoError(t, db.Table("knowledges").Select("title").Where("id='public-two-doc'").Scan(&title).Error)
	require.NotEqual(t, "MUST_NOT_BE_WRITTEN", title)
}
