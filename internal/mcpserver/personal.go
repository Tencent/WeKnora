package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// PersonalServer uses the existing Go MCP library/tool schemas, but never the
// workspace machine principal, endpoint scope, ask or write tool handlers.
type PersonalServer struct {
	usage              usageRecorder
	enabled            bool
	knowledge          *service.PortalMCPKnowledge
	handler            http.Handler
	admission          *personalAdmission
	searchWork         *personalAdmission
	protocol           *personalAdmission
	streams            *personalAdmission
	content            personalContentService
	writeSlots         chan struct{}
	externalHandler    http.Handler
	technicalAPIRoutes bool
}

func NewDisabledPersonalServer() *PersonalServer { return NewPersonalServer(false, nil) }
func (s *PersonalServer) Enabled() bool          { return s != nil && s.enabled && s.knowledge != nil }

func NewPersonalServer(enabled bool, knowledge *service.PortalMCPKnowledge) *PersonalServer {
	limits, _ := (config.PersonalMCPConcurrencyConfig{}).Resolve()
	return newPersonalServer(enabled, knowledge, limits)
}

func newPersonalServer(
	enabled bool, knowledge *service.PortalMCPKnowledge, limits config.PersonalMCPConcurrencyConfig,
) *PersonalServer {
	s := &PersonalServer{
		enabled: enabled, knowledge: knowledge,
		admission: newPersonalAdmission(limits, false), protocol: newPersonalAdmission(limits, true),
		streams:    newPersonalStreamAdmission(limits),
		searchWork: newPersonalSearchWork(limits),
	}
	m := server.NewMCPServer(
		"knowhub-personal",
		"0.1.0",
		server.WithToolCapabilities(false),
		server.WithInstructions(personalServerInstructions),
		server.WithRecovery(),
		server.WithToolHandlerMiddleware(s.guard),
	)
	for _, tool := range s.readTools() {
		m.AddTool(tool, s.call)
	}
	// Wiki reads require a persisted, version-bound trusted generation proof.
	s.handler = server.NewStreamableHTTPServer(m, server.WithStateLess(true))
	return s
}

