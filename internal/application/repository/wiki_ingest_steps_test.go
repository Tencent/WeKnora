package repository

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiMapStepsAndContributionsMigrations(t *testing.T) {
	forWikiProgressDialects(t, func(t *testing.T, db *gorm.DB) {
		ctx := t.Context()
		repo := wikiProgressRepo(t, db)
		name, steps, sections := "sqlite", "000060_wiki_ingest_map_steps", "000061_wiki_page_contributions"
		if db.Name() == "postgres" {
			name, steps, sections = "versioned", "000146_wiki_ingest_map_steps", "000147_wiki_page_contributions"
		}
		run := func(file, direction string) {
			raw, err := os.ReadFile(filepath.Join("..", "..", "..", "migrations", name, file+"."+direction+".sql"))
			require.NoError(t, err)
			require.NoError(t, db.Exec(string(raw)).Error)
		}
		run(sections, "down")
		run(steps, "down")
		require.False(t, db.Migrator().HasColumn(&types.WikiPage{}, "contribution_version"))
		run(steps, "up")
		run(sections, "up")

		claim := seedWikiProgressClaim(t, db, "doc")
		hash := strings.Repeat("ab", 32)
		require.NoError(t, repo.SaveWikiMapStep(ctx, claim, hash, []byte("第一段 🗂️")))
		require.NoError(t, repo.SaveWikiMapStep(ctx, claim, hash, []byte("duplicate")))
		rows, err := repo.LoadWikiMapSteps(ctx, claim)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, "第一段 🗂️", string(rows[0].Payload))
		for _, modify := range []func(*types.WikiProgressClaim){
			func(c *types.WikiProgressClaim) { c.Epoch++ },
			func(c *types.WikiProgressClaim) { c.TenantID++ },
			func(c *types.WikiProgressClaim) { c.KnowledgeID = "other" },
			func(c *types.WikiProgressClaim) { c.SourceAttempt = types.WikiSourceAttemptUnbound },
			func(c *types.WikiProgressClaim) { c.Op = "retract" },
		} {
			stale := claim
			modify(&stale)
			require.Error(t, repo.SaveWikiMapStep(ctx, stale, hash, []byte("overwrite")))
			denied, err := repo.LoadWikiMapSteps(ctx, stale)
			require.Error(t, err)
			require.Empty(t, denied)
		}

		page := wikiProgressPage("entity/x")
		saveWikiProgressPlan(t, db, claim, page.Slug)
		commit := wikiProgressCommit(claim, page.Slug)
		commit.Contributions = []types.WikiPageContribution{{KnowledgeID: "other", Content: "wrong-owner"}}
		pages := NewWikiPageRepository(db)
		require.ErrorIs(t, pages.Create(types.WithWikiPageProgressCommit(ctx, &commit), page),
			types.ErrWikiProgressClaimLost)
		commit.Contributions[0] = types.WikiPageContribution{
			KnowledgeID: "doc", Content: "强度", ChunkRefs: types.StringArray{"c1"},
		}
		page.SourceRefs = types.StringArray{"doc"}
		// Force the contribution insert to fail after the page has been inserted.
		if db.Name() == "sqlite" {
			require.NoError(t, db.Exec("CREATE TRIGGER block_section BEFORE INSERT ON wiki_page_contributions "+
				"BEGIN SELECT RAISE(ABORT, 'blocked'); END").Error)
		} else {
			require.NoError(t, db.Exec(
				"ALTER TABLE wiki_page_contributions ADD CONSTRAINT block_section CHECK (false)").Error)
		}
		require.Error(t, pages.Create(types.WithWikiPageProgressCommit(ctx, &commit), page))
		receipt, err := repo.LoadWikiPageReceipt(ctx, claim, page.Slug)
		require.NoError(t, err)
		require.False(t, receipt.Applied)
		require.Zero(t, page.ContributionVersion)
		_, err = pages.GetBySlug(ctx, "kb", page.Slug)
		require.ErrorIs(t, err, ErrWikiPageNotFound)
		if db.Name() == "sqlite" {
			require.NoError(t, db.Exec("DROP TRIGGER block_section").Error)
		} else {
			require.NoError(t, db.Exec("ALTER TABLE wiki_page_contributions DROP CONSTRAINT block_section").Error)
		}
		require.NoError(t, db.Exec("UPDATE knowledges SET title = '', file_name = ? WHERE id = ?",
			"中文来源文档.pdf", "doc").Error)
		require.NoError(t, pages.Create(types.WithWikiPageProgressCommit(ctx, &commit), page))
		saved, err := pages.ListPageContributions(ctx, page)
		require.NoError(t, err)
		require.Len(t, saved, 1)
		require.Equal(t, "强度", saved[0].Content)
		require.Equal(t, "中文来源文档.pdf", saved[0].Title)
		require.NoError(t, db.Exec("UPDATE knowledges SET title = ? WHERE id = ?", "中文来源标题", "doc").Error)
		saved, err = pages.ListPageContributions(ctx, page)
		require.NoError(t, err)
		require.Len(t, saved, 1)
		require.Equal(t, "中文来源标题", saved[0].Title)
		require.NoError(t, db.Exec("DELETE FROM task_pending_ops WHERE id=?", claim.PendingOpID).Error)
		source, err := pages.GetBySlug(ctx, "kb", page.Slug)
		require.NoError(t, err)
		renamed := *source
		renamed.ID = "new-id"
		renamed.Slug = "entity/renamed"
		sourceCtx := types.WithWikiPageWriteSnapshot(ctx, source)
		require.NoError(t, pages.Create(sourceCtx, &renamed))
		require.NoError(t, pages.Delete(sourceCtx, "kb", page.Slug))
		saved, err = pages.ListPageContributions(ctx, &renamed)
		require.NoError(t, err)
		require.Len(t, saved, 1)
		require.Equal(t, "强度", saved[0].Content)
		var left int64
		require.NoError(t, db.Model(&types.WikiPageContribution{}).Count(&left).Error)
		require.EqualValues(t, 1, left)
		require.NoError(t, pages.DeleteByKnowledgeBaseID(ctx, 1, "kb"))
		for _, model := range []any{&types.WikiIngestMapStep{}, &types.WikiPageContribution{}} {
			var count int64
			require.NoError(t, db.Model(model).Count(&count).Error)
			require.Zero(t, count)
		}
		run(sections, "down")
		run(steps, "down")
	})
}
