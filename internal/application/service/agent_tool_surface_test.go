package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type toolSurfaceKBService struct {
	fakeAgentKnowledgeBaseService
}

func (s *toolSurfaceKBService) GetKnowledgeBaseByIDOnly(context.Context, string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

func (s *toolSurfaceKBService) GetKnowledgeBasesByIDsOnly(
	context.Context, []string,
) ([]*types.KnowledgeBase, error) {
	if s.kb == nil {
		return nil, nil
	}
	return []*types.KnowledgeBase{s.kb}, nil
}

func newToolSurfaceService(kb *types.KnowledgeBase) *agentService {
	return &agentService{
		knowledgeBaseService: &toolSurfaceKBService{fakeAgentKnowledgeBaseService{kb: kb}},
		knowledgeService:     &fakeAgentKnowledgeService{},
	}
}

func toolSurfaceConfig(allowed ...string) *types.AgentConfig {
	return &types.AgentConfig{
		KnowledgeBases: []string{"kb"},
		SearchTargets: types.SearchTargets{&types.SearchTarget{
			Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb", TenantID: 7,
		}},
		AllowedTools: allowed,
	}
}

// A stored allowlist that still names the retired retrieval tools registers
// their successors, so agents saved before the consolidation keep working
// without a data migration.
func TestRegisterToolsMapsRetiredRetrievalToolsToSuccessors(t *testing.T) {
	kb := &types.KnowledgeBase{ID: "kb"}
	kb.IndexingStrategy.VectorEnabled = true
	svc := newToolSurfaceService(kb)
	registry := tools.NewToolRegistry()
	cfg := toolSurfaceConfig(
		tools.LegacyToolKnowledgeSearch, tools.LegacyToolGrepChunks,
		tools.LegacyToolListKnowledgeChunks, tools.LegacyToolGetDocumentInfo,
		tools.LegacyToolWikiReadSourceDoc, tools.ToolThinking,
	)
	require.NoError(t, svc.registerTools(t.Context(), registry, cfg, nil, nil, "session", nil))

	names := registry.ListTools()
	require.Contains(t, names, tools.ToolSearchKnowledge)
	require.Contains(t, names, tools.ToolReadDocument)
	require.Contains(t, names, tools.ToolThinking)
	for _, retired := range []string{
		tools.LegacyToolKnowledgeSearch, tools.LegacyToolGrepChunks, tools.LegacyToolListKnowledgeChunks,
		tools.LegacyToolGetDocumentInfo, tools.LegacyToolWikiReadSourceDoc,
	} {
		require.NotContains(t, names, retired)
	}
	require.Equal(t, 1, countName(names, tools.ToolSearchKnowledge), "duplicates collapse to one registration")
	require.Equal(t, 1, countName(names, tools.ToolReadDocument))
}

// The graph tool follows the graph capability of the scope, not the checkbox.
func TestRegisterToolsOffersGraphToolOnlyWithGraphEnabledKB(t *testing.T) {
	plain := &types.KnowledgeBase{ID: "kb"}
	plain.IndexingStrategy.VectorEnabled = true
	registry := tools.NewToolRegistry()
	require.NoError(t, newToolSurfaceService(plain).registerTools(
		t.Context(), registry, toolSurfaceConfig(tools.ToolSearchKnowledge, tools.ToolQueryKnowledgeGraph),
		nil, nil, "s", nil))
	require.Contains(t, registry.ListTools(), tools.ToolSearchKnowledge)
	require.NotContains(t, registry.ListTools(), tools.ToolQueryKnowledgeGraph)

	graph := &types.KnowledgeBase{ID: "kb", ExtractConfig: &types.ExtractConfig{Enabled: true}}
	graph.IndexingStrategy.GraphEnabled = true
	registry = tools.NewToolRegistry()
	require.NoError(t, newToolSurfaceService(graph).registerTools(
		t.Context(), registry, toolSurfaceConfig(tools.ToolSearchKnowledge, tools.ToolQueryKnowledgeGraph),
		nil, nil, "s", nil))
	require.Contains(t, registry.ListTools(), tools.ToolQueryKnowledgeGraph)
	require.NotContains(t, registry.ListTools(), tools.ToolSearchKnowledge)
}

// A single-tool agent that can select a KB should see that tool at runtime.
// Grant Wiki writes here to isolate capabilities from the caller's permissions.
func TestRegisterToolsMatchesKnowledgeBaseSelection(t *testing.T) {
	var names []string
	for _, tool := range tools.BuildAgentToolCatalog().Tools {
		if len(tool.Requirement.AnyOf)+len(tool.Requirement.AllOf) > 0 {
			names = append(names, tool.Name)
		}
	}
	require.Contains(t, names, tools.ToolQueryKnowledgeGraph)
	for _, tc := range []struct {
		name     string
		strategy types.IndexingStrategy
	}{
		{"graph only", types.IndexingStrategy{GraphEnabled: true}},
		{"wiki only", types.IndexingStrategy{WikiEnabled: true}},
		{"vector only", types.IndexingStrategy{VectorEnabled: true}},
		{"keyword only", types.IndexingStrategy{KeywordEnabled: true}},
		{"vector and graph", types.IndexingStrategy{VectorEnabled: true, GraphEnabled: true}},
		{"wiki and graph", types.IndexingStrategy{WikiEnabled: true, GraphEnabled: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kb := &types.KnowledgeBase{
				ID:               "kb",
				IndexingStrategy: tc.strategy,
				ExtractConfig:    &types.ExtractConfig{Enabled: tc.strategy.GraphEnabled},
			}
			svc := newToolSurfaceService(kb)
			svc.chunkService = &chunkService{}
			cfg := toolSurfaceConfig(names...)
			cfg.WritableKBIDs = []string{kb.ID}
			registry := tools.NewToolRegistry()
			require.NoError(t, svc.registerTools(t.Context(), registry, cfg, nil, nil, "s", nil))

			var want []string
			for _, name := range names {
				if tools.KBSatisfiesToolRequirements(kb.Capabilities(), []string{name}) {
					want = append(want, name)
				}
			}
			require.ElementsMatch(t, want, registry.ListTools())
		})
	}
}

func TestRegisterToolsCombinesOnlyResolvedTargets(t *testing.T) {
	graph := &types.KnowledgeBase{ID: "graph", ExtractConfig: &types.ExtractConfig{Enabled: true}}
	graph.IndexingStrategy.GraphEnabled = true
	wiki := &types.KnowledgeBase{ID: "wiki"}
	wiki.IndexingStrategy.WikiEnabled = true
	text := &types.KnowledgeBase{ID: "text"}
	text.IndexingStrategy.KeywordEnabled = true
	svc := &agentService{knowledgeBaseService: &countingAgentKnowledgeBaseService{
		kbs: map[string]*types.KnowledgeBase{graph.ID: graph, wiki.ID: wiki, text.ID: text},
	}}
	cfg := &types.AgentConfig{
		AllowedTools: []string{
			tools.ToolQueryKnowledgeGraph, tools.ToolSearchKnowledge, tools.ToolWikiReadPage,
			tools.ToolWikiWritePage, tools.LegacyToolWikiReadSourceDoc,
		},
		KnowledgeBases: []string{text.ID}, // Included in the prompt snapshot only.
		SearchTargets: types.SearchTargets{
			{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: graph.ID, TagIDs: []string{"研发"}},
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: wiki.ID},
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "missing"},
		},
		WritableKBIDs: []string{graph.ID},
	}
	ids := agentKnowledgeBaseIDsForEngine(cfg)
	snapshot := loadAgentKnowledgeBaseSnapshot(t.Context(), svc.knowledgeBaseService, ids)
	registry := tools.NewToolRegistry()
	require.NoError(t, svc.registerTools(t.Context(), registry, cfg, nil, nil, "s", snapshot))
	require.ElementsMatch(t, []string{
		tools.ToolQueryKnowledgeGraph, tools.ToolWikiReadPage, tools.ToolReadDocument,
	}, registry.ListTools())
}

