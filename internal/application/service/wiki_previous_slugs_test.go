package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWikiPreviousSlugsTextStableAcrossInsertionOrder(t *testing.T) {
	slugs := []string{"entity/z", "concept/b", "summary/source", "entity/a", "index"}
	for start := range slugs {
		set := make(map[string]bool)
		for i := range slugs {
			set[slugs[(i+start)%len(slugs)]] = true
		}
		for i := 0; i < 64; i++ {
			require.Equal(t, "- concept/b\n- entity/a\n- entity/z\n", wikiPreviousSlugsText(set))
		}
	}
	require.Equal(t, "(none — this is a new document)", wikiPreviousSlugsText(nil))
	require.Equal(t, "(none — this is a new document)", wikiPreviousSlugsText(map[string]bool{"summary/source": true}))
}
