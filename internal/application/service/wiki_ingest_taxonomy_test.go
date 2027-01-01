package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestPlanBatchTaxonomyUsesOnlyConfiguredFolders(t *testing.T) {
	service := &wikiIngestService{}
	kb := &types.KnowledgeBase{WikiConfig: &types.WikiConfig{
		Taxonomy: &types.WikiTaxonomyConfig{
			Categories: []types.WikiTaxonomyCategory{{Name: "升级 (OS)", Description: "Operating system lifecycle"}},
			Fallback:   "未分类",
		},
	}}
	updates := map[string][]SlugUpdate{
		"entity/accepted":  {{Type: types.WikiPageTypeEntity}},
		"concept/invented": {{Type: types.WikiPageTypeConcept}},
		"concept/nested":   {{Type: types.WikiPageTypeConcept}},
		"concept/missing":  {{Type: types.WikiPageTypeConcept}},
		"summary/example":  {{Type: "summary"}},
	}
	model := &templateCaptureChatModel{response: `{"assignments":[
		{"slug":"entity/accepted","path":["升级 (OS)"]},
		{"slug":"concept/invented","path":["Invented"]},
		{"slug":"concept/nested","path":["升级 (OS)","Invented"]},
		{"slug":"concept/unrequested","path":["升级 (OS)"]}
	]}`}
	got := service.planBatchTaxonomy(t.Context(), model, kb, updates, "English")
	require.Equal(t, map[string][]string{
		"entity/accepted":  {"升级 (OS)"},
		"concept/invented": {"未分类"},
		"concept/nested":   {"未分类"},
		"concept/missing":  {"未分类"},
	}, got)
	require.Contains(t, model.prompt, "Operating system lifecycle")
	require.NotContains(t, model.prompt, "summary/example")
	require.Equal(t, "wiki_taxonomy_plan", model.purpose)

	// An unavailable planner must not commit a permanent fallback placement.
	got = service.planBatchTaxonomy(t.Context(), &scriptedTemplateChatModel{}, kb, updates, "English")
	require.Empty(t, got)
	freezeCustomTaxonomy(updates, service.resolvePlannedFolders(t.Context(), kb, got))
	require.Empty(t, *updates["entity/accepted"][0].CustomFolderID)

	model.response = "invalid JSON"
	require.Empty(t, service.planBatchTaxonomy(t.Context(), model, kb, updates, "English"))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	unused := &scriptedTemplateChatModel{}
	require.Empty(t, service.planBatchTaxonomy(ctx, unused, kb, updates, "English"))
	require.Empty(t, unused.calls)
}

func TestReduceCustomTaxonomyPlacesNewPagesAndKeepsExistingPlacement(t *testing.T) {
	service, store, model := newWikiPageRetryReducer(t)
	ctx := t.Context()
	kb := &types.KnowledgeBase{ID: "kb-row-guard", TenantID: 1}
	batch := service.newWikiBatchContext(kb.ID, nil)
	batch.PlannedFolderID = service.resolvePlannedFolders(ctx, kb, map[string][]string{
		"entity/alpha": {"升级 (OS)"},
		"entity/beta":  {"升级 (OS)"},
	})
	require.NotEmpty(t, batch.PlannedFolderID["entity/beta"])

	alpha := wikiPageRetryUpdates()
	beta := append([]SlugUpdate(nil), alpha...)
	beta[0].Slug = "entity/beta"
	beta[0].Item.Name = "Beta"
	freezeCustomTaxonomy(map[string][]SlugUpdate{"entity/alpha": alpha, "entity/beta": beta}, batch.PlannedFolderID)
	_, _, _, _, err := service.reduceSlugUpdates(ctx, model, kb.ID, "entity/alpha", alpha, kb.TenantID, batch, nil)
	require.NoError(t, err)
	_, _, _, _, err = service.reduceSlugUpdates(ctx, model, kb.ID, "entity/beta", beta, kb.TenantID, batch, nil)
	require.NoError(t, err)

	existing, err := store.GetPageBySlug(ctx, kb.ID, "entity/alpha")
	require.NoError(t, err)
	require.Empty(t, existing.FolderID)
	created, err := store.GetPageBySlug(ctx, kb.ID, "entity/beta")
	require.NoError(t, err)
	require.Equal(t, batch.PlannedFolderID["entity/beta"], created.FolderID)
	require.Equal(t, types.StringArray{"升级 (OS)"}, created.CategoryPath)
}

