package memory

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// newConsolidationHarness gives the service a model, because consolidation is
// the model's decision: without one there is nothing to test but the refusal.
func newConsolidationHarness(t *testing.T) (*Service, *stubTenantRepo, *stubModelService) {
	t.Helper()
	svc, _, tenantRepo := newMemoryHarness(t)
	models := &stubModelService{
		workspaceModels: []*types.Model{
			{ID: "chat-1", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
		},
		response: `{"statement":"回答直接给结论，不要铺垫"}`,
	}
	svc.modelService = models
	return svc, tenantRepo, models
}

func seedItem(
	t *testing.T, svc *Service, ctx context.Context, scope interfaces.MemoryScope,
	kind, topic, content, key string,
) {
	t.Helper()
	require.NoError(t, svc.repo.CreateItem(ctx, &types.MemoryItem{
		ID: uuid.New().String(), TenantID: scope.TenantID, SubjectID: scope.SubjectID,
		Kind: kind, Topic: topic, Content: content, NormalizedKey: key,
		Status: types.MemoryStatusActive, Origin: types.MemoryOriginManual,
		Importance: 3, ValidFrom: time.Now(),
	}))
}

func seedSimilarPreferences(t *testing.T, svc *Service, ctx context.Context, scope interfaces.MemoryScope) {
	t.Helper()
	seedItem(t, svc, ctx, scope, types.MemoryKindPreference, "回答风格", "回答直接给结论不要铺垫", "k-a")
	seedItem(t, svc, ctx, scope, types.MemoryKindPreference, "回答风格", "回答直接给结论不用铺垫", "k-b")
}

// Demotion is maintenance, not a user edit: it must lower importance without
// relabeling the memory as manually authored.
func TestDemoteStaleTaskPreservesProvenance(t *testing.T) {
	svc, tenantRepo, _ := newConsolidationHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	item := &types.MemoryItem{
		ID: uuid.New().String(), TenantID: scope.TenantID, SubjectID: scope.SubjectID,
		Kind: types.MemoryKindTask, Topic: "旅行", Content: "下个月去成都",
		NormalizedKey: "trip", Status: types.MemoryStatusActive,
		Origin: types.MemoryOriginExtracted, SourceMessageID: "message-1",
		Importance: 3, ValidFrom: time.Now().Add(-60 * 24 * time.Hour),
	}
	require.NoError(t, svc.repo.CreateItem(ctx, item))

	require.Equal(t, 1, svc.demoteStaleTasks(ctx, scope, []*types.MemoryItem{item}))
	stored, err := svc.repo.GetItem(ctx, scope, item.ID)
	require.NoError(t, err)
	require.Equal(t, 1, stored.Importance)
	require.Equal(t, types.MemoryOriginExtracted, stored.Origin)
	require.Equal(t, "message-1", stored.SourceMessageID)
}

// Renaming an interest follows the subject, not the user's own wording. It
// must not turn an extracted memory into a manual one either.
func TestAutomaticInterestRenamePreservesProvenance(t *testing.T) {
	svc, tenantRepo, _ := newConsolidationHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	item := &types.MemoryItem{
		ID: uuid.New().String(), TenantID: scope.TenantID, SubjectID: scope.SubjectID,
		Kind: types.MemoryKindInterest, Topic: "旧标签", Content: "旧标签",
		NormalizedKey: types.MemoryItemKey("旧标签", "旧标签"), Status: types.MemoryStatusActive,
		Origin: types.MemoryOriginExtracted, SourceMessageID: "message-2",
		Importance: 3, ValidFrom: time.Now(),
	}
	require.NoError(t, svc.repo.CreateItem(ctx, item))

	svc.renameInterestItem(ctx, scope, "旧标签", "新标签")

	stored, err := svc.repo.GetItem(ctx, scope, item.ID)
	require.NoError(t, err)
	require.Equal(t, "新标签", stored.Content)
	require.Equal(t, types.MemoryOriginExtracted, stored.Origin)
	require.Equal(t, "message-2", stored.SourceMessageID)
}

// A manual edit made while the model is deciding must win: the merge is
// based on a snapshot the user has already corrected, so superseding it
// would silently undo their correction (Tencent/WeKnora#4991).
func TestAuditPublicConsolidationPreservesConcurrentManualEdit(t *testing.T) {
	svc, tenantRepo, models := newConsolidationHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	seedSimilarPreferences(t, svc, ctx, scope)

	items, _, err := svc.repo.ListItems(ctx, scope, types.MemoryStatusActive, 10, 0)
	require.NoError(t, err)
	require.Len(t, items, 2)
	var editedID string
	for _, item := range items {
		if item.Content == "回答直接给结论不用铺垫" {
			editedID = item.ID
		}
	}
	require.NotEmpty(t, editedID, "the second seeded preference must be findable")

	edited := false
	models.onChat = func() {
		if edited {
			return
		}
		edited = true
		_, err := svc.UpdateItem(ctx, editedID, "回答先讲推理过程再给结论", 3)
		require.NoError(t, err)
	}

	result, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.True(t, edited, "the edit must have run while the model call was in flight")
	require.Equal(t, 0, result.Merged)
	require.Equal(t, types.MemoryConsolidationSkipConcurrentEdit, result.Skipped)

	stored, err := svc.repo.GetItem(ctx, scope, editedID)
	require.NoError(t, err)
	require.Equal(t, types.MemoryStatusActive, stored.Status)
	require.Equal(t, "回答先讲推理过程再给结论", stored.Content,
		"the manual correction survives the review")

	_, total, err := svc.ListItems(ctx, types.MemoryStatusActive, 10, 0)
	require.NoError(t, err)
	require.Equal(t, int64(2), total, "no replacement was written and nothing was superseded")
}

func TestConsolidateNowMergesNearDuplicatesWithoutWaiting(t *testing.T) {
	svc, tenantRepo, _ := newConsolidationHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	require.NoError(t, svc.repo.MarkConsolidated(ctx, scope))
	seedSimilarPreferences(t, svc, ctx, scope)

	result, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Merged, "an explicit review must merge even if the daily pass just ran")
	require.Empty(t, result.Skipped)

	_, total, err := svc.ListItems(ctx, types.MemoryStatusActive, 10, 0)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)

	_, superseded, err := svc.ListItems(ctx, types.MemoryStatusSuperseded, 10, 0)
	require.NoError(t, err)
	require.GreaterOrEqual(t, superseded, int64(1))
}

