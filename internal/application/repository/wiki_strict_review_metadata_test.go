package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/wiki/tableguard"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func strictReviewFixture(t *testing.T) (context.Context, *gorm.DB, *wikiPageRepository) {
	t.Helper()
	dialect := os.Getenv("WIKI_STRICT_REVIEW_DIALECT")
	if dialect == "" {
		dialect = "sqlite"
	}
	if dialect == "postgres" {
		dsn := os.Getenv("WIKI_STRICT_TABLES_POSTGRES_DSN")
		require.Contains(t, dsn, "/weknora_wiki_strict_tables_test?")
		t.Setenv("SYNC_EXECUTION_POSTGRES_DSN", dsn)
	}
	db := syncdb.Open(t, dialect)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.TaskPendingOp{}))
	require.NoError(t, db.Create(&types.KnowledgeBase{ID: "review-kb", TenantID: 1, Name: "fixture"}).Error)
	return types.WithExecutionTenant(t.Context(), 1), db, NewWikiPageRepository(db).(*wikiPageRepository)
}

func strictReviewRefusal(id string) error {
	old := &types.WikiPage{
		ID: id, TenantID: 1, KnowledgeBaseID: "review-kb", Slug: "spec-" + id, Version: 7,
		Content: "private retained exact specification 001.20%",
	}
	next := *old
	next.Content = "private rejected changed specification 10%"
	return strictWikiTableRejection(old, &next, tableguard.ErrChanged)
}

func TestWikiStrictReviewRetainsExactReferencesAndIdempotentIdentity(t *testing.T) {
	ctx, db, repo := strictReviewFixture(t)
	one := strictReviewRefusal("one")
	require.NoError(t, RecordStrictWikiTableReview(ctx, repo, 1, "review-kb", one))
	block, err := ReadWikiProcessingBlock(ctx, repo, "review-kb")
	require.NoError(t, err)
	require.NotNil(t, block.StrictReview)
	require.Equal(t, 1, block.StrictReview.ReferenceCount)
	require.Equal(t, 7, block.StrictReview.References[0].ProtectedVersion)
	require.Equal(t, "unavailable", block.StrictReview.References[0].RetentionStatus)
	var row types.TaskPendingOp
	require.NoError(t, db.Where("scope=?", wikiStateScope).Take(&row).Error)
	var payload map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(row.Payload, &payload))
	payload["future_metadata"] = json.RawMessage(`{"preserved":true}`)
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	require.NoError(t, db.Model(&row).Update("payload", raw).Error)
	require.NoError(t, WriteWikiProcessingBlock(ctx, repo, 1, "review-kb", "strict_table_review_required"))
	require.NoError(t, RecordStrictWikiTableReview(ctx, repo, 1, "review-kb", one))
	var same types.TaskPendingOp
	require.NoError(t, db.First(&same, row.ID).Error)
	require.Equal(t, string(raw), string(same.Payload), "duplicate/status refresh retains exact unknown JSON keys")
	require.NoError(t, RecordStrictWikiTableReview(ctx, repo, 1, "review-kb",
		errors.Join(one, strictReviewRefusal("two"))))
	updated, err := ReadWikiProcessingBlock(ctx, repo, "review-kb")
	require.NoError(t, err)
	require.NotEqual(t, block.ReviewID, updated.ReviewID)
	require.Equal(t, block.StrictReview.GroupID, updated.StrictReview.GroupID)
	require.Equal(t, 2, updated.StrictReview.ReferenceCount)
	require.ErrorIs(t, ResumeStrictWikiTableReview(ctx, repo, "review-kb", block.CheckedAt, block.ReviewID),
		ErrWikiPageConflict)
	var snapshots []types.TaskPendingOp
	require.NoError(t, db.Where("scope=? AND op='snapshot'", wikiReviewAuditScope).Find(&snapshots).Error)
	require.Len(t, snapshots, 1)
	require.Equal(t, string(raw), string(snapshots[0].Payload))
	require.NotContains(t, string(same.Payload), "private retained exact specification")
	require.NotContains(t, string(same.Payload), "private rejected changed specification")
}

