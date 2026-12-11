package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiSynonymIngestConvergesAndKeepsEvidence(t *testing.T) {
	groups := []types.WikiSynonymGroup{{Canonical: "雷霆之刃", Aliases: []string{"雷刃"}}}
	config := &types.WikiConfig{Synonyms: &groups}
	batch := &WikiBatchContext{synonymTitles: config.WikiSynonymTitles()}
	initial := []extractedItem{{Name: "雷霆之刃", Slug: "entity/thunder"}}
	late := []newSlugFromCitation{{
		Type: "entity", Name: "雷刃", Slug: "entity/old-thunder", SourceChunks: []string{"chunk-2"},
	}}
	items, _, _ := mergeCitationsIntoItems(initial, nil,
		map[string][]string{"entity/thunder": {"chunk-1"}}, late)
	names := applyWikiSynonymTitles(items, batch.synonymTitles)
	ingest := &wikiIngestService{}
	items = ingest.stabilizeExtractedIdentities(context.Background(), "kb", types.WikiPageTypeEntity,
		items, nil, nil, batch)
	require.Len(t, items, 1)
	require.Equal(t, "雷霆之刃", items[0].Name)
	require.ElementsMatch(t, []string{"chunk-1", "chunk-2"}, items[0].SourceChunks)
	require.Equal(t, "See [[entity/thunder|雷刃]] and [[entity/unrelated]].",
		remapWikiSynonymLinks("See [[entity/old-thunder|雷刃]] and [[entity/unrelated]].", names, nil, items, nil))
}

func TestWikiSynonymSettingsPreserveAndClear(t *testing.T) {
	groups := []types.WikiSynonymGroup{{Canonical: " New Name ", Aliases: []string{"Old Name"}}}
	current := &types.WikiConfig{Synonyms: &groups}
	require.NoError(t, applyWikiSynonyms(current, nil))
	omitted := &types.WikiConfig{}
	require.NoError(t, applyWikiSynonyms(omitted, current))
	require.Equal(t, "New Name", omitted.WikiSynonymTitles()["old name"])
	empty := []types.WikiSynonymGroup{}
	cleared := &types.WikiConfig{Synonyms: &empty}
	require.NoError(t, applyWikiSynonyms(cleared, current))
	require.Empty(t, cleared.WikiSynonymTitles())

	conflicting := []types.WikiSynonymGroup{
		{Canonical: "New Name", Aliases: []string{"Old Name"}},
		{Canonical: "Another Name", Aliases: []string{" old name "}},
	}
	require.ErrorContains(t, applyWikiSynonyms(&types.WikiConfig{Synonyms: &conflicting}, current), "already used")
}
