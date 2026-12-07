package handler

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiPageConfiguredSynonyms(t *testing.T) {
	groups := []types.WikiSynonymGroup{
		{Canonical: "Thunder Blade", Aliases: []string{"雷刃", "Storm Blade"}},
	}
	config := &types.WikiConfig{Synonyms: &groups}
	page := &types.WikiPage{
		Title: "Thunder Blade", PageType: types.WikiPageTypeEntity, Aliases: types.StringArray{"Thunder"},
	}
	view := wikiPageWithSynonyms(config, page)
	require.Equal(t, []string{"雷刃", "Storm Blade"}, view.ConfiguredSynonyms)
	require.Equal(t, types.StringArray{"Thunder"}, page.Aliases)

	page.Title = "storm blade"
	require.Equal(t, []string{"Thunder Blade", "雷刃"}, wikiPageWithSynonyms(config, page).ConfiguredSynonyms)

	page.Title = "Other Topic"
	require.Empty(t, wikiPageWithSynonyms(config, page).ConfiguredSynonyms)
}

func TestWikiSynonymsStayInKBDetail(t *testing.T) {
	groups := []types.WikiSynonymGroup{{Canonical: "Thunder", Aliases: []string{"雷刃"}}}
	kb := &types.KnowledgeBase{WikiConfig: &types.WikiConfig{Synonyms: &groups}}
	require.Nil(t, kbListEntry(kb).WikiConfig.Synonyms)
	require.Equal(t, groups, *kb.WikiConfig.Synonyms)
}