// The pair that prompted this: two profiles that contradict each other share
// 0.50 of their tokens, just under the bar the unattended pass uses, so the
// button reported "nothing to do" in milliseconds without the model ever
// seeing the one contradiction a person would want resolved.
func TestAReviewSomeoneAskedForShowsTheModelBorderlinePairs(t *testing.T) {
	svc, tenantRepo, models := newConsolidationHarness(t)
	models.response = `{"statement":"我叫wizardchen，我是一个作家"}`
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	seedItem(t, svc, ctx, scope, types.MemoryKindProfile, "", "我叫wizard，我是一个画家", "p-a")
	seedItem(t, svc, ctx, scope, types.MemoryKindProfile, "职业", "我叫wizardchen，我是一个作家", "p-b")

	items, _, err := svc.repo.ListItems(ctx, scope, types.MemoryStatusActive, 50, 0)
	require.NoError(t, err)
	require.Empty(t, clusterSimilar(items),
		"this pair is below the unattended bar; that is what makes it worth asking about")

	result, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Candidates)
	require.Equal(t, 1, result.Merged)
	require.Equal(t, 2, result.Reviewed)
}

// Candidate selection is recall, not judgement. The model is asked about every
// group and says so when the records are different things, and that answer has
// to survive as "we looked" rather than "nothing looked alike".
func TestTheModelGetsTheFinalSayOnWhatIsADuplicate(t *testing.T) {
	svc, tenantRepo, models := newConsolidationHarness(t)
	models.response = `{"statement":""}`
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	seedSimilarPreferences(t, svc, ctx, scope)

	result, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, result.Merged)
	require.Equal(t, 1, result.Candidates)
	require.Equal(t, types.MemoryConsolidationSkipModelDeclined, result.Skipped)

	_, total, err := svc.ListItems(ctx, types.MemoryStatusActive, 10, 0)
	require.NoError(t, err)
	require.Equal(t, int64(2), total, "the model said these are different things")
}

