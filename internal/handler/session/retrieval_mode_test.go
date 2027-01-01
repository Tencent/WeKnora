package session

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
)

func quickAnswerAgent() *types.CustomAgent {
	return &types.CustomAgent{
		ID: types.BuiltinQuickAnswerID,
		Config: types.CustomAgentConfig{
			AgentMode: types.AgentModeQuickAnswer,
		},
	}
}

func agentModeAgent() *types.CustomAgent {
	return &types.CustomAgent{
		ID: types.BuiltinSmartReasoningID,
		Config: types.CustomAgentConfig{
			AgentMode: types.AgentModeSmartReasoning,
			AllowedTools: []string{
				tools.ToolWikiSearch, tools.ToolWikiReadPage, tools.ToolQueryKnowledgeGraph, tools.ToolSearchKnowledge,
			},
			MCPSelectionMode:    "selected",
			MCPServices:         []string{"mcp-1"},
			SkillsSelectionMode: "selected",
			SelectedSkills:      []string{"skill-1"},
			WebSearchEnabled:    true,
		},
	}
}

func TestApplyRetrievalModeEmptyIsNoop(t *testing.T) {
	agent := agentModeAgent()
	req := &CreateKnowledgeQARequest{WebSearchEnabled: true}
	got, err := applyRetrievalMode("", agent, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != agent {
		t.Fatal("empty mode must return the same agent pointer")
	}
	if !req.WebSearchEnabled {
		t.Fatal("empty mode must not touch the request")
	}
}

func TestApplyRetrievalModeQuickModesRejectAgentMode(t *testing.T) {
	for _, mode := range []types.RetrievalMode{
		types.RetrievalModeVector, types.RetrievalModeKeyword,
		types.RetrievalModeHybrid, types.RetrievalModeMultimodal,
	} {
		if _, err := applyRetrievalMode(mode, agentModeAgent(), &CreateKnowledgeQARequest{}); err == nil {
			t.Fatalf("mode %s with agent-mode agent should error", mode)
		}
	}
}

func TestApplyRetrievalModeQuickModesForceOffSwitches(t *testing.T) {
	for _, mode := range []types.RetrievalMode{
		types.RetrievalModeVector, types.RetrievalModeKeyword,
		types.RetrievalModeHybrid, types.RetrievalModeMultimodal,
	} {
		req := &CreateKnowledgeQARequest{WebSearchEnabled: true, LocalBrowserEnabled: true}
		got, err := applyRetrievalMode(mode, quickAnswerAgent(), req)
		if err != nil {
			t.Fatalf("mode %s unexpected error: %v", mode, err)
		}
		if got == nil {
			t.Fatalf("mode %s returned nil agent", mode)
		}
		if req.WebSearchEnabled || req.LocalBrowserEnabled {
			t.Fatalf("mode %s must force web search and local browser off", mode)
		}
	}
}

func TestApplyRetrievalModeAgentModesRejectQuickAnswer(t *testing.T) {
	for _, mode := range []types.RetrievalMode{types.RetrievalModeWiki, types.RetrievalModeGraph} {
		if _, err := applyRetrievalMode(mode, quickAnswerAgent(), &CreateKnowledgeQARequest{}); err == nil {
			t.Fatalf("mode %s with quick-answer agent should error", mode)
		}
		if _, err := applyRetrievalMode(mode, nil, &CreateKnowledgeQARequest{}); err == nil {
			t.Fatalf("mode %s with nil agent should error", mode)
		}
	}
}

func TestApplyRetrievalModeWikiClone(t *testing.T) {
	agent := agentModeAgent()
	originalTools := append([]string(nil), agent.Config.AllowedTools...)
	req := &CreateKnowledgeQARequest{
		WebSearchEnabled:    true,
		LocalBrowserEnabled: true,
		MCPServiceIDs:       []string{"mcp-req"},
		SkillNames:          []string{"skill-req"},
	}
	clone, err := applyRetrievalMode(types.RetrievalModeWiki, agent, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if clone == agent {
		t.Fatal("wiki mode must return a clone, not the resolved agent")
	}
	want := []string{tools.ToolWikiSearch, tools.ToolWikiReadPage}
	if len(clone.Config.AllowedTools) != len(want) {
		t.Fatalf("clone tools = %v, want %v", clone.Config.AllowedTools, want)
	}
	for i := range want {
		if clone.Config.AllowedTools[i] != want[i] {
			t.Fatalf("clone tools = %v, want %v", clone.Config.AllowedTools, want)
		}
	}
	if len(agent.Config.AllowedTools) != len(originalTools) {
		t.Fatalf("resolved agent tools mutated: %v", agent.Config.AllowedTools)
	}
	for i := range originalTools {
		if agent.Config.AllowedTools[i] != originalTools[i] {
			t.Fatalf("resolved agent tools mutated: %v", agent.Config.AllowedTools)
		}
	}
	if clone.Config.MCPSelectionMode != "none" || clone.Config.MCPServices != nil {
		t.Fatalf("clone MCP not cleared: mode=%s services=%v", clone.Config.MCPSelectionMode, clone.Config.MCPServices)
	}
	if clone.Config.SkillsSelectionMode != "none" || clone.Config.SelectedSkills != nil {
		t.Fatalf("clone skills not cleared: mode=%s skills=%v",
			clone.Config.SkillsSelectionMode, clone.Config.SelectedSkills)
	}
	if clone.Config.WebSearchEnabled {
		t.Fatal("clone web search must be off")
	}
	if req.WebSearchEnabled || req.LocalBrowserEnabled {
		t.Fatal("request web search / local browser must be forced off")
	}
	if req.MCPServiceIDs != nil || req.SkillNames != nil {
		t.Fatal("request MCP services and skills must be cleared")
	}
}

func TestApplyRetrievalModeGraphClone(t *testing.T) {
	agent := agentModeAgent()
	clone, err := applyRetrievalMode(types.RetrievalModeGraph, agent, &CreateKnowledgeQARequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{tools.ToolQueryKnowledgeGraph}
	if len(clone.Config.AllowedTools) != 1 || clone.Config.AllowedTools[0] != want[0] {
		t.Fatalf("clone tools = %v, want %v", clone.Config.AllowedTools, want)
	}
}