func TestWikiCustomTaxonomySourceSections(t *testing.T) {
	t.Setenv("WEKNORA_WIKI_HUB_MAX_SOURCES", "1")
	svc, db, _, _, _ := newMeteredWikiBatch(t, nil)
	kb := svc.kbService.(*wikiLookupKBService).kb
	kb.WikiConfig.Taxonomy = &types.WikiTaxonomyConfig{
		Categories: []types.WikiTaxonomyCategory{{Name: "升级"}, {Name: "未分类"}},
		Fallback:   "未分类",
	}
	// Leave Alpha at the root and let the batch create Beta from scratch.
	require.NoError(t, db.Unscoped().Where("slug = ?", "entity/beta").Delete(&types.WikiPage{}).Error)
	task := seedWikiLookupTask(t, svc, db, kb.ID, "k-1")
	require.NoError(t, svc.ProcessWikiIngest(t.Context(), task))
	alpha, err := svc.wikiService.GetPageBySlug(t.Context(), kb.ID, "entity/alpha")
	require.NoError(t, err)
	require.Empty(t, alpha.FolderID)
	beta, err := svc.wikiService.GetPageBySlug(t.Context(), kb.ID, "entity/beta")
	require.NoError(t, err)
	require.Len(t, beta.Contributions, 1)
	require.NotEmpty(t, beta.FolderID)
	require.Equal(t, types.StringArray{"未分类"}, beta.CategoryPath)
}

func TestFormatExistingTaxonomyForPrompt(t *testing.T) {
	got := formatExistingTaxonomyForPrompt([][]string{
		{"春节", "传统习俗"},
		{"春节", "文化习俗", "节日习俗"},
		{"春节习俗"},
		{"产品定位"},
	})
	want := "产品定位\n" +
		"春节\n" +
		"  传统习俗\n" +
		"  文化习俗\n" +
		"    节日习俗\n" +
		"春节习俗"
	if got != want {
		t.Fatalf("formatExistingTaxonomyForPrompt():\n%q\nwant:\n%q", got, want)
	}
}

func TestFormatExistingTaxonomyForPromptEmpty(t *testing.T) {
	if got := formatExistingTaxonomyForPrompt(nil); got != "" {
		t.Fatalf("formatExistingTaxonomyForPrompt(nil) = %q, want empty", got)
	}
}

func TestParseTaxonomyAssignments(t *testing.T) {
	raw := "```json\n{\"assignments\":[" +
		"{\"slug\":\"entity/zhang-san\",\"path\":[\"人物\"]}," +
		"{\"slug\":\"concept/spring\",\"path\":[\"节日\",\"传统节日\"]}," +
		"{\"slug\":\"  \",\"path\":[\"X\"]}," +
		"{\"slug\":\"entity/unclassified\",\"path\":[]}" +
		"]}\n```"

	got := parseTaxonomyAssignments(raw)
	if len(got) != 3 {
		t.Fatalf("parseTaxonomyAssignments() returned %d entries, want 3 (blank slug dropped): %v", len(got), got)
	}
	if strings.Join(got["entity/zhang-san"], "/") != "人物" {
		t.Fatalf("zhang-san path = %v, want [人物]", got["entity/zhang-san"])
	}
	if strings.Join(got["concept/spring"], "/") != "节日/传统节日" {
		t.Fatalf("spring path = %v, want [节日 传统节日]", got["concept/spring"])
	}
	if p, ok := got["entity/unclassified"]; !ok || len(p) != 0 {
		t.Fatalf("unclassified path = %v (ok=%v), want empty slice present", p, ok)
	}
}

