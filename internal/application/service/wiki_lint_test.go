package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// A page whose slug was stored with mixed case (prepareWikiPageForCreate
// does not lowercase it) is still a live target: wikiOutLinks normalizes
// link slugs to lowercase, so lint must compare normalized against
// normalized instead of flagging the link as broken (Tencent/WeKnora#5162).
func TestWikiLintMixedCaseSlugIsNotABrokenLink(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(
		&types.WikiFolder{}, &types.WikiPage{}, &types.WikiPageRevision{}, &types.WikiPageIssue{},
	))
	ctx := context.Background()
	repo := repository.NewWikiPageRepository(db)
	svc := NewWikiPageService(repo, nil, nil, nil, nil, nil)
	const kbID = "kb-lint-mixed-case-slug"
	seedWikiTestKnowledgeBase(t, db, kbID, 1)
	for _, page := range []*types.WikiPage{
		{
			TenantID: 1, KnowledgeBaseID: kbID, Slug: "bingfa-kuorong-tuntu", Title: "并发扩容吞吐",
			PageType: types.WikiPageTypeConcept,
			Content:  "An existing target page with enough explanatory text to avoid an empty-page finding.",
		},
		{
			TenantID: 1, KnowledgeBaseID: kbID, Slug: "summary/main", Title: "Main",
			PageType: types.WikiPageTypeSummary,
			Content: "A sufficiently long explanation of this topic and its references. " +
				"See 并发扩容吞吐 for the scaling story: [[bingfa-kuorong-tuntu]] and more text here to stay long.",
		},
	} {
		_, err := svc.CreatePage(ctx, page)
		require.NoError(t, err)
	}
	// Simulate the legacy row: the slug was stored with mixed case because
	// creation never lowercased it.
	require.NoError(t, db.Model(&types.WikiPage{}).Where("slug = ?", "bingfa-kuorong-tuntu").
		Update("slug", "bingfa-kuorong-tunTu").Error)

	kb := &types.KnowledgeBase{ID: kbID}
	kb.IndexingStrategy.WikiEnabled = true
	lint := NewWikiLintService(svc, markdownLintKBService{kb: kb}, nil)
	report, err := lint.RunLint(ctx, kbID)
	require.NoError(t, err)
	for _, issue := range report.Issues {
		assert.NotEqual(t, LintIssueBrokenLink, issue.Type, "%+v", issue)
		assert.NotEqual(t, LintIssueMissingCrossRef, issue.Type, "%+v", issue)
	}
}
