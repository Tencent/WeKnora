package tools

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiHybridPageRanking(t *testing.T) {
	exact := &types.WikiPage{ID: "exact", Title: "Expense reports"}
	both := &types.WikiPage{ID: "both", Title: "Business travel"}
	lexical := &types.WikiPage{ID: "literal", Title: "Expense reports archive"}
	other := &types.WikiPage{ID: "semantic", Title: "Expenses"}
	pages := fuseWikiPages("expense reports", []*types.WikiPage{lexical, exact, both},
		[]*types.WikiPage{other, other, other, both})
	require.Equal(t, []*types.WikiPage{exact, both, lexical, other}, pages)
	other.Aliases = types.StringArray{"Expense Reports"}
	pages = fuseWikiPages("expense reports", nil, []*types.WikiPage{both, other})
	require.Equal(t, []*types.WikiPage{other, both}, pages)
}
