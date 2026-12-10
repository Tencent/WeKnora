package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// 曝光去重按服务器本地日历日判定，与日桶的 event_date 同口径：
// 昨天的展示不算「今天」，今天的展示才算。
func TestListExposedTodayUsesLocalDay(t *testing.T) {
	db, repo := newMasteryDedupDB(t, "mastery-exposure-day")
	ctx := context.Background()
	scope := interfaces.MemoryScope{TenantID: 7, SubjectID: "web_user:alice"}

	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	seed := func(candidate string, shownAt time.Time) {
		t.Helper()
		row := &types.MemoryGuideExposure{
			ID:              "exp-" + candidate,
			TenantID:        scope.TenantID,
			SubjectID:       scope.SubjectID,
			KnowledgeBaseID: "kb-1",
			TriggerSlug:     "entity/hub",
			CandidateSlug:   candidate,
			Strategy:        types.GuideStrategyPPRBoundary,
			Rank:            1,
			ShownAt:         shownAt,
		}
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seed exposure %s: %v", candidate, err)
		}
	}

	// 用「本地零点 ± 1 分钟」构造边界，避免测试在凌晨运行时把 -2h 算到昨天。
	seed("entity/today", dayStart.Add(time.Minute))
	seed("entity/yesterday", dayStart.Add(-time.Minute))

	shown, err := repo.ListExposedToday(ctx, scope, "kb-1", "entity/hub")
	if err != nil {
		t.Fatalf("list today's exposures: %v", err)
	}
	if _, ok := shown["entity/today"]; !ok {
		t.Errorf("当天展示过的候选应判定为已展示")
	}
	if _, ok := shown["entity/yesterday"]; ok {
		t.Errorf("昨天的展示不应算作「今天」")
	}
}

// bucketIndex 把一次日桶读归一成以日期为键的表，让两条读取路径的结果可以比较而
// 不受行顺序影响；折叠行（EventDate 为空）保留为独立键，不去猜它代表哪一天。
