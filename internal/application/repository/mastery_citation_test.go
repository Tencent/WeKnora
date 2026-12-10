package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// 单节点窄查询与全量读必须给出同一份证据。前者存在的唯一理由是省掉「为一个节点读
// 整个知识库」，而不是换一套口径 —— 页面浏览回传的水位必须与图谱上显示的完全一致。
// 这条把两条路径钉成同一个结果，否则将来收窄查询时会悄悄让两者分叉。
func TestLoadNodeLedgerMatchesKnowledgeBaseRead(t *testing.T) {
	_, repo := newMasteryDedupDB(t, "mastery-node-ledger")
	ctx := context.Background()
	scope := interfaces.MemoryScope{TenantID: 7, SubjectID: "web_user:alice"}
	cutoff := time.Now().AddDate(0, 0, -30)

	// 本节点：浏览一次、被来源文档引用、收到一个点赞，并被另一页的阅读预热。
	if err := repo.BumpPageView(ctx, scope, "kb-1", "entity/acme", 5); err != nil {
		t.Fatalf("view acme: %v", err)
	}
	if err := repo.BumpPageView(ctx, scope, "kb-1", "entity/other", 9); err != nil {
		t.Fatalf("view other: %v", err)
	}
	if err := repo.BumpSpreadViews(ctx, scope, "kb-1", "entity/other",
		[]string{"entity/acme", "entity/neighbour"}, 9); err != nil {
		t.Fatalf("spread: %v", err)
	}
	if err := repo.BumpCitation(ctx, scope, []types.MemoryDocAffinity{
		{KnowledgeID: "doc-a", KnowledgeBaseID: "kb-1"},
		{KnowledgeID: "doc-z", KnowledgeBaseID: "kb-2"},
	}); err != nil {
		t.Fatalf("citation: %v", err)
	}
	if err := repo.RecordAnswerLike(ctx, scope, &types.MemoryAnswerLike{
		MessageID: "msg-1",
		Allocations: types.LikeAllocations{
			{KnowledgeID: "doc-a", KnowledgeBaseID: "kb-1", CreditedWeight: 0.75},
		},
	}); err != nil {
		t.Fatalf("like: %v", err)
	}

	narrow, err := repo.LoadNodeLedger(ctx, scope, "kb-1", "entity/acme", []string{"doc-a"}, cutoff)
	if err != nil {
		t.Fatalf("load node ledger: %v", err)
	}

	// 浏览行：窄查询只能拿到这一个 slug 的。
	views, err := repo.ListPageViews(ctx, scope, "kb-1")
	if err != nil {
		t.Fatalf("list page views: %v", err)
	}
	if narrow.View == nil {
		t.Fatalf("窄查询应返回本节点的浏览行")
	}
	if narrow.View.Slug != "entity/acme" {
		t.Errorf("浏览行不应越界到其它 slug，got %q", narrow.View.Slug)
	}
	var wantView *types.MemoryPageView
	for _, v := range views {
		if v.Slug == "entity/acme" {
			wantView = v
		}
	}
	if wantView == nil ||
		narrow.View.ViewCount != wantView.ViewCount ||
		narrow.View.TotalDuration != wantView.TotalDuration ||
		!narrow.View.LastViewAt.Equal(wantView.LastViewAt) {
		t.Errorf("浏览行与全量读不一致：narrow=%+v want=%+v", narrow.View, wantView)
	}

	// 日桶：窄查询的结果必须等于全量读里属于本 slug 的那部分（含折叠行）。
	recent, cold, err := repo.ListDailyViews(ctx, scope, "kb-1", cutoff)
	if err != nil {
		t.Fatalf("list daily views: %v", err)
	}
	wantViewBuckets := map[string]types.MasteryDailyBucket{}
	for _, b := range append(append([]types.MasteryDailyBucket{}, recent...), cold...) {
		if b.Slug == "entity/acme" {
			wantViewBuckets[b.EventDate] = b
		}
	}
	if !equalBucketIndex(bucketIndex(narrow.ViewBuckets), wantViewBuckets) {
		t.Errorf("浏览日桶与全量读不一致：narrow=%v want=%v",
			bucketIndex(narrow.ViewBuckets), wantViewBuckets)
	}

	// 预热日桶：同上，且必须排除另一个节点自己收到的那一份。
	recentSpread, coldSpread, err := repo.ListDailySpread(ctx, scope, "kb-1", cutoff)
	if err != nil {
		t.Fatalf("list daily spread: %v", err)
	}
	wantSpreadBuckets := map[string]types.MasteryDailyBucket{}
	for _, b := range append(append([]types.MasteryDailyBucket{}, recentSpread...), coldSpread...) {
		if b.Slug == "entity/acme" {
			wantSpreadBuckets[b.EventDate] = b
		}
	}
	if len(wantSpreadBuckets) == 0 {
		t.Fatalf("用例应至少为本节点产生一条预热桶")
	}
	if !equalBucketIndex(bucketIndex(narrow.SpreadBuckets), wantSpreadBuckets) {
		t.Errorf("预热日桶与全量读不一致：narrow=%v want=%v",
			bucketIndex(narrow.SpreadBuckets), wantSpreadBuckets)
	}

	// 引用行按来源文档收窄：只带 doc-a，不能把另一个知识库的 doc-z 也读进来。
	citations, err := repo.ListCitations(ctx, scope, "kb-1")
	if err != nil {
		t.Fatalf("list citations: %v", err)
	}
	wantCitations := 0
	for _, c := range citations {
		if c.KnowledgeID == "doc-a" {
			wantCitations++
		}
	}
	if wantCitations == 0 {
		t.Fatalf("用例应至少为本节点产生一条引用行")
	}
	if len(narrow.Citations) != wantCitations {
		t.Errorf("引用行数不一致：narrow=%d want=%d", len(narrow.Citations), wantCitations)
	}
	for _, c := range narrow.Citations {
		if c.KnowledgeID != "doc-a" {
			t.Errorf("引用行不应包含来源之外的文档，got %q", c.KnowledgeID)
		}
	}

	// 从未浏览过的页面：没有浏览行，日桶为空，而不是报错。
	fresh, err := repo.LoadNodeLedger(ctx, scope, "kb-1", "entity/never", nil, cutoff)
	if err != nil {
		t.Fatalf("load untouched node: %v", err)
	}
	if fresh.View != nil || len(fresh.ViewBuckets) != 0 || len(fresh.SpreadBuckets) != 0 {
		t.Errorf("未浏览过的节点不应带回任何证据：%+v", fresh)
	}
}

