package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	documentaclnative "github.com/Tencent/WeKnora/internal/documentacl/native"
	documentaclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	documentaclstore "github.com/Tencent/WeKnora/internal/documentacl/store"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/mcp"
)

const (
	defaultWikiSearchLimit = 10
	maxWikiSearchLimit     = 50
	defaultWikiIndexLimit  = 50
	maxWikiIndexLimit      = 200
)

func wikiSearchTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolWikiSearch,
		mcp.WithDescription("Search the generated wiki pages of the knowledge bases in scope by title, alias and "+
			"content. Returns page slugs that wiki_read_page accepts. Only knowledge bases with a wiki are "+
			"searched."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Search terms or a regular expression "+
			"(case-insensitive POSIX); text that is not a valid regular expression is matched literally")),
		mcp.WithBoolean("regex", mcp.Description("false forces a literal match; true requires a valid regular "+
			"expression; omit for the default behaviour")),
		mcp.WithArray("knowledge_base_ids", mcp.WithStringItems(),
			mcp.Description("Optional knowledge base ids or names to restrict the search")),
		mcp.WithNumber("limit", mcp.Description("Maximum pages to return, default 10, max 50")),
		readOnlyEndpointAnnotations(),
	)
}

func wikiReadPageTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolWikiReadPage,
		mcp.WithDescription("Read one wiki page by slug, including its content and outgoing links."),
		mcp.WithString("slug", mcp.Required(), mcp.Description("Page slug from wiki_search or wiki_index, e.g. "+
			"concept/rag")),
		mcp.WithString("knowledge_base_id", mcp.Description("Knowledge base id or name, required only when the same "+
			"slug exists in several wikis")),
		readOnlyEndpointAnnotations(),
	)
}

func wikiIndexTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolWikiIndex,
		mcp.WithDescription("Browse the table of contents of one knowledge base's wiki: the intro plus pages "+
			"grouped by type (summary, entity, concept, ...)."),
		mcp.WithString("knowledge_base_id", mcp.Required(), mcp.Description("Knowledge base id or exact name")),
		mcp.WithNumber("limit", mcp.Description("Maximum entries per page type, default 50, max 200")),
		readOnlyEndpointAnnotations(),
	)
}

func (s *Server) wikiScopeFromRequest(
	ctx context.Context, ep *types.MCPEndpoint, requested []string,
) ([]*types.KnowledgeBase, error) {
	kbs, err := s.selectKnowledgeBases(ctx, ep, requested)
	if err != nil {
		return nil, err
	}
	kbs = wikiKnowledgeBases(kbs)
	if len(kbs) == 0 {
		return nil, errNoWikiInScope
	}
	if err := checkMCPWikiDerived(ctx, kbs, s.wikiDerivedChecker()); err != nil {
		return nil, err
	}
	return kbs, nil
}

func (s *Server) wikiDerivedChecker() documentaclnative.DerivedChecker {
	if s == nil || s.db == nil || s.kbService == nil {
		return nil
	}
	return documentaclnative.NewDerivedKnowledgeBaseCheck(
		s.kbService,
		documentaclservice.New(documentaclstore.New(s.db), time.Now),
	)
}

func checkMCPWikiDerived(
	ctx context.Context,
	kbs []*types.KnowledgeBase,
	checker documentaclnative.DerivedChecker,
) error {
	if checker == nil || len(kbs) == 0 {
		return documentaclnative.ErrDerivedContentUnavailable
	}
	for _, kb := range kbs {
		if kb == nil || kb.ID == "" {
			return documentaclnative.ErrDerivedContentUnavailable
		}
		allowed, err := checker.CheckDerived(ctx, kb.ID)
		if err != nil || !allowed {
			return documentaclnative.ErrDerivedContentUnavailable
		}
	}
	return nil
}

var errNoWikiInScope = &toolError{"none of the selected knowledge bases has a wiki; call list_knowledge_bases and " +
	"pick one whose capabilities include \"wiki\""}

