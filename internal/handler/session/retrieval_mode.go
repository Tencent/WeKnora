package session

import (
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// applyRetrievalMode validates a retrieval-mode pick against the resolved
// agent and rewrites the request so the run exercises exactly that one
// retrieval method. It returns the agent to run with: the resolved agent
// itself for the quick-answer modes, a clone with a restricted toolset for
// the wiki/graph modes. The resolved agent is never mutated.
func applyRetrievalMode(
	mode types.RetrievalMode,
	agent *types.CustomAgent,
	req *CreateKnowledgeQARequest,
) (*types.CustomAgent, error) {
	if mode == "" {
		return agent, nil
	}

	if mode.RequiresAgentMode() {
		if agent == nil || !agent.IsAgentMode() {
			return nil, errors.NewBadRequestError(
				"retrieval_mode " + string(mode) + " requires an agent with tool calling enabled")
		}
		clone := *agent
		if mode == types.RetrievalModeWiki {
			clone.Config.AllowedTools = []string{tools.ToolWikiSearch, tools.ToolWikiReadPage}
		} else {
			clone.Config.AllowedTools = []string{tools.ToolQueryKnowledgeGraph}
		}
		clone.Config.MCPSelectionMode = "none"
		clone.Config.MCPServices = nil
		clone.Config.SkillsSelectionMode = "none"
		clone.Config.SelectedSkills = nil
		clone.Config.WebSearchEnabled = false
		req.WebSearchEnabled = false
		req.LocalBrowserEnabled = false
		req.MCPServiceIDs = nil
		req.SkillNames = nil
		// @mentioned MCP services and skills would be merged back into the
		// per-request scope downstream, so strip them here as well.
		kept := req.MentionedItems[:0]
		for _, item := range req.MentionedItems {
			if item.Type == "mcp" || item.Type == "skill" {
				continue
			}
			kept = append(kept, item)
		}
		req.MentionedItems = kept
		return &clone, nil
	}

	if agent != nil && agent.IsAgentMode() {
		return nil, errors.NewBadRequestError(
			"retrieval_mode " + string(mode) + " requires a quick-answer agent")
	}
	req.WebSearchEnabled = false
	req.LocalBrowserEnabled = false
	return agent, nil
}