func TestBumpCitationEventIsIdempotentAcrossRetries(t *testing.T) {
	db, repo := newMasteryDedupDB(t, "mastery-citation-idempotency")
	ctx := context.Background()
	scope := interfaces.MemoryScope{TenantID: 7, SubjectID: "web_user:alice"}
	refs := []types.MemoryDocAffinity{{KnowledgeID: "doc-a", KnowledgeBaseID: "kb-1"}, {KnowledgeID: "doc-b", KnowledgeBaseID: "kb-1"}}

	for i := 0; i < 2; i++ {
		if err := repo.BumpCitationEvent(ctx, scope, "assistant-message-1", refs); err != nil {
			t.Fatalf("citation delivery #%d: %v", i+1, err)
		}
	}

	var rows []types.MemoryCitation
	if err := db.Where("tenant_id = ? AND subject_id = ?", scope.TenantID, scope.SubjectID).Find(&rows).Error; err != nil {
		t.Fatalf("load citation aggregates: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected two citation aggregates, got %d", len(rows))
	}
	for _, row := range rows {
		if row.CiteCount != 1 {
			t.Errorf("retry must not increment %s twice, got cite_count=%d", row.KnowledgeID, row.CiteCount)
		}
	}
	var events []types.MemoryCitationEvent
	if err := db.Where("tenant_id = ? AND subject_id = ? AND message_id = ?", scope.TenantID, scope.SubjectID, "assistant-message-1").Find(&events).Error; err != nil {
		t.Fatalf("load citation events: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected two immutable events, got %d", len(events))
	}
}
