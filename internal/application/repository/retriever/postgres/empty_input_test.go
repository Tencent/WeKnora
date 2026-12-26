package postgres

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestKeywordsRetrieveBlankQueryDoesNotQueryDatabase(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name  string
		query string
	}{
		{name: "empty", query: ""},
		{name: "whitespace", query: "   \t\n  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := newKeywordTestRepository(t)
			res, err := repo.KeywordsRetrieve(ctx, types.RetrieveParams{Query: tc.query, TopK: 5})
			require.NoError(t, err)
			require.Nil(t, res)
		})
	}
}
