package repository

import (
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiStatsCountLinksScopesVisibility(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	for _, tc := range []struct {
		slug, kb, status string
		deleted          bool
		links            types.StringArray
	}{
		{"visible", "kb", "published", false, types.StringArray{"a", "b"}},
		{"draft", "kb", "draft", false, types.StringArray{"a"}},
		{"archived", "kb", "archived", false, types.StringArray{"a", "b", "c"}},
		{"deleted", "kb", "published", true, types.StringArray{"a"}},
		{"foreign", "other", "published", false, types.StringArray{"a", "b"}},
	} {
		page := makeWikiPage(tc.kb, tc.slug, "concept", tc.status)
		page.OutLinks = tc.links
		require.NoError(t, db.Create(page).Error)
		if tc.deleted {
			require.NoError(t, db.Delete(page).Error)
		}
	}
	repo := &wikiPageRepository{db: db}
	total, err := repo.CountLinks(t.Context(), "kb")
	require.NoError(t, err)
	require.EqualValues(t, 3, total)
	total, err = repo.CountLinks(t.Context(), "empty")
	require.NoError(t, err)
	require.Zero(t, total)
}

func TestWikiStatsCountLinksRetainsVerifiedReadGuard(t *testing.T) {
	db := setupWikiPagesTestDB(t)
	page := makeWikiPage("kb", "guarded", "concept", "published")
	page.OutLinks = types.StringArray{"target"}
	require.NoError(t, db.Create(page).Error)
	denied := errors.New("source proof no longer valid")
	ctx := types.WithWikiVerifiedPageReadGuard(
		t.Context(),
		"kb",
		[]string{page.ID},
		func(_ *gorm.DB, _, _ string, _ *types.WikiPage) error {
			return denied
		},
	)
	_, err := (&wikiPageRepository{db: db}).CountLinks(ctx, "kb")
	require.ErrorIs(t, err, denied)
}