func (s *PersonalServer) Handler() http.Handler {
	var sink usageRecorder
	if s != nil {
		sink = s.usage
	}
	h := observeHTTP(sink, "go_personal", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s == nil || !s.enabled || s.knowledge == nil {
			http.Error(w, "personal MCP disabled", http.StatusForbidden)
			return
		}
		// Only the server-authenticated owner participates in scheduling. Keys and
		// workspace selections belonging to the same person share one quota.
		principal, ok := r.Context().Value(types.PrincipalContextKey).(types.Principal)
		if !ok || principal.Type != types.PrincipalWebUser || !principal.Valid() {
			http.Error(w, "personal MCP authentication required", http.StatusUnauthorized)
			return
		}
		perftrace.Authenticated(r.Context())
		bounded, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer func() {
			captureUsageContextError(bounded)
			cancel()
		}()
		ctx, _ := access.WithPortalDiagnostics(bounded)
		r = r.WithContext(ctx)
		if s.routeContent(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		var targets []string
		var toolName string
		var documentID string
		var requestID json.RawMessage
		protocolOnly := r.Method == http.MethodGet || r.Method == http.MethodDelete
		pool, class := s.protocol, "protocol"
		if r.Method == http.MethodGet {
			pool, class = s.streams, "stream"
		}
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "invalid personal MCP request", http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			targets, err = personalHTTPRequestTargets(body)
			if err != nil {
				http.Error(w, "invalid personal MCP targets", http.StatusBadRequest)
				return
			}
			var envelope struct {
				Method string          `json:"method"`
				ID     json.RawMessage `json:"id"`
				Params struct {
					Name      string         `json:"name"`
					Arguments map[string]any `json:"arguments"`
				} `json:"params"`
			}
			_ = json.Unmarshal(body, &envelope) // Already validated by personalHTTPRequestTargets.
			protocolOnly = personalMetadataMethod(envelope.Method)
			if envelope.Method == "tools/call" {
				toolName = envelope.Params.Name
				if toolName == "read_document" {
					documentID, _ = envelope.Params.Arguments["knowledge_id"].(string)
				}
				pool, class = s.admission, "tool"
				requestID = envelope.ID
			}
		}
		waitStarted := time.Now()
		if toolName == "search_knowledge" || toolName == "grep_chunks" ||
			toolName == "search_documents" || toolName == "read_document" ||
			toolName == "wiki_search" || toolName == "wiki_read_page" || toolName == "wiki_index" {
			r = r.WithContext(access.WithPortalSnapshotReads(r.Context()))
		}
		release, err := pool.acquire(r.Context(), principal.ID)
		outcome := "admitted"
		if err != nil {
			outcome = "concurrency_limited"
			if !errors.Is(err, errPersonalCapacity) {
				outcome = "canceled"
			}
		}
		perftrace.Admission(r.Context(), class, outcome, time.Since(waitStarted), pool.snapshot(principal.ID))
		if err != nil {
			if errors.Is(err, errPersonalCapacity) {
				if v, ok := r.Context().Value(invocationKey{}).(*invocation); ok {
					v.concurrencyLimited = true
				}
				// Queue completion depends on downstream latency; retry no earlier
				// than the configured waiting interval, rounded up to whole seconds.
				w.Header().Set("Retry-After", strconv.Itoa(int((pool.wait+time.Second-1)/time.Second)))
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("X-KnowHub-Error-Code", "concurrency_limited")
				http.Error(w, "personal MCP concurrency capacity exceeded; retry later", http.StatusTooManyRequests)
			} else if errors.Is(err, context.DeadlineExceeded) {
				http.Error(w, "personal MCP request timed out", http.StatusGatewayTimeout)
			} else {
				http.Error(w, "personal MCP request canceled", http.StatusRequestTimeout)
			}
			return
		}
		defer func() {
			release()
			perftrace.AdmissionReleased(r.Context(), pool.snapshot(principal.ID))
		}()
		if personalNeedsSearchWork(toolName, targets) {
			workRelease, admitted := s.acquireSearchWork(w, r, principal.ID)
			if !admitted {
				return
			}
			defer workRelease()
		}
		documentProtocolAllowed := false
		authorize := func() error {
			if protocolOnly {
				return s.knowledge.Resolver.AuthorizeProtocol(r.Context())
			}
			var resolved []*access.PortalKBTarget
			var err error
			if toolName == "read_document" {
				resolved, err = s.knowledge.ResolveDocument(r.Context(), documentID)
				if errors.Is(err, access.ErrForbidden) {
					documentProtocolAllowed = s.knowledge.Resolver.AuthorizeProtocol(r.Context()) == nil
				}
			} else {
				resolved, err = s.knowledge.Resolve(r.Context(), targets)
			}
			if err == nil && personalProjectsTargets(toolName) {
				r = r.WithContext(context.WithValue(r.Context(), personalCatalogAdmissionKey{}, resolved))
			}
			return err
		}
		// Connected SSE listeners are idle most of the time. Their initial live
		// permission resolution still uses the short-operation budget, so a large
		// listener limit cannot fan out the same number of expensive DB reads.
		if r.Method == http.MethodGet {
			releaseScope, err := s.protocol.acquire(r.Context(), principal.ID)
			if err != nil {
				if errors.Is(err, errPersonalCapacity) {
					perftrace.Admission(r.Context(), "stream", "concurrency_limited",
						time.Since(waitStarted), s.protocol.snapshot(principal.ID))
					w.Header().Set("Retry-After", strconv.Itoa(int((s.protocol.wait+time.Second-1)/time.Second)))
					w.Header().Set("Cache-Control", "private, no-store")
					w.Header().Set("X-KnowHub-Error-Code", "concurrency_limited")
					http.Error(w, "personal MCP concurrency capacity exceeded; retry later", http.StatusTooManyRequests)
				} else {
					http.Error(w, "personal MCP request canceled", http.StatusRequestTimeout)
				}
				return
			}
			err = func() error {
				defer releaseScope()
				return authorize()
			}()
			if err != nil {
				writePersonalScopeError(w, r, err)
				return
			}
		} else if err := authorize(); err != nil {
			if documentProtocolAllowed && errors.Is(err, access.ErrForbidden) {
				// Keep the existing neutral tool denial for an authenticated Key.
				// No handler runs without a live grant for the selected document.
				w.Header().Set("Cache-Control", "private, no-store")
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": requestID,
					"result": mcp.NewToolResultError("resource denied or unavailable"),
				})
				return
			}
			writePersonalScopeError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		// mcp-go suppresses its final response when the operation context has
		// expired. Complete the RPC explicitly instead of returning an empty 200.
		response := newPersonalRPCResponse(w, requestID)
		defer response.finish(r.Context())
		if s.externalHandler != nil && !logger.IsolatedPersonalPayload(r.Context()) {
			s.externalHandler.ServeHTTP(response, r)
		} else {
			s.handler.ServeHTTP(response, r)
		}
	}))
	return h
}