func TestRegisterToolsReplacesSavedTableTool(t *testing.T) {
	kb := &types.KnowledgeBase{ID: "kb"}
	kb.IndexingStrategy.KeywordEnabled = true
	svc := newToolSurfaceService(kb)
	for _, cfg := range []*types.AgentConfig{
		toolSurfaceConfig("data_analysis"),
		toolSurfaceConfig("query_table"),
		toolSurfaceConfig("data_analysis", "query_table"),
	} {
		registry := tools.NewToolRegistry()
		require.NoError(t, svc.registerTools(t.Context(), registry, cfg, nil, nil, "table", nil))
		require.Equal(t, []string{"query_table"}, registry.ListTools())
		tool, err := registry.GetTool("query_table")
		require.NoError(t, err)
		require.Contains(t, string(tool.Parameters()), `"aggregates"`)
		require.NotContains(t, string(tool.Parameters()), `"sql"`)
	}
}

func TestRegisterToolsWithoutUsableTargets(t *testing.T) {
	kb := &types.KnowledgeBase{ID: "kb"}
	kb.IndexingStrategy.VectorEnabled = true
	kb.IndexingStrategy.WikiEnabled = true
	svc := newToolSurfaceService(kb)
	cfg := &types.AgentConfig{AllowedTools: []string{
		tools.ToolThinking, tools.ToolTodoWrite,
		tools.ToolSearchKnowledge, tools.ToolQueryTable, tools.ToolWikiSearch,
	}}
	registry := tools.NewToolRegistry()
	require.NoError(t, svc.registerTools(t.Context(), registry, cfg, nil, nil, "s", nil))
	require.ElementsMatch(t, []string{tools.ToolThinking}, registry.ListTools())

	// A raw KB ID keeps planning enabled but an empty document target grants
	// no access to that KB's indexes.
	cfg.KnowledgeBases = []string{kb.ID}
	cfg.SearchTargets = types.SearchTargets{{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: kb.ID}}
	registry = tools.NewToolRegistry()
	require.NoError(t, svc.registerTools(t.Context(), registry, cfg, nil, nil, "s", nil))
	require.ElementsMatch(t, []string{tools.ToolThinking, tools.ToolTodoWrite}, registry.ListTools())
}

