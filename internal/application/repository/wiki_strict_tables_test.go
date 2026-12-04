package repository

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/wiki/tableguard"
	"github.com/stretchr/testify/require"
)

const strictSpec = `| ID | Condition | Value |
| --- | --- | --- |
| A01 | cold | 001.20% |
| A01 | hot | 2026-12-03 |
| B02 | nominal | 10 ms |
| C03 | upper | 2000 |
| D04 | lower | 0001 |
`

func TestWikiStrictTablesNativeWriteAndReview(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			if dialect == "postgres" {
				dsn := os.Getenv("WIKI_STRICT_TABLES_POSTGRES_DSN")
				if dsn == "" {
					require.NotEqual(
						t,
						"1",
						os.Getenv("REQUIRE_WIKI_STRICT_POSTGRES"),
						"required strict-table PostgreSQL fixture missing",
					)
					t.Skip("dedicated strict-table PostgreSQL DSN not configured")
				}
				require.True(
					t,
					strings.Contains(dsn, "/weknora_wiki_strict_tables_test?"),
					"dedicated strict-table test database required",
				)
				t.Setenv("SYNC_EXECUTION_POSTGRES_DSN", dsn)
			}
			db := syncdb.Open(t, dialect)
			require.NoError(
				t,
				db.AutoMigrate(
					&types.KnowledgeBase{},
					&types.WikiPage{},
					&types.WikiPageRevision{},
					&types.TaskPendingOp{},
				),
			)
			kb := &types.KnowledgeBase{
				ID:         "strict",
				TenantID:   1,
				Name:       "spec",
				WikiConfig: &types.WikiConfig{TableProtection: "row_identity"},
			}
			require.NoError(t, db.Create(kb).Error)
			repo := NewWikiPageRepository(db)
			ctx := types.WithExecutionTenant(context.Background(), 1)
			page := &types.WikiPage{
				ID:              "page",
				TenantID:        1,
				KnowledgeBaseID: kb.ID,
				Slug:            "spec",
				Title:           "spec",
				Content:         strictSpec,
				SourceRefs:      types.StringArray{"source"},
				Version:         1,
			}
			require.NoError(t, repo.Create(ctx, page))
			original, err := repo.GetByID(ctx, page.ID)
			require.NoError(t, err)
			// The policy is read under the write transaction, not cached with the page.
			require.NoError(
				t,
				db.Model(kb).Update("wiki_config", &types.WikiConfig{TableProtection: "strict_cells"}).Error,
			)
			for name, body := range map[string]string{
				"twenty-percent-loss": strings.Replace(strictSpec, "| D04 | lower | 0001 |\n", "", 1),
				"same-ID-merge":       strings.Replace(strictSpec, "| A01 | hot | 2026-12-03 |\n", "", 1),
				"non-ID-value":        strings.Replace(strictSpec, "001.20%", "1.20%", 1),
			} {
				t.Run(name, func(t *testing.T) {
					candidate := *original
					candidate.Content = body
					rev := &types.WikiPageRevision{
						ID:              name,
						PageID:          page.ID,
						TenantID:        1,
						KnowledgeBaseID: kb.ID,
						Slug:            page.Slug,
						Version:         1,
						Content:         original.Content,
					}
					err := repo.UpdateWithRevision(types.WithWikiShrinkAllowed(ctx), &candidate, rev)
					require.ErrorIs(t, err, tableguard.ErrChanged)
					retained, err := repo.GetByID(ctx, page.ID)
					require.NoError(t, err)
					require.Equal(t, original.Content, retained.Content)
					require.Equal(t, original.Version, retained.Version)
					require.Equal(t, original.SourceRefs, retained.SourceRefs)
					var history int64
					require.NoError(t, db.Model(&types.WikiPageRevision{}).Count(&history).Error)
					require.Zero(t, history)
				})
			}
			changed := *original
			changed.Content = strings.Replace(strictSpec, "001.20%", "002.40%", 1)
			grant := types.WithWikiExactTableEdit(
				ctx,
				kb.ID,
				page.Slug,
				original.Version,
				original.Content,
				changed.Content,
			)
			wrong := changed
			wrong.Content += "\n| E05 | unrequested | 999 |\n"
			require.ErrorIs(
				t,
				repo.Update(grant, &wrong),
				tableguard.ErrChanged,
				"grant cannot cover another body",
			)
			require.NoError(t, repo.Update(grant, &changed))
			again := changed
			again.Content = strictSpec
			require.ErrorIs(
				t,
				repo.Update(grant, &again),
				tableguard.ErrChanged,
				"the old grant cannot authorize another replacement",
			)
			require.NoError(t, WriteWikiProcessingBlock(ctx, repo, 1, kb.ID, "strict_table_review_required"))
			block, err := ReadWikiProcessingBlock(ctx, repo, kb.ID)
			require.NoError(t, err)
			require.NotNil(t, block)
			require.NotEmpty(t, block.ReviewID)
			require.NoError(t, WriteWikiProcessingBlock(ctx, repo, 1, kb.ID, ""))
			require.NoError(t, WriteWikiProcessingBlock(ctx, repo, 1, kb.ID, "source_verification_required"))
			stillBlocked, err := ReadWikiProcessingBlock(ctx, repo, kb.ID)
			require.NoError(t, err)
			require.Equal(t, block.ReviewID, stillBlocked.ReviewID)
			require.Equal(t, "strict_table_review_required", stillBlocked.Reason)

			idle, err := ResolveWikiProcessingBlockIfIdle(ctx, repo, 1, kb.ID)
			require.NoError(t, err)
			require.False(t, idle, "GET must not clear a review")
			require.Error(
				t,
				ResumeStrictWikiTableReview(types.WithExecutionTenant(ctx, 2), repo, kb.ID,
					block.CheckedAt, block.ReviewID),
			)
			require.NoError(t, ResumeStrictWikiTableReview(ctx, repo, kb.ID, block.CheckedAt, block.ReviewID))
			require.ErrorIs(
				t,
				ResumeStrictWikiTableReview(ctx, repo, kb.ID, block.CheckedAt, block.ReviewID),
				ErrWikiPageConflict,
			)
			var audits int64
			require.NoError(
				t,
				db.Model(&types.TaskPendingOp{}).
					Where("scope='wiki_table_review_audit' AND op='resolved'").
					Count(&audits).
					Error,
			)
			require.EqualValues(t, 1, audits)
			var snapshots int64
			require.NoError(t, db.Model(&types.TaskPendingOp{}).
				Where("scope='wiki_table_review_audit' AND op='snapshot'").Count(&snapshots).Error)
			require.EqualValues(t, 1, snapshots, "the exact unresolved payload survives review resolution")
		})
	}
}