// Only protocol lifecycle and schema enumeration avoid corpus resolution.
// Future resource/prompt execution methods must not inherit this shortcut.
func personalMetadataMethod(method string) bool {
	switch method {
	case "initialize", "ping", "notifications/initialized", "notifications/cancelled",
		"tools/list", "resources/list", "resources/templates/list", "prompts/list":
		return true
	default:
		return false
	}
}

func writePersonalScopeError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, access.ErrPortalKBAmbiguous) {
		w.Header().Set("X-KnowHub-Error-Code", "ambiguous_knowledge_base")
		http.Error(w, "ambiguous knowledge base name; use an exact knowledge base ID", http.StatusBadRequest)
		return
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(r.Context().Err(), context.DeadlineExceeded) {
		w.Header().Set("X-KnowHub-Error-Code", "scope_timeout")
		http.Error(w, "personal MCP scope resolution timed out; retry later", http.StatusGatewayTimeout)
		return
	}
	http.Error(w, "personal MCP denied", http.StatusForbidden)
}

// IsolatedHandler is the strict read-only route used only by the dedicated
// TLS proxy. It shares the original server, identity and knowledge service.
func (s *PersonalServer) IsolatedHandler() http.Handler {
	return personalHTTPBoundary(s.Handler(), isolatedPersonalPath)
}

func (s *PersonalServer) guard(next server.ToolHandlerFunc) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		h := observeTool(s.usage, "go_personal", s.enforceGuard(next))
		if logger.IsolatedPersonalPayload(ctx) {
			return personalToolBoundary(h)(ctx, req)
		}
		return h(ctx, req)
	}
}