// Default agents get the consolidated read surface.
func TestRegisterToolsDefaultSurface(t *testing.T) {
	kb := &types.KnowledgeBase{ID: "kb"}
	kb.IndexingStrategy.KeywordEnabled = true
	registry := tools.NewToolRegistry()
	require.NoError(t, newToolSurfaceService(kb).registerTools(
		t.Context(), registry, toolSurfaceConfig(), nil, nil, "s", nil))
	names := registry.ListTools()
	for _, want := range []string{tools.ToolSearchKnowledge, tools.ToolReadDocument, tools.ToolListDocuments} {
		require.Contains(t, names, want)
	}

	registry = tools.NewToolRegistry()
	empty := toolSurfaceConfig()
	empty.AllowedTools = []string{}
	require.NoError(t, newToolSurfaceService(kb).registerTools(t.Context(), registry, empty, nil, nil, "s", nil))
	require.Empty(t, registry.ListTools())
}

func countName(names []string, want string) int {
	n := 0
	for _, name := range names {
		if name == want {
			n++
		}
	}
	return n
}

// A wiki-only knowledge base has no chunk index but still stores chunks, so
// the document readers the wiki agents use to check sources stay available
// while chunk search is dropped.
func TestRegisterToolsKeepsDocumentReadersForWikiOnlyScope(t *testing.T) {
	kb := &types.KnowledgeBase{ID: "kb"}
	kb.IndexingStrategy.WikiEnabled = true
	registry := tools.NewToolRegistry()
	cfg := toolSurfaceConfig(
		tools.ToolWikiSearch, tools.ToolWikiReadPage, tools.ToolReadDocument,
		tools.ToolListDocuments, tools.ToolSearchKnowledge, tools.LegacyToolWikiReadSourceDoc,
	)
	require.NoError(t, newToolSurfaceService(kb).registerTools(t.Context(), registry, cfg, nil, nil, "s", nil))
	names := registry.ListTools()
	for _, want := range []string{
		tools.ToolWikiSearch, tools.ToolWikiReadPage, tools.ToolReadDocument, tools.ToolListDocuments,
	} {
		require.Contains(t, names, want)
	}
	require.NotContains(t, names, tools.ToolSearchKnowledge, "chunk search needs a vector or keyword index")
}

// Search targets only need read access, so wiki mutation tools are registered
// only when a wiki KB in scope is writable for this caller.
func TestRegisterToolsOffersWikiWritesOnlyForWritableKBs(t *testing.T) {
	kb := &types.KnowledgeBase{ID: "kb"}
	kb.IndexingStrategy.WikiEnabled = true
	writeTools := []string{
		tools.ToolWikiWritePage, tools.ToolWikiReplaceText, tools.ToolWikiRenamePage,
		tools.ToolWikiDeletePage, tools.ToolWikiFlagIssue, tools.ToolWikiUpdateIssue,
	}
	allowed := append([]string{tools.ToolWikiReadPage, tools.ToolWikiReadIssue}, writeTools...)

	readOnly := toolSurfaceConfig(allowed...)
	registry := tools.NewToolRegistry()
	require.NoError(t, newToolSurfaceService(kb).registerTools(t.Context(), registry, readOnly, nil, nil, "s", nil))
	names := registry.ListTools()
	require.Contains(t, names, tools.ToolWikiReadPage)
	require.Contains(t, names, tools.ToolWikiReadIssue)
	for _, name := range writeTools {
		require.NotContains(t, names, name)
	}

	writable := toolSurfaceConfig(allowed...)
	writable.WritableKBIDs = []string{"kb"}
	registry = tools.NewToolRegistry()
	require.NoError(t, newToolSurfaceService(kb).registerTools(t.Context(), registry, writable, nil, nil, "s", nil))
	names = registry.ListTools()
	for _, name := range writeTools {
		require.Contains(t, names, name)
	}

	writable.SharedAgentReadOnly = true
	registry = tools.NewToolRegistry()
	require.NoError(t, newToolSurfaceService(kb).registerTools(t.Context(), registry, writable, nil, nil, "s", nil))
	require.ElementsMatch(t, []string{tools.ToolWikiReadPage, tools.ToolWikiReadIssue}, registry.ListTools())
}
