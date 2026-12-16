package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	lite "github.com/Tencent/WeKnora/internal/application/repository/retriever/sqlite"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// Only gate the timing of one RPC. SQL and index writes are real SQLite statements.
type faqIndexGate struct {
	interfaces.RetrieveEngineService
	paused, resume chan struct{}
	pauseTag       string
}

func (g *faqIndexGate) BatchUpdateChunkTagID(ctx context.Context, tags map[string]string) error {
	if g.paused != nil && tags["one"] == g.pauseTag {
		close(g.paused)
		select {
		case <-g.resume:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return g.RetrieveEngineService.BatchUpdateChunkTagID(ctx, tags)
}

func newFAQIndexFixture(t *testing.T) (*faqWriteFixture, *faqIndexGate) {
	t.Helper()
	f := newFAQWriteFixture(t)
	db, err := f.db.DB()
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	r := lite.NewSQLiteRetrieveEngineRepository(f.db)
	require.NoError(t, f.db.Exec(`INSERT INTO lite_embeddings
		(source_id,source_type,chunk_id,knowledge_id,knowledge_base_id,tag_id,content,dimension,is_enabled)
		VALUES ('one',1,'one','faq','kb','tag','text',2,1)`).Error)
	g := &faqIndexGate{RetrieveEngineService: retriever.NewKVHybridRetrieveEngine(r, r.EngineType())}
	f.svc.retrieveEngine = &fakeFanoutRegistry{byStore: map[string]interfaces.RetrieveEngineService{"write-store": g}}
	return f, g
}

type faqIndexRow struct {
	TagID     string
	IsEnabled bool
}

func requireFAQIndexMatches(t *testing.T, f *faqWriteFixture) {
	t.Helper()
	var sql, idx faqIndexRow
	require.NoError(t, f.db.Raw("SELECT tag_id,is_enabled FROM chunks WHERE id='one'").Scan(&sql).Error)
	require.NoError(t, f.db.Raw("SELECT tag_id,is_enabled FROM lite_embeddings WHERE chunk_id='one'").Scan(&idx).Error)
	t.Logf("SQL=%+v index=%+v", sql, idx)
	require.Equal(t, sql, idx)
}

func setFAQTestTag(f *faqWriteFixture, seq int64) error {
	return f.svc.UpdateFAQEntryTagBatch(f.ctx, "kb", map[int64]*int64{1: &seq})
}

func TestFAQSyncConcurrentNoOp(t *testing.T) {
	f, g := newFAQIndexFixture(t)
	g.pauseTag = "tag"
	g.paused = make(chan struct{})
	g.resume = make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- setFAQTestTag(f, 11) }()
	select {
	case <-g.paused:
		err := setFAQTestTag(f, 12)
		close(g.resume)
		require.NoError(t, <-done)
		require.NoError(t, err)
	case err := <-done:
		require.NoError(t, err)
		require.NoError(t, setFAQTestTag(f, 12))
	case <-time.After(10 * time.Second):
		close(g.resume)
		t.Fatal("waiting for old request")
	}
	requireFAQIndexMatches(t, f)
}

func TestFAQSyncIndexRetry(t *testing.T) {
	for _, kind := range []string{"by-id", "by-tag", "combined", "same-tag", "clone"} {
		t.Run(kind, func(t *testing.T) {
			f, _ := newFAQIndexFixture(t)
			next := int64(12)
			update := types.FAQEntryFieldsUpdate{TagID: &next}
			column := "tag_id"
			no := false
			if kind == "combined" {
				column = "is_enabled"
				update.IsEnabled = &no
			}
			require.NoError(t, f.db.Exec(`CREATE TRIGGER fault BEFORE UPDATE OF `+column+` ON lite_embeddings
		BEGIN SELECT RAISE(ABORT,'index unavailable'); END`).Error)
			apply := func() error {
				switch kind {
				case "by-id":
					return setFAQTestTag(f, 12)
				case "same-tag":
					return setFAQTestTag(f, 11)
				case "by-tag":
					return f.svc.UpdateFAQEntryFieldsBatch(f.ctx, "kb", &types.FAQEntryFieldsBatchUpdate{
						ByTag: map[int64]types.FAQEntryFieldsUpdate{11: update},
					})
				case "clone":
					pairs := []types.FAQChunkSyncPair{{SrcChunkID: "two", DstChunkID: "one"}}
					resolve := func(string) string { return "next" }
					plan, err := f.svc.buildFAQStatusSyncPlan(f.ctx, 7, 7, pairs, resolve)
					if err != nil {
						return err
					}
					return f.svc.syncFAQChunkStatusBatch(f.ctx, f.kb, plan.Pairs, plan.SrcByID, plan.DstByID, resolve)
				default:
					return f.svc.UpdateFAQEntryFieldsBatch(f.ctx, "kb", &types.FAQEntryFieldsBatchUpdate{
						ByID: map[int64]types.FAQEntryFieldsUpdate{1: update},
					})
				}
			}
			err := apply()
			if kind == "same-tag" {
				require.NoError(t, err, "an unchanged tag with no pending work must not write the index")
				requireFAQIndexMatches(t, f)
				return
			}
			require.ErrorContains(t, err, "index unavailable")
			require.NoError(t, f.db.Exec("DROP TRIGGER fault").Error)
			require.NoError(t, apply())
			requireFAQIndexMatches(t, f)
		})
	}
}

func TestFAQSyncEnqueueRollback(t *testing.T) {
	f, _ := newFAQIndexFixture(t)
	require.NoError(t, f.db.Exec(`CREATE TRIGGER stop_queue BEFORE INSERT ON task_pending_ops
		BEGIN SELECT RAISE(ABORT,'queue unavailable'); END`).Error)
	require.ErrorContains(t, setFAQTestTag(f, 12), "queue unavailable")
	row, err := f.chunks.GetChunkByID(f.ctx, 7, "one")
	require.NoError(t, err)
	require.Equal(t, "tag", row.TagID)
	requireFAQIndexMatches(t, f)
}

func TestFAQSyncClaimTakeover(t *testing.T) {
	f, _ := newFAQIndexFixture(t)
	queue := f.svc.taskPendingRepo.(faqFieldQueue)
	const scope = types.TaskScopeKnowledgeBase
	op := &types.TaskPendingOp{
		TenantID: 7, Scope: scope, ScopeID: "kb",
		DedupKey: "one", Op: "tag", TaskType: types.TaskFAQSyncFields,
	}
	require.NoError(t, queue.Enqueue(f.ctx, op))
	first, err := queue.ClaimFAQChanges(f.ctx, f.kb, []string{op.DedupKey}, time.Time{})
	require.NoError(t, err)
	require.Len(t, first, 1)
	// Emulate lease expiry without sleeps.
	second, err := queue.ClaimFAQChanges(f.ctx, f.kb, []string{op.DedupKey}, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, second, 1)
	require.Greater(t, second[0].ClaimEpoch, first[0].ClaimEpoch)
	for _, success := range []bool{true, false} {
		require.Error(t, queue.SettleFAQChanges(f.ctx, first, success))
	}
	require.NoError(t, queue.SettleFAQChanges(f.ctx, second, true))
}

func TestFAQSyncReplaysLatestAfterFailure(t *testing.T) {
	f, _ := newFAQIndexFixture(t)
	require.NoError(t, f.db.Exec(`CREATE TRIGGER fault BEFORE UPDATE OF tag_id ON lite_embeddings
		BEGIN SELECT RAISE(ABORT,'index unavailable'); END`).Error)
	require.ErrorContains(t, setFAQTestTag(f, 12), "index unavailable")
	require.NoError(t, f.db.Exec("DROP TRIGGER fault").Error)
	// Another instance can recover pending work without retaining the request payload.
	f.svc.taskPendingRepo = repository.NewTaskPendingOpsRepository(f.db)
	require.NoError(t, setFAQTestTag(f, 11))
	requireFAQIndexMatches(t, f)
	count, err := f.svc.taskPendingRepo.PendingCount(f.ctx, types.TaskFAQSyncFields, types.TaskScopeKnowledgeBase, "kb")
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestFAQSyncIgnoresUnrelatedClaim(t *testing.T) {
	f, _ := newFAQIndexFixture(t)
	queue := f.svc.taskPendingRepo.(faqFieldQueue)
	const scope = types.TaskScopeKnowledgeBase
	op := &types.TaskPendingOp{
		TenantID: 7, Scope: scope, ScopeID: "kb",
		DedupKey: "two", Op: "tag", TaskType: types.TaskFAQSyncFields,
	}
	require.NoError(t, queue.Enqueue(f.ctx, op))
	first, err := queue.ClaimFAQChanges(f.ctx, f.kb, []string{op.DedupKey}, time.Time{})
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.NoError(t, setFAQTestTag(f, 12))
	requireFAQIndexMatches(t, f)
	require.NoError(t, queue.SettleFAQChanges(f.ctx, first, true))
}

func TestFAQSyncConcurrentEditsToSameChunk(t *testing.T) {
	f, g := newFAQIndexFixture(t)
	g.pauseTag = "next"
	g.paused, g.resume = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- setFAQTestTag(f, 12) }()
	select {
	case <-g.paused:
		// The first write has read SQL and is about to write the old value.
		err := setFAQTestTag(f, 11)
		close(g.resume)
		require.NoError(t, <-done)
		require.ErrorContains(t, err, "already in progress")
	case err := <-done:
		t.Fatalf("expected the first index write to block, got %v", err)
	case <-time.After(10 * time.Second):
		close(g.resume)
		t.Fatal("waiting for first index write")
	}
	require.NoError(t, setFAQTestTag(f, 11))
	requireFAQIndexMatches(t, f)
}

func TestFAQSyncGroupRetryIgnoresOtherGroups(t *testing.T) {
	f, _ := newFAQIndexFixture(t)
	next := int64(12)
	move := &types.FAQEntryFieldsBatchUpdate{
		ByTag: map[int64]types.FAQEntryFieldsUpdate{11: {TagID: &next}},
	}
	require.NoError(t, f.db.Exec(`CREATE TRIGGER fault BEFORE UPDATE OF tag_id ON lite_embeddings
		BEGIN SELECT RAISE(ABORT,'index unavailable'); END`).Error)
	require.ErrorContains(t, f.svc.UpdateFAQEntryFieldsBatch(f.ctx, "kb", move), "index unavailable")
	// No entries remain under tag 11. A different request must leave the move pending.
	clearTag := int64(0)
	other := &types.FAQEntryFieldsBatchUpdate{
		ByTag: map[int64]types.FAQEntryFieldsUpdate{11: {TagID: &clearTag}},
	}
	require.NoError(t, f.svc.UpdateFAQEntryFieldsBatch(f.ctx, "kb", other))
	require.NoError(t, f.db.Exec("DROP TRIGGER fault").Error)
	require.NoError(t, f.svc.UpdateFAQEntryFieldsBatch(f.ctx, "kb", move))
	requireFAQIndexMatches(t, f)
}
