package service

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiInputTracePostgresCursorCoverageAndSnapshot(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	repo := repository.NewWikiPageRepository(f.DB)
	work, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	trace, _ := repository.StartWikiInputTrace(work, "public-two-doc")
	for i := 0; i < 207; i++ {
		page := &types.WikiPage{
			ID:              fmt.Sprintf("cursor-%03d", i),
			TenantID:        1,
			KnowledgeBaseID: "public-two",
			Slug:            fmt.Sprintf("concept/cursor-%03d", i),
			Title:           "Cursor coverage",
			Content:         "literal needle content",
			Status:          "published",
			PageType:        "concept",
			Version:         1,
			SourceRefs:      types.StringArray{"public-two-doc"},
		}
		require.NoError(t, repo.Create(trace, page))
		if i < 3 {
			require.NoError(t, f.DB.Exec("DELETE FROM wiki_mcp_provenance WHERE page_id=?", page.ID).Error)
		}
	}
	store := &repository.PersonalWikiStore{DB: f.DB}
	scope := strings.Repeat("a", 64)
	cursor := ""
	seen := map[string]bool{}
	snapshot := ""
	calls := 0
	for {
		window, err := store.VerifiedPagesCursor(
			context.Background(),
			1,
			"public-two",
			[]string{"public-two-doc"},
			scope,
			"literal needle",
			17,
			cursor,
		)
		require.NoError(t, err)
		calls++
		require.LessOrEqual(t, calls, 20)
		require.LessOrEqual(t, window.Scanned, 200)
		if snapshot != "" {
			require.Equal(t, snapshot, window.Snapshot)
		}
		snapshot = window.Snapshot
		for _, p := range window.Pages {
			require.False(t, seen[p.ID], "continuations must not repeat pages")
			seen[p.ID] = true
		}
		cursor = window.NextCursor
		if cursor == "" {
			require.Contains(t, window.Reasons, "missing_provenance")
			require.NotContains(t, window.Reasons, "candidate_window_reached")
			break
		}
	}
	require.Len(t, seen, 204, "all verified pages beyond the original 200-row window remain reachable")
	indexSeen := map[string]bool{}
	cursor = ""
	for pass := 0; ; pass++ {
		require.Less(t, pass, 20)
		window, err := store.VerifiedPagesCursor(
			context.Background(),
			1,
			"public-two",
			[]string{"public-two-doc"},
			scope,
			"",
			31,
			cursor,
		)
		require.NoError(t, err)
		for _, p := range window.Pages {
			if strings.HasPrefix(p.ID, "cursor-") {
				require.False(t, indexSeen[p.ID])
				indexSeen[p.ID] = true
			}
		}
		cursor = window.NextCursor
		if cursor == "" {
			break
		}
	}
	require.Len(t, indexSeen, 204, "index compact-proof ordering must not skip its tail")
	first, err := store.VerifiedPagesCursor(
		context.Background(),
		1,
		"public-two",
		[]string{"public-two-doc"},
		scope,
		"literal needle",
		17,
		"",
	)
	require.NoError(t, err)
	_, err = store.VerifiedPagesCursor(
		context.Background(),
		1,
		"public-two",
		[]string{"public-two-doc"},
		scope,
		"other query",
		17,
		first.NextCursor,
	)
	require.ErrorIs(t, err, repository.ErrWikiCursorInvalid)
	_, err = store.VerifiedPagesCursor(
		context.Background(),
		1,
		"different-kb",
		[]string{"public-two-doc"},
		scope,
		"literal needle",
		17,
		first.NextCursor,
	)
	require.ErrorIs(t, err, repository.ErrWikiCursorInvalid)
	var oldHash string
	require.NoError(
		t,
		f.DB.Table("wiki_mcp_provenance").Select("page_sha256").Where("page_id='cursor-200'").Scan(&oldHash).Error,
	)
	require.NoError(
		t,
		f.DB.Exec(
			"UPDATE wiki_mcp_provenance SET page_sha256=? WHERE page_id='cursor-200'",
			strings.Repeat("f", 64),
		).Error,
	)
	_, err = store.VerifiedPagesCursor(
		context.Background(),
		1,
		"public-two",
		[]string{"public-two-doc"},
		scope,
		"literal needle",
		17,
		first.NextCursor,
	)
	require.ErrorIs(
		t,
		err,
		repository.ErrWikiCursorChanged,
		"proof-only mutations must invalidate a cursor even without a Wiki epoch change",
	)
	require.NoError(
		t,
		f.DB.Exec("UPDATE wiki_mcp_provenance SET page_sha256=? WHERE page_id='cursor-200'", oldHash).Error,
	)
	require.NoError(t, f.DB.Exec("UPDATE wiki_pages SET title='changed' WHERE id='cursor-200'").Error)
	_, err = store.VerifiedPagesCursor(
		context.Background(),
		1,
		"public-two",
		[]string{"public-two-doc"},
		scope,
		"literal needle",
		17,
		first.NextCursor,
	)
	require.ErrorIs(t, err, repository.ErrWikiCursorChanged)
}

func TestWikiInputTracePostgresCursorFirstReadSurvivesLiveGeneration(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION", "true")
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION_KBS", "public-two")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	pool, err := f.DB.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(4)
	repo := repository.NewWikiPageRepository(f.DB)
	work, _, err := repository.BeginWikiDocumentRefreshGeneration(context.Background(), repo, "public-two")
	require.NoError(t, err)
	trace, _ := repository.StartWikiInputTrace(work, "public-two-doc")
	for _, id := range []string{"live-a", "live-b"} {
		require.NoError(
			t,
			repo.Create(
				trace,
				&types.WikiPage{
					ID:              id,
					TenantID:        1,
					KnowledgeBaseID: "public-two",
					Slug:            "concept/" + id,
					Title:           id,
					Content:         "live generation facts",
					PageType:        "concept",
					Status:          "published",
					Version:         1,
					SourceRefs:      types.StringArray{"public-two-doc"},
				},
			),
		)
	}
	var changed atomic.Bool
	require.NoError(t, f.DB.Callback().Query().After("gorm:query").Register("cursor_live_writer", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "page_validation_inputs") &&
			changed.CompareAndSwap(false, true) {
			require.NoError(
				t,
				f.DB.Exec("UPDATE wiki_pages SET title='concurrent generated title' WHERE id='live-b'").Error,
			)
		}
	}))
	t.Cleanup(func() { _ = f.DB.Callback().Query().Remove("cursor_live_writer") })
	store := &repository.PersonalWikiStore{DB: f.DB}
	window, err := store.VerifiedPagesCursor(
		context.Background(),
		1,
		"public-two",
		[]string{"public-two-doc"},
		strings.Repeat("a", 64),
		"live generation",
		1,
		"",
	)
	require.NoError(t, err)
	require.True(t, changed.Load())
	require.Len(t, window.Pages, 1)
	require.True(t, window.RestartRequired)
	require.Empty(t, window.NextCursor)
	require.Contains(t, window.Reasons, "coverage_snapshot_changed")
	require.NoError(
		t,
		store.RevalidatePages(context.Background(), 1, "public-two", []string{"public-two-doc"}, window.Pages),
		"returned body still passes fresh output proof",
	)
}