func (s *PersonalServer) enforceGuard(next server.ToolHandlerFunc) server.ToolHandlerFunc {
	return func(ctx context.Context, r mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if s == nil || !s.enabled || s.knowledge == nil {
			return mcp.NewToolResultError("personal MCP disabled"), nil
		}
		ctx, diagnostics := access.WithPortalDiagnostics(ctx)
		switch r.Params.Name {
		case "list_knowledge_bases", "get_knowledge_base",
			"search_knowledge",
			"grep_chunks",
			"list_documents",
			"search_documents",
			"read_document",
			"wiki_search",
			"wiki_read_page",
			"wiki_index":
		default:
			return mcp.NewToolResultError("tool not allowed"), nil
		}
		ids, err := personalOperationTargets(r.Params.Name, r.GetArguments())
		if err != nil {
			return mcp.NewToolResultError("invalid knowledge base selection"), nil
		}
		// Only these read-only operations may be retried. A source revoked
		// during execution discards the entire first response, then resolves a
		// fresh scope once. Identity/DB/unknown errors never enter this retry.
		for attempt := 0; attempt < 2; attempt++ {
			var targets []*access.PortalKBTarget
			var reused bool
			if personalProjectsTargets(r.Params.Name) && attempt == 0 {
				targets, reused = revalidatedCatalogTargets(ctx)
			}
			if !reused {
				// Admission has its own immutable read phase. The handler and
				// output fence must never inherit these policy snapshots.
				resolution := access.WithPortalSnapshotReads(access.WithoutPortalSnapshotReads(ctx))
				if r.Params.Name == "read_document" {
					targets, err = s.knowledge.ResolveDocument(resolution, r.GetString("knowledge_id", ""))
				} else {
					targets, err = s.knowledge.Resolve(resolution, ids)
				}
			}
			if err != nil {
				perftrace.RecordFailure(ctx, perftrace.FailureScopeResolution, err)
				return mcp.NewToolResultError("authorization denied"), nil
			}
			callCtx := ctx
			if personalProjectsTargets(r.Params.Name) {
				// The handler serializes precisely the scope this guard will
				// revalidate after execution, rather than resolving a third scope.
				callCtx = context.WithValue(ctx, personalCatalogResultKey{}, targets)
			}
			result, err := next(callCtx, r)
			if err != nil {
				return nil, err
			}
			retry := false
			verification := access.WithPortalSnapshotReads(access.WithoutPortalSnapshotReads(ctx))
			for _, t := range targets {
				if e := t.Revalidate(verification); e != nil {
					if attempt == 0 && errors.Is(e, types.ErrLegacySourceRestricted) {
						retry = true
						continue
					}
					perftrace.RecordFailure(ctx, perftrace.FailureFinalAuthorization, e)
					return mcp.NewToolResultError("authorization changed"), nil
				}
			}
			if retry {
				types.DiscardLegacyReadAttempt(ctx)
				ctx = access.WithoutPortalSnapshotReads(ctx)
				continue
			}
			if result != nil && !result.IsError && diagnostics.Partial() {
				result.Content = append(result.Content, mcp.NewTextContent(access.PortalPartialWarning))
			}
			return result, nil
		}
		return mcp.NewToolResultError("authorization changed"), nil
	}
}

func personalJSON(ctx context.Context, value any) (*mcp.CallToolResult, error) {
	done := perftrace.Measure(ctx, perftrace.Serialize)
	defer done()
	b, err := json.Marshal(value)
	if err != nil && !logger.IsolatedPersonalPayload(ctx) {
		return nil, err
	}
	if err == nil && logger.IsolatedPersonalPayload(ctx) {
		technical, _ := ctx.Value(personalTechnicalRoutesKey{}).(bool)
		b, err = redactPersonalOutputWithRoutes(b, technical)
	}
	if err != nil {
		perftrace.RecordFailure(ctx, perftrace.FailureOutputProjection,
			perftrace.WithFailure(perftrace.FailureOutputProjection, perftrace.CauseOutputRejected, err))
		return mcp.NewToolResultError("resource denied or unavailable"), nil
	}
	result := mcp.NewToolResultText(string(b))
	// Use the exact serialized/sanitized value for both representations.
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	var structured any
	if err := decoder.Decode(&structured); err != nil {
		return nil, err
	}
	if object, ok := structured.(map[string]any); ok {
		result.StructuredContent = object
	}
	return result, nil
}