func TestWikiStrictReviewRetainsOverflowAndDoesNotSettleOriginalWork(t *testing.T) {
	ctx, db, repo := strictReviewFixture(t)
	work := &types.TaskPendingOp{
		TenantID: 1, TaskType: "wiki:ingest", Scope: "knowledge_base",
		ScopeID: "review-kb", Op: "ingest", DedupKey: "document", FailCount: 2,
		Payload: json.RawMessage(`{"v":1}`),
	}
	require.NoError(t, db.Create(work).Error)
	var causes []error
	for i := range 40 {
		causes = append(causes, strictReviewRefusal(fmt.Sprint(i)))
	}
	require.NoError(t, RecordStrictWikiTableReview(ctx, repo, 1, "review-kb", errors.Join(causes...)))
	block, err := ReadWikiProcessingBlock(ctx, repo, "review-kb")
	require.NoError(t, err)
	require.True(t, block.StrictReview.Overflow)
	require.Len(t, block.StrictReview.References, 32)
	require.Equal(t, 40, block.StrictReview.ReferenceCount)
	var count int64
	require.NoError(t, db.Model(&types.TaskPendingOp{}).
		Where("scope=? AND op='evidence'", wikiReviewAuditScope).Count(&count).Error)
	require.EqualValues(t, 40, count)
	var retained types.TaskPendingOp
	require.NoError(t, db.First(&retained, work.ID).Error)
	require.Equal(t, work.FailCount, retained.FailCount)
	require.Equal(t, string(work.Payload), string(retained.Payload))
	require.Nil(t, retained.ClaimedAt)
	_, err = parseStrictReviewCursor(strictReviewCursor(block.StrictReview.GroupID, block.ReviewID, 1),
		block.StrictReview.GroupID, "different-review")
	require.Error(t, err)
	require.NoError(t, ResumeStrictWikiTableReview(ctx, repo, "review-kb", block.CheckedAt, block.ReviewID))
	require.NoError(t, db.Model(&types.TaskPendingOp{}).
		Where("scope=? AND op='evidence'", wikiReviewAuditScope).Count(&count).Error)
	require.EqualValues(t, 40, count, "resume never deletes retained review evidence")
}

func TestWikiStrictReviewCapturesCanonicalPageSeparateFromAbsentGenerationInput(t *testing.T) {
	ctx := WithWikiRecoverySession(t.Context())
	session := ctx.Value(wikiRecoverySessionKey{}).(*wikiRecoverySession)
	session.handle = &WikiCheckpointHandle{
		key: strings.Repeat("a", 64), resultHash: strings.Repeat("b", 64),
		input: WikiCheckpointInput{
			TenantID: 1, KnowledgeBaseID: "review-kb", PageSlug: "spec-one",
			PageRevision: 0, PageETag: "absent-input", SourceSetFingerprint: strings.Repeat("c", 64),
		},
	}
	other := errors.New("other retained classification")
	cause := attachStrictWikiReviewReference(ctx, errors.Join(strictReviewRefusal("one"), other))
	require.ErrorIs(t, cause, tableguard.ErrChanged)
	require.ErrorIs(t, cause, other)
	refs := strictWikiReviewReferences(cause)
	require.Len(t, refs, 1)
	require.Equal(t, 7, refs[0].ProtectedVersion)
	require.Zero(t, refs[0].GenerationInputVersion)
	require.Empty(t, refs[0].GenerationInputPageID)
	require.Equal(t, session.handle.key, refs[0].CheckpointKey)
	require.NotContains(t, cause.Error(), "private")
}

func TestWikiStrictReviewForeignTenantCannotChangeBlock(t *testing.T) {
	ctx, db, repo := strictReviewFixture(t)
	require.Error(t, RecordStrictWikiTableReview(types.WithExecutionTenant(ctx, 2), repo, 2,
		"review-kb", strictReviewRefusal("one")))
	require.Error(t, RecordStrictWikiTableReview(types.WithExecutionTenant(ctx, 2), repo, 1,
		"review-kb", strictReviewRefusal("one")), "an explicit tenant cannot override the current caller")
	var count int64
	require.NoError(t, db.Model(&types.TaskPendingOp{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestWikiStrictReviewPostgresConcurrentMerge(t *testing.T) {
	if os.Getenv("WIKI_STRICT_REVIEW_DIALECT") != "postgres" {
		t.Skip("dedicated PostgreSQL concurrency fixture not selected")
	}
	ctx, db, repo := strictReviewFixture(t)
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, 8)
	for i := range 8 {
		wg.Go(func() {
			<-start
			cause := strictReviewRefusal(fmt.Sprint(i))
			results <- RecordStrictWikiTableReview(ctx, repo, 1, "review-kb", cause)
		})
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	block, err := ReadWikiProcessingBlock(ctx, repo, "review-kb")
	require.NoError(t, err)
	require.Equal(t, 8, block.StrictReview.ReferenceCount)
	var count int64
	require.NoError(t, db.Model(&types.TaskPendingOp{}).
		Where("scope=? AND op='evidence'", wikiReviewAuditScope).Count(&count).Error)
	require.EqualValues(t, 8, count)
}