type toolError struct{ msg string }

func (e *toolError) Error() string { return e.msg }

// withOutputInData keeps the wiki page body available to MCP clients that
// only inspect structuredContent. Other tools retain their existing payload
// shape because this compatibility field is only needed by the wiki tools.
func withOutputInData(res *types.ToolResult) *types.ToolResult {
	if res == nil || !res.Success || res.Output == "" {
		return res
	}
	if res.Data == nil {
		res.Data = map[string]interface{}{}
	}
	if _, exists := res.Data["content"]; !exists {
		res.Data["content"] = res.Output
	}
	return res
}

func (s *Server) handleWikiSearch(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	query, err := req.RequireString("query")
	if err != nil || strings.TrimSpace(query) == "" {
		return mcp.NewToolResultError("query is required"), nil
	}
	selectors, err := optionalKnowledgeBaseSelectors(req)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	kbs, err := s.wikiScopeFromRequest(ctx, ep, selectors)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	limit := req.GetInt("limit", defaultWikiSearchLimit)
	if limit < 1 {
		limit = defaultWikiSearchLimit
	}
	if limit > maxWikiSearchLimit {
		limit = maxWikiSearchLimit
	}
	tool := tools.NewWikiSearchTool(s.wikiService, s.knowledgeService, wikiScopesFor(kbs), tools.NewWikiRouteResolver())
	callArgs := map[string]any{
		"query": strings.TrimSpace(query),
		"limit": limit,
	}
	// Only forward regex when the client set it, so the default keeps the
	// endpoint's historical regular-expression semantics.
	if v, ok := req.GetArguments()["regex"].(bool); ok {
		callArgs["regex"] = v
	}
	args, _ := json.Marshal(callArgs)
	res, execErr := documentaclnative.NewDerivedTool(tool, knowledgeBaseIDs(kbs), s.wikiDerivedChecker()).
		Execute(ctx, args)
	return toolResultFromAgentTool(withOutputInData(res), execErr), nil
}

func (s *Server) handleWikiReadPage(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	slug, err := req.RequireString("slug")
	if err != nil || strings.TrimSpace(slug) == "" {
		return mcp.NewToolResultError("slug is required"), nil
	}
	var requested []string
	if kbSel := strings.TrimSpace(req.GetString("knowledge_base_id", "")); kbSel != "" {
		requested = []string{kbSel}
	}
	kbs, err := s.wikiScopeFromRequest(ctx, ep, requested)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	tool := tools.NewWikiReadPageTool(
		s.wikiService, s.knowledgeService, wikiScopesFor(kbs), tools.NewWikiRouteResolver(),
	)
	args, _ := json.Marshal(map[string]any{"slug": strings.TrimSpace(slug)})
	res, execErr := documentaclnative.NewDerivedTool(tool, knowledgeBaseIDs(kbs), s.wikiDerivedChecker()).
		Execute(ctx, args)
	return toolResultFromAgentTool(withOutputInData(res), execErr), nil
}

func (s *Server) handleWikiIndex(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	selector, err := req.RequireString("knowledge_base_id")
	if err != nil {
		return mcp.NewToolResultError("knowledge_base_id is required"), nil
	}
	kbs, err := s.wikiScopeFromRequest(ctx, ep, []string{selector})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	limit := req.GetInt("limit", defaultWikiIndexLimit)
	if limit < 1 {
		limit = defaultWikiIndexLimit
	}
	if limit > maxWikiIndexLimit {
		limit = maxWikiIndexLimit
	}
	view, err := s.wikiService.GetIndexView(ctx, kbs[0].ID, nil, limit, "")
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to load wiki index", err), nil
	}
	if err := checkMCPWikiDerived(ctx, kbs, s.wikiDerivedChecker()); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return jsonResult(map[string]any{
		"knowledge_base_id": kbs[0].ID,
		"intro":             view.Intro,
		"groups":            view.Groups,
	})
}
