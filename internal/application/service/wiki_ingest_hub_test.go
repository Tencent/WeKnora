package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Same dimensions and full entry point as the original hub reproduction.
func TestWikiHubBoundsWholeDocumentCost(t *testing.T) {
	for _, tc := range []struct {
		limit string
		size  int
	}{{"0", 147000}, {"65536", 147000}, {"6000", 16000}} {
		t.Run(fmt.Sprintf("%s/%d", tc.limit, tc.size), func(t *testing.T) {
			t.Setenv("WEKNORA_WIKI_REWRITE_MAX_INPUT_BYTES", tc.limit)
			s, db, _, m, _ := newMeteredWikiBatch(t, nil)
			task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
			old := strings.Repeat("abcdefghij", tc.size/10)
			require.NoError(t, db.Model(&types.WikiPage{}).Where("slug=?", "entity/alpha").Update("content", old).Error)
			require.NoError(t, s.ProcessWikiIngest(t.Context(), task))
			var res types.WikiIngestResult
			require.NoError(t, db.First(&res).Error)
			calls := m.count("wiki_page_modify:entity/alpha")
			t.Logf("old=%d bytes, model calls to hub=%d, wiki=%s, pages=%d/%d",
				len(old), calls, res.Status, res.PagesDone, res.PagesTotal)
			require.Equal(t, "completed", res.Status)
			require.Equal(t, 3, res.PagesDone)
			require.Zero(t, calls)
			page, err := s.wikiService.GetPageBySlug(t.Context(), "kb-1", "entity/alpha")
			require.NoError(t, err)
			require.Equal(t, old, page.Content)
			require.Len(t, page.Contributions, 1)
			require.Contains(t, page.Contributions[0].Content, "Alpha facts")
			require.Equal(t, 1, page.Version)
			var count int64
			require.NoError(t, db.Model(&types.WikiPageRevision{}).Where("page_id=?", page.ID).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}

// A realistic provider context error triggers a change of representation,
// while a generic HTTP 400 must remain an actionable model failure.
func TestWikiHubProviderOverflow(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		t.Run(fmt.Sprint(overflow), func(t *testing.T) {
			slug := "entity/alpha"
			f := newRetryProgressFixture(t, wikiIngestProgressDB(t, "sqlite"), map[string][]string{"one": {slug}})
			f.model.before = func(context.Context, string, int) error {
				if overflow {
					return errors.New("HTTP 400: maximum context length is 4096 tokens")
				}
				return errors.New("HTTP 400: invalid model")
			}
			err := f.reduce(t.Context(), slug)
			if overflow {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errWikiModelStopped)
			}
			require.Equal(t, 1, f.model.count(slug))
			require.Equal(t, overflow, f.receipt(t, "one", slug).Applied)
		})
	}
}

func TestWikiHubSourceReplacementAndRetraction(t *testing.T) {
	t.Setenv("WEKNORA_WIKI_HUB_MAX_SOURCES", "2")
	forWikiIngestProgressDBs(t, func(t *testing.T, db *gorm.DB) {
		const slug = "entity/alpha"
		ctx := t.Context()
		f := newRetryProgressFixture(t, db, map[string][]string{"one": {slug}, "two": {slug}})
		for i, u := range f.pending[slug] {
			u.Item.Description = "旧版 " + u.KnowledgeID
			u.SourceChunks = []string{"chunk-" + u.KnowledgeID}
			f.pending[slug][i] = u
		}
		require.NoError(t, f.reduce(ctx, slug))
		require.Zero(t, f.model.count(slug))
		for _, op := range f.ops {
			_, err := f.batch.repo.SettleWikiIngestClaim(ctx, f.batch.claims[op.dbID], true, false)
			require.NoError(t, err)
		}
		read := func() *types.WikiPage {
			p, err := f.svc.wikiService.GetPageBySlug(ctx, wikiIngestProgressTestKB, slug)
			require.NoError(t, err)
			return p
		}
		initial := read()
		require.Len(t, initial.Contributions, 2)
		require.Equal(t, "synthetic document", initial.Contributions[0].Title)
		require.ElementsMatch(t, []string{"chunk-one", "chunk-two"}, initial.ChunkRefs)
		// Newly created hub pages hold a short root heading plus source notes;
		// WikiLint / AutoFix must not flag or archive them as empty_content.
		lintKB := &types.KnowledgeBase{ID: wikiIngestProgressTestKB}
		lintKB.IndexingStrategy.WikiEnabled = true
		lintSvc := NewWikiLintService(f.svc.wikiService, markdownLintKBService{kb: lintKB}, nil)
		report, err := lintSvc.RunLint(ctx, wikiIngestProgressTestKB)
		require.NoError(t, err)
		for _, issue := range report.Issues {
			require.NotEqual(t, LintIssueEmptyContent, issue.Type, "%+v", issue)
		}
		fixed, err := lintSvc.AutoFix(ctx, wikiIngestProgressTestKB)
		require.NoError(t, err)
		require.Zero(t, fixed)
		require.Equal(t, initial.Status, read().Status)
		require.NotEqual(t, types.WikiPageStatusArchived, read().Status)
		initial.Content += "\n\n手工补充 🧪"
		_, err = f.svc.wikiService.UpdatePage(ctx, initial)
		require.NoError(t, err)
		run := func(add bool) {
			svc := newWikiIngestProgressService(t, db)
			enqueueWikiIngestProgressDoc(t, svc, db, "one")
			ops, _, batch := claimWikiIngestProgress(t, svc, 1)
			changes := []SlugUpdate{{Slug: slug, KnowledgeID: "one", Type: "retractStale"}}
			if add {
				u := progressBoundaryEntityUpdate("one", slug)
				u.Item.Description = "仅新版"
				u.SourceRef = types.FormatWikiSourceRef("one", "新标题")
				u.SourceChunks = []string{"replacement"}
				changes = append(changes, u)
			}
			grouped := prepareWikiIngestProgress(t, svc, batch, ops, changes...)
			f.svc, f.batch, f.pending = svc, batch, grouped
			require.NoError(t, f.reduce(ctx, slug))
			_, err := batch.repo.SettleWikiIngestClaim(ctx, batch.claims[ops[0].dbID], true, false)
			require.NoError(t, err)
		}
		stale := read()
		run(true)
		stale.Content = "delayed user edit"
		_, err = f.svc.wikiService.UpdatePage(ctx, stale)
		require.ErrorIs(t, err, apprepo.ErrWikiPageConflict)
		repo := apprepo.NewWikiPageRepository(db)
		require.ErrorIs(t, repo.Update(ctx, stale), apprepo.ErrWikiPageConflict)
		require.ErrorIs(t, repo.UpdateMeta(ctx, stale), apprepo.ErrWikiPageConflict)
		staleCtx := types.WithWikiPageWriteSnapshot(ctx, stale)
		require.ErrorIs(t, repo.Delete(staleCtx, wikiIngestProgressTestKB, slug), apprepo.ErrWikiPageConflict)
		updated := read()
		require.Len(t, updated.Contributions, 2)
		require.Equal(t, initial.Contributions[1], updated.Contributions[1])
		require.Contains(t, updated.Contributions[0].Content, "仅新版")
		require.NotContains(t, updated.Contributions[0].Content, "旧版")
		require.ElementsMatch(t, []string{"replacement", "chunk-two"}, updated.ChunkRefs)
		require.Len(t, updated.SourceRefs, 2)
		run(false)
		final := read()
		require.Len(t, final.Contributions, 1)
		require.Equal(t, initial.Contributions[1], final.Contributions[0])
		require.Equal(t, types.StringArray{"chunk-two"}, final.ChunkRefs)
		require.Equal(t, initial.Content, final.Content)
		require.Equal(t, 2, final.Version)
		require.Equal(t, int64(3), final.ContributionVersion)
		require.Zero(t, f.model.count(slug))
	})
}

func TestWikiSummaryGuardRepairsOnlyFailedPage(t *testing.T) {
	for _, repair := range []bool{true, false} {
		t.Run(fmt.Sprint(repair), func(t *testing.T) {
			s, db, store, m, _ := newMeteredWikiBatch(t, nil)
			task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
			slug := "summary/k-1"
			oldTable := ledger("PMP", "张三", "李四", "王五", "赵六", "钱七")
			old := oldTable + "\n\n关联 [[entity/alpha|Alpha]]"
			_, err := s.wikiService.CreatePage(t.Context(), &types.WikiPage{
				TenantID: 7, KnowledgeBaseID: "kb-1", Slug: slug, Title: "old", PageType: types.WikiPageTypeSummary,
				Content: old, SourceRefs: types.StringArray{"k-1"}, Status: types.WikiPageStatusPublished,
			})
			require.NoError(t, err)
			var repairs atomic.Int32
			base := newWikiPageRetryModel()
			m.respond = func(ctx context.Context, purpose, prompt string, _ int) (string, error) {
				if purpose == "wiki_page_modify" && strings.Contains(prompt, "preserving every existing table row") {
					if !strings.Contains(prompt, oldTable) || !strings.Contains(prompt, "Alpha and Beta") {
						return "", errors.New("missing old table or frozen summary")
					}
					if !strings.Contains(prompt, "- ref-1 (") || !strings.Contains(prompt, "[[ref-1|Alpha]]") {
						return "", errors.New("missing encoded wiki link handle in repair prompt")
					}
					if repairs.Add(1) == 2 || repair {
						return "SUMMARY: 修复\n\n" + oldTable + "\n\n关联 [[ref-1|Alpha]]\n\n新增材料", nil
					}
					return "SUMMARY: 缺失\n\n仍然漏行", nil
				}
				res, err := base.Chat(ctx, []chat.Message{{Content: prompt}}, nil)
				if err != nil {
					return "", err
				}
				return res.Content, nil
			}
			for round := 1; round <= 2; round++ {
				require.NoError(t, s.ProcessWikiIngest(t.Context(), task))
				var res types.WikiIngestResult
				require.NoError(t, db.First(&res).Error)
				p, err := s.wikiService.GetPageBySlug(t.Context(), "kb-1", slug)
				require.NoError(t, err)
				t.Logf("round=%d summary calls=%d repairs=%d wiki=%s pages=%d/%d", round, m.count("wiki_summary"),
					repairs.Load(), res.Status, res.PagesDone, res.PagesTotal)
				require.Equal(t, int32(round), repairs.Load())
				require.Equal(t, 1, m.count("wiki_summary"))
				require.Equal(t, 1, store.count("entity/beta"))
				if !repair && round == 1 {
					require.Equal(t, "partial", res.Status)
					require.Equal(t, old, p.Content)
					retryCostDocument(t, db, "partial")
					continue
				}
				require.Equal(t, "completed", res.Status)
				require.Contains(t, p.Content, strings.TrimSpace(oldTable))
				require.Contains(t, p.Content, "[[entity/alpha|Alpha]]")
				require.Contains(t, p.OutLinks, "entity/alpha")
				require.Contains(t, p.Content, "新增材料")
				break
			}
		})
	}
}