func (s *PersonalServer) call(ctx context.Context, r mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if s.technicalAPIRoutes {
		ctx = context.WithValue(ctx, personalTechnicalRoutesKey{}, true)
	}
	fail := func() (*mcp.CallToolResult, error) {
		return mcp.NewToolResultError("resource denied or unavailable"), nil
	}
	switch r.Params.Name {
	case "list_knowledge_bases", "get_knowledge_base":
		ts, present := ctx.Value(personalCatalogResultKey{}).([]*access.PortalKBTarget)
		if !present {
			ids, err := personalOperationTargets(r.Params.Name, r.GetArguments())
			if err != nil {
				return fail()
			}
			ts, err = s.knowledge.Resolve(ctx, ids)
			if err != nil {
				return fail()
			}
		}
		if r.Params.Name == "get_knowledge_base" &&
			(len(ts) != 1 || ts[0].Descriptor().ID != r.GetString("knowledge_base_id", "")) {
			return fail()
		}
		metadata, err := s.knowledge.KnowledgeBaseMetadata(ctx, ts)
		if err != nil {
			return personalFailure(ctx, perftrace.FailureMetadataHydration, err)
		}
		rows := []personalKnowledgeBaseSummary{}
		for _, t := range ts {
			d := t.Descriptor()
			caps := d.SearchCapabilities()
			rows = append(rows, personalKnowledgeBaseSummary{
				ID: d.ID, TenantID: d.TenantID, Name: d.Name, Space: d.SpaceName,
				Public: t.Public(), Capabilities: caps, Searchable: len(caps) > 0,
				PortalKBMetadata: metadata[d.ID],
			})
		}
		if r.Params.Name == "get_knowledge_base" {
			return personalJSON(ctx, rows[0])
		}
		return personalJSON(ctx, rows)
	case "search_documents":
		ids, e := personalOperationTargets(r.Params.Name, r.GetArguments())
		if e != nil {
			return fail()
		}
		rows, e := s.knowledge.SearchDocuments(ctx, ids, r.GetString("query", ""), r.GetInt("limit", 20))
		if e != nil {
			return personalFailure(ctx, perftrace.FailureMetadataQuery, e)
		}
		return personalJSON(ctx, rows)
	case "list_documents":
		targets, present := ctx.Value(personalCatalogResultKey{}).([]*access.PortalKBTarget)
		if !present {
			ids, err := personalOperationTargets(r.Params.Name, r.GetArguments())
			if err != nil {
				return fail()
			}
			targets, err = s.knowledge.Resolve(ctx, ids)
			if err != nil {
				return fail()
			}
		}
		rows, err := s.knowledge.ListDocumentsPage(
			ctx, targets, r.GetString("keyword", ""), r.GetInt("page", 1), r.GetInt("page_size", 20),
		)
		if err != nil {
			return personalFailure(ctx, perftrace.FailureMetadataQuery, err)
		}
		return personalJSON(ctx, rows)
	case "read_document":
		if r.GetString("query", "") == "" {
			rows, total, e := s.knowledge.ReadDocumentPage(ctx, r.GetString("knowledge_id", ""),
				r.GetInt("offset", 0), r.GetInt("limit", 20))
			if e != nil {
				return personalFailure(ctx, perftrace.FailureDocumentRead, e)
			}
			return personalJSON(ctx, map[string]any{"total": total, "chunks": rows})
		}
		rows, e := s.knowledge.ReadDocument(ctx, r.GetString("knowledge_id", ""))
		if e != nil {
			return personalFailure(ctx, perftrace.FailureDocumentRead, e)
		}
		if query := strings.ToLower(r.GetString("query", "")); query != "" {
			keep := map[int]bool{}
			for i, row := range rows {
				if strings.Contains(strings.ToLower(row.Text), query) {
					keep[i] = true
					if i > 0 {
						keep[i-1] = true
					}
					if i+1 < len(rows) {
						keep[i+1] = true
					}
				}
			}
			filtered := []service.PortalMCPHit{}
			for i, row := range rows {
				if keep[i] {
					filtered = append(filtered, row)
				}
			}
			rows = filtered
		}
		offset := r.GetInt("offset", 0)
		limit := r.GetInt("limit", 20)
		if offset < 0 || limit < 1 || limit > 100 {
			return fail()
		}
		if offset > len(rows) {
			offset = len(rows)
		}
		end := offset + limit
		if end > len(rows) {
			end = len(rows)
		}
		return personalJSON(ctx, map[string]any{"total": len(rows), "chunks": rows[offset:end]})
	case "wiki_search", "wiki_read_page", "wiki_index":
		if _, present := r.GetArguments()["regex"]; present && r.GetBool("regex", false) {
			return usageFailure(ctx, "invalid_arguments",
				"Personal wiki_search supports bounded literal text; regex is not available",
			), nil
		}
		kb := r.GetString("knowledge_base_id", "")
		ids := r.GetStringSlice("knowledge_base_ids", nil)
		rows, e := s.knowledge.PersonalWiki(
			ctx,
			r.Params.Name,
			r.GetString("query", ""),
			kb,
			r.GetString("slug", ""),
			r.GetInt("limit", 50),
			r.GetInt("offset", 0),
			ids...)
		if e != nil {
			return personalFailure(ctx, perftrace.FailureWikiRetrieval, e)
		}
		return personalJSON(ctx, rows)
	case "search_knowledge", "grep_chunks":
		ids := r.GetStringSlice("knowledge_base_ids", nil)
		mode := r.GetString("mode", "hybrid")
		if r.Params.Name == "grep_chunks" {
			query := r.GetString("query", "")
			if len(query) > 4096 {
				return fail()
			}
			pattern, terms := grepPatternAndTerms(strings.TrimSpace(query))
			if terms == "" {
				return mcp.NewToolResultError(
					"the pattern contains no literal text to look up; include a word or identifier",
				), nil
			}
			rows, e := s.knowledge.SearchPattern(ctx, ids, terms, pattern, r.GetInt("limit", 10))
			if e != nil {
				return personalFailure(ctx, perftrace.FailureCandidateRetrieval, e)
			}
			return personalJSON(ctx, rows)
		}
		rows, e := s.knowledge.Search(ctx, ids, r.GetString("query", ""), mode, r.GetInt("limit", 10))
		if e != nil {
			return personalFailure(ctx, perftrace.FailureCandidateRetrieval, e)
		}
		return personalJSON(ctx, rows)
	}
	return fail()
}