// Merging supersedes wordings the user gave us. Doing that on a token overlap
// because the model was unreachable would destroy information on the strength
// of a heuristic that was never meant to decide anything.
func TestAnUnreachableModelStopsTheReviewInsteadOfGuessing(t *testing.T) {
	svc, tenantRepo, _ := newConsolidationHarness(t)
	svc.modelService = nil
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	seedSimilarPreferences(t, svc, ctx, scope)

	result, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, result.Merged)
	require.Equal(t, types.MemoryConsolidationSkipModelUnavailable, result.Skipped)

	_, total, err := svc.ListItems(ctx, types.MemoryStatusActive, 10, 0)
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
}

// Zeroes are the normal outcome, so a review that changed nothing has to say
// which kind of nothing it was.
func TestAReviewThatChangesNothingSaysWhy(t *testing.T) {
	svc, tenantRepo, _ := newConsolidationHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	seedItem(t, svc, ctx, scope, types.MemoryKindInterest, "小微SDK设备接入", "小微SDK设备接入", "i-a")
	seedItem(t, svc, ctx, scope, types.MemoryKindInterest, "WeKnora混合检索", "WeKnora混合检索", "i-b")

	result, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.Equal(t, types.MemoryConsolidationSkipNoCandidates, result.Skipped)
	require.Equal(t, 2, result.Reviewed)
}

// The button is Viewer-level and each press is worth up to forcedMaxClusters
// model calls, which a store the model keeps declining would repeat forever.
func TestASecondReviewRightAwayIsRefused(t *testing.T) {
	svc, tenantRepo, models := newConsolidationHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	seedSimilarPreferences(t, svc, ctx, scope)

	first, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, first.Merged)
	callsAfterFirst := models.callCount()

	second, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.Equal(t, types.MemoryConsolidationSkipTooSoon, second.Skipped)
	require.Equal(t, callsAfterFirst, models.callCount(),
		"a refused review must not reach the model at all")
}

// The two clocks are separate so that the maintenance pass, which runs on its
// own schedule and marks the subject consolidated, cannot make the button
// report that the person only just asked for something they never asked for.
func TestTheDailyPassDoesNotRateLimitTheButton(t *testing.T) {
	svc, tenantRepo, _ := newConsolidationHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	seedSimilarPreferences(t, svc, ctx, scope)

	svc.consolidateIfDue(ctx, scope, svc.workspaceConfig(ctx, 1), "chat-1")

	result, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.NotEqual(t, types.MemoryConsolidationSkipTooSoon, result.Skipped)
	require.Equal(t, 1, result.Merged)
}

func TestScheduledConsolidationIgnoresAHandfulOfMemories(t *testing.T) {
	svc, tenantRepo, models := newConsolidationHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	seedSimilarPreferences(t, svc, ctx, scope)

	svc.consolidateIfDue(ctx, scope, svc.workspaceConfig(ctx, 1), "chat-1")
	require.Zero(t, models.callCount(),
		"the daily pass must not spend a model call on a handful of items")
	_, total, err := svc.ListItems(ctx, types.MemoryStatusActive, 10, 0)
	require.NoError(t, err)
	require.Equal(t, int64(2), total)
}

// Demotion earlier in the same review rewrites updated_at through
// UpdateItemContent. That is maintenance, not a manual edit: stale tasks
// demoted this round must still merge in the same round instead of being
// discarded as a concurrent edit (review on #6414).
func TestConsolidationMergesTasksDemotedInSameReview(t *testing.T) {
	svc, tenantRepo, _ := newConsolidationHarness(t)
	ctx := enabledCtx(t, tenantRepo, 1, "alice")
	scope := scopeFor(t, ctx)
	_, err := svc.repo.EnsureSubject(ctx, scope)
	require.NoError(t, err)
	for i, content := range []string{"回答直接给结论不要铺垫", "回答直接给结论不用铺垫"} {
		require.NoError(t, svc.repo.CreateItem(ctx, &types.MemoryItem{
			ID: uuid.New().String(), TenantID: scope.TenantID, SubjectID: scope.SubjectID,
			Kind: types.MemoryKindTask, Topic: "回答风格", Content: content,
			NormalizedKey: fmt.Sprintf("stale-%d", i), Status: types.MemoryStatusActive,
			Origin: types.MemoryOriginExtracted, Importance: 3,
			ValidFrom: time.Now().Add(-60 * 24 * time.Hour),
		}))
	}

	result, err := svc.ConsolidateNow(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, result.Demoted)
	require.Equal(t, 1, result.Merged, "demoted tasks merge in the same review, not a day later")
	require.NotEqual(t, types.MemoryConsolidationSkipConcurrentEdit, result.Skipped)
}
