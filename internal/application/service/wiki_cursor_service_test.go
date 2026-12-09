package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/stretchr/testify/require"
)

type wikiCursorRoutingObserver struct {
	*repository.PersonalWikiStore
	queries []string
}

func (r *wikiCursorRoutingObserver) WikiCursorSupported() bool { return true }

func (r *wikiCursorRoutingObserver) VerifiedPagesCursor(
	ctx context.Context,
	tenant uint64,
	kb string,
	documents []string,
	_, query string,
	_ int,
	_ string,
) (*repository.WikiCursorWindow, error) {
	r.queries = append(r.queries, kb+":"+query)
	pages, _, err := r.VerifiedSearchPages(ctx, tenant, kb, documents, query)
	return &repository.WikiCursorWindow{Pages: pages, Snapshot: strings.Repeat("a", 64), Scanned: len(pages)}, err
}

func TestWikiInputTraceCursorSearchUsesAdvertisedSingleScopeSelector(t *testing.T) {
	f, store, _, _, _ := wikiReadSessionFixture(t)
	s := publishedServiceM7(t, f)
	observer := &wikiCursorRoutingObserver{PersonalWikiStore: store}
	s.Wiki = observer
	result, err := s.PersonalWikiCursor(
		fixture.Key("A", 1, 1, true),
		"wiki_search",
		"verified",
		"",
		"",
		10,
		0,
		"",
		"public-two",
	)
	require.NoError(t, err)
	require.Len(t, result.Pages, 1)
	require.Equal(t, []string{"public-two:verified"}, observer.queries)
	require.Equal(t, strings.Repeat("a", 64), result.CoverageSnapshot)
	require.Equal(t, "public-two", result.Pages[0].KBID)
}