func TestParseTaxonomyAssignmentsMalformed(t *testing.T) {
	if got := parseTaxonomyAssignments("not json at all"); got != nil {
		t.Fatalf("parseTaxonomyAssignments(garbage) = %v, want nil", got)
	}
}

func TestCosineSimilarity(t *testing.T) {
	if got := cosineSimilarity([]float32{1, 0}, []float32{1, 0}); got < 0.999 {
		t.Fatalf("identical vectors sim = %v, want ~1", got)
	}
	if got := cosineSimilarity([]float32{1, 0}, []float32{0, 1}); got != 0 {
		t.Fatalf("orthogonal vectors sim = %v, want 0", got)
	}
	if got := cosineSimilarity([]float32{1, 0}, nil); got != 0 {
		t.Fatalf("mismatched length sim = %v, want 0", got)
	}
	if got := cosineSimilarity([]float32{0, 0}, []float32{1, 1}); got != 0 {
		t.Fatalf("zero-norm sim = %v, want 0", got)
	}
}

func TestSelectFoldersByVectors(t *testing.T) {
	deeper := [][]string{
		{"AI", "厂商"}, // 0
		{"AI", "模型"}, // 1
		{"地理", "城市"}, // 2
	}
	folderVecs := [][]float32{
		{1, 0, 0},
		{0.9, 0.1, 0},
		{0, 0, 1},
	}
	// Item closest to folder 0 (and 1 as runner-up); far from 2.
	itemVecs := [][]float32{{1, 0, 0}}

	got := selectFoldersByVectors(deeper, folderVecs, itemVecs, 2)
	if len(got) != 2 {
		t.Fatalf("selectFoldersByVectors() returned %d folders, want 2: %v", len(got), got)
	}
	// Input order preserved: folders 0 and 1, not the orthogonal 2.
	if strings.Join(got[0], "/") != "AI/厂商" || strings.Join(got[1], "/") != "AI/模型" {
		t.Fatalf("selectFoldersByVectors() = %v, want [[AI 厂商] [AI 模型]]", got)
	}
}

func TestSelectFoldersByVectorsGuards(t *testing.T) {
	if got := selectFoldersByVectors([][]string{{"a"}}, [][]float32{{1}, {2}}, [][]float32{{1}}, 1); got != nil {
		t.Fatalf("mismatched lengths should return nil, got %v", got)
	}
	if got := selectFoldersByVectors([][]string{{"a"}}, [][]float32{{1}}, nil, 1); got != nil {
		t.Fatalf("no items should return nil, got %v", got)
	}
}

func TestCollectTaxonomyItems(t *testing.T) {
	slugUpdates := map[string][]SlugUpdate{
		"entity/b": {{Type: types.WikiPageTypeEntity, Item: extractedItem{Name: "B", Description: "about B"}}},
		"entity/a": {{Type: types.WikiPageTypeConcept, Item: extractedItem{Name: "A"}}},
		"sum/x":    {{Type: "summary"}},
		"ret/y":    {{Type: "retract"}},
	}
	items := collectTaxonomyItems(slugUpdates)
	if len(items) != 2 {
		t.Fatalf("collectTaxonomyItems() = %d items, want 2 (summary/retract skipped): %+v", len(items), items)
	}
	// Deterministic slug order so chunk boundaries are stable.
	if items[0].slug != "entity/a" || items[1].slug != "entity/b" {
		t.Fatalf("collectTaxonomyItems() order = [%s, %s], want [entity/a, entity/b]", items[0].slug, items[1].slug)
	}
	if items[1].about != "about B" {
		t.Fatalf("items[1].about = %q, want %q", items[1].about, "about B")
	}
}