func (s *PersonalServer) readTools() []mcp.Tool {
	tools := []mcp.Tool{
		personalListKnowledgeBasesTool(),
		personalGetKnowledgeBaseTool(),
		searchKnowledgeTool(),
		grepChunksTool(),
		listDocumentsTool(),
		personalSearchDocumentsTool(),
		readDocumentTool(),
		wikiSearchTool(),
		wikiReadPageTool(),
		wikiIndexTool(),
	}
	for i := range tools {
		tool := &tools[i]
		if tool.Name == "search_knowledge" {
			tool.Description = "Search authorized passages. Hybrid is the default; keyword finds exact terms. " +
				"Semantic answers natural-language questions. Use search_documents first for titles or existence. " +
				"Inspect status, mode_fallbacks and partial_failures: " +
				"partial/failed/no_scope/no_searchable_index never prove a document is absent."
		}
		if tool.Name == "grep_chunks" {
			tool.Description = "Find exact terms, commands or identifiers in authorized keyword-indexed chunks " +
				"using a case-insensitive pattern. Every hit matches the pattern. " +
				"Inspect status; unavailable keyword indexes are explicitly skipped."
		}
		if tool.Name == "wiki_search" {
			tool.InputSchema.Properties["knowledge_base_ids"] = map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Optional exact authorized KB IDs; omit to search all personal wikis.",
			}
			tool.Description = "Search verified published Wiki pages across the current personal knowledge" +
				" scope using bounded literal text. Unknown or revoked sources are omitted " +
				"with a partial warning."
		}
		if tool.Name == "wiki_index" {
			tool.Description = "Read a verified Wiki directory without creating an index page. Results are" +
				" bounded; truncation and unavailable provenance are explicit."
		}
		if strings.HasPrefix(tool.Name, "wiki_") {
			tool.InputSchema.Properties["offset"] = map[string]any{
				"type":        "number",
				"description": "Optional result offset (0..1000); large scopes may be explicitly truncated.",
			}
		}
		// Advertise the same nullable selection accepted at HTTP/tool admission,
		// so clients that validate arguments locally also accept explicit null.
		if property, ok := tool.InputSchema.Properties["knowledge_base_ids"].(map[string]any); ok {
			property["type"] = []string{"array", "null"}
		}
	}
	return tools
}
