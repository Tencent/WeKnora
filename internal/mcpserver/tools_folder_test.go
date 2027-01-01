package mcpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/mark3labs/mcp-go/mcp"
)

type folderMoveCall struct {
	kbID       string
	ids        []string
	folderPath string
}

type folderKnowledgeStub struct {
	interfaces.KnowledgeService
	docs        map[string]*types.Knowledge
	created     []*types.ManualKnowledgePayload
	updated     []*types.ManualKnowledgePayload
	moves       []folderMoveCall
	moveErr     error
	listFilter  types.KnowledgeListFilter
	listDocs    []*types.Knowledge
	createCalls int
}

func (s *folderKnowledgeStub) GetKnowledgeByIDOnly(_ context.Context, id string) (*types.Knowledge, error) {
	doc, ok := s.docs[id]
	if !ok {
		return nil, errors.New("not found")
	}
	return doc, nil
}

func (s *folderKnowledgeStub) CreateKnowledgeFromManual(
	_ context.Context, kbID string, payload *types.ManualKnowledgePayload, _ string,
) (*types.Knowledge, error) {
	s.createCalls++
	s.created = append(s.created, payload)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	doc := &types.Knowledge{
		ID:              "new-doc",
		TenantID:        1,
		KnowledgeBaseID: kbID,
		Title:           payload.Title,
		ParseStatus:     payload.Status,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	s.docs[doc.ID] = doc
	return doc, nil
}

func (s *folderKnowledgeStub) UpdateManualKnowledge(
	_ context.Context, knowledgeID string, payload *types.ManualKnowledgePayload,
) (*types.Knowledge, error) {
	s.updated = append(s.updated, payload)
	doc := s.docs[knowledgeID]
	doc.Title = payload.Title
	doc.UpdatedAt = doc.UpdatedAt.Add(time.Minute)
	copied := *doc
	return &copied, nil
}

func (s *folderKnowledgeStub) MoveKnowledgeToFolder(
	_ context.Context, kbID string, ids []string, folderPath string,
) (int64, error) {
	s.moves = append(s.moves, folderMoveCall{kbID: kbID, ids: append([]string(nil), ids...), folderPath: folderPath})
	if s.moveErr != nil {
		return 0, s.moveErr
	}
	for _, id := range ids {
		if doc, ok := s.docs[id]; ok {
			doc.FolderPath = folderPath
			doc.UpdatedAt = doc.UpdatedAt.Add(time.Minute)
		}
	}
	return int64(len(ids)), nil
}

func (s *folderKnowledgeStub) ListPagedKnowledgeByKnowledgeBaseID(
	_ context.Context, _ string, page *types.Pagination, filter types.KnowledgeListFilter,
) (*types.PageResult, error) {
	s.listFilter = filter
	return &types.PageResult{
		Total:    int64(len(s.listDocs)),
		Page:     page.Page,
		PageSize: page.PageSize,
		Data:     s.listDocs,
	}, nil
}

func newFolderTestServer(t *testing.T) (*Server, *folderKnowledgeStub, types.MCPEndpoint) {
	t.Helper()
	kb := &types.KnowledgeBase{ID: "kb-1", TenantID: 1, Name: "Docs"}
	kbStub := &stubKBService{kbs: map[string]*types.KnowledgeBase{kb.ID: kb}}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	knowStub := &folderKnowledgeStub{
		docs: map[string]*types.Knowledge{
			"doc-1": {
				ID: "doc-1", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "Doc 1",
				ParseStatus: types.ManualKnowledgeStatusPublish, FolderPath: "inbox",
				CreatedAt: now, UpdatedAt: now,
			},
		},
	}
	ep := types.MCPEndpoint{
		ID: "ep-1", TenantID: 1, Enabled: true, RateLimitPerMinute: 100,
		Tools: types.StringArray{
			types.MCPEndpointToolAddDocument,
			types.MCPEndpointToolUpdateDocument,
			types.MCPEndpointToolMoveDocument,
			types.MCPEndpointToolListDocuments,
			types.MCPEndpointToolReadDocument,
		},
	}
	srv := &Server{kbService: kbStub, knowledgeService: knowStub}
	return srv, knowStub, ep
}

func folderCallRequest(name string, args map[string]any) mcp.CallToolRequest {
	return mcp.CallToolRequest{Params: mcp.CallToolParams{Name: name, Arguments: args}}
}

func toolResultError(t *testing.T, res *mcp.CallToolResult, err error) string {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected handler error: %v", err)
	}
	if res == nil || !res.IsError {
		t.Fatalf("expected a tool error result, got %#v", res)
	}
	for _, content := range res.Content {
		if text, ok := content.(mcp.TextContent); ok {
			return text.Text
		}
	}
	return ""
}

func resultDocument(t *testing.T, res *mcp.CallToolResult, err error) documentSummary {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected handler error: %v", err)
	}
	if res == nil || res.IsError {
		t.Fatalf("expected a successful tool result, got %#v", res)
	}
	out, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("unexpected structured content %#v", res.StructuredContent)
	}
	doc, ok := out["document"].(documentSummary)
	if !ok {
		t.Fatalf("structured content has no document summary: %#v", out)
	}
	return doc
}

func TestAddDocumentFilesIntoFolder(t *testing.T) {
	srv, stub, ep := newFolderTestServer(t)
	ctx := mcpCallContext(1, &ep)

	res, err := srv.handleAddDocument(ctx, folderCallRequest(types.MCPEndpointToolAddDocument, map[string]any{
		"knowledge_base_id": "kb-1",
		"title":             "Report",
		"content":           "# Report",
		"folder_path":       " /Reports//2026/ ",
	}))
	doc := resultDocument(t, res, err)
	if doc.FolderPath != "Reports/2026" {
		t.Fatalf("document folder_path = %q, want Reports/2026", doc.FolderPath)
	}
	if len(stub.moves) != 1 {
		t.Fatalf("expected one folder move, got %d: %+v", len(stub.moves), stub.moves)
	}
	move := stub.moves[0]
	if move.kbID != "kb-1" || move.folderPath != "Reports/2026" || len(move.ids) != 1 || move.ids[0] != "new-doc" {
		t.Fatalf("unexpected move call: %+v", move)
	}
	if len(stub.created) != 1 || stub.created[0].Status != types.ManualKnowledgeStatusPublish {
		t.Fatalf("unexpected create call: %+v", stub.created)
	}
}

func TestAddDocumentWithoutFolderLeavesItAtRoot(t *testing.T) {
	srv, stub, ep := newFolderTestServer(t)
	ctx := mcpCallContext(1, &ep)

	res, err := srv.handleAddDocument(ctx, folderCallRequest(types.MCPEndpointToolAddDocument, map[string]any{
		"knowledge_base_id": "kb-1",
		"title":             "Report",
		"content":           "# Report",
	}))
	doc := resultDocument(t, res, err)
	if doc.FolderPath != "" {
		t.Fatalf("document folder_path = %q, want empty root", doc.FolderPath)
	}
	if len(stub.moves) != 0 {
		t.Fatalf("omitting folder_path must not call move: %+v", stub.moves)
	}

	// An explicitly empty folder_path also means "root" and needs no move.
	res, err = srv.handleAddDocument(ctx, folderCallRequest(types.MCPEndpointToolAddDocument, map[string]any{
		"knowledge_base_id": "kb-1",
		"title":             "Second",
		"content":           "# Second",
		"folder_path":       "",
	}))
	if doc := resultDocument(t, res, err); doc.FolderPath != "" {
		t.Fatalf("empty folder_path must file at root, got %q", doc.FolderPath)
	}
	if len(stub.moves) != 0 {
		t.Fatalf("empty folder_path must not call move: %+v", stub.moves)
	}
}

func TestAddDocumentRejectsInvalidFolderPathBeforeCreating(t *testing.T) {
	srv, stub, ep := newFolderTestServer(t)
	ctx := mcpCallContext(1, &ep)

	res, err := srv.handleAddDocument(ctx, folderCallRequest(types.MCPEndpointToolAddDocument, map[string]any{
		"knowledge_base_id": "kb-1",
		"title":             "Report",
		"content":           "# Report",
		"folder_path":       "bad\x01path",
	}))
	if msg := toolResultError(t, res, err); msg == "" {
		t.Fatal("expected an error message for an invalid folder path")
	}
	if stub.createCalls != 0 || len(stub.moves) != 0 {
		t.Fatalf("invalid folder path must fail before any write: creates=%d moves=%+v",
			stub.createCalls, stub.moves)
	}
}

func TestAddDocumentReportsMoveFailure(t *testing.T) {
	srv, stub, ep := newFolderTestServer(t)
	stub.moveErr = errors.New("folder write failed")
	ctx := mcpCallContext(1, &ep)

	res, err := srv.handleAddDocument(ctx, folderCallRequest(types.MCPEndpointToolAddDocument, map[string]any{
		"knowledge_base_id": "kb-1",
		"title":             "Report",
		"content":           "# Report",
		"folder_path":       "Reports",
	}))
	msg := toolResultError(t, res, err)
	if msg == "" {
		t.Fatal("expected the move failure to surface")
	}
	if stub.createCalls != 1 {
		t.Fatalf("document creation should have happened once, got %d", stub.createCalls)
	}
}

func TestUpdateDocumentFolderPathIsOptIn(t *testing.T) {
	srv, stub, ep := newFolderTestServer(t)
	ctx := mcpCallContext(1, &ep)

	// Omitting folder_path keeps the current folder and never calls move.
	res, err := srv.handleUpdateDocument(ctx, folderCallRequest(types.MCPEndpointToolUpdateDocument, map[string]any{
		"knowledge_id": "doc-1",
		"content":      "updated",
	}))
	doc := resultDocument(t, res, err)
	if len(stub.moves) != 0 {
		t.Fatalf("omitting folder_path must not move the document: %+v", stub.moves)
	}
	if doc.FolderPath != "inbox" {
		t.Fatalf("document folder_path = %q, want kept folder inbox", doc.FolderPath)
	}

	// Supplying a folder moves the document there.
	res, err = srv.handleUpdateDocument(ctx, folderCallRequest(types.MCPEndpointToolUpdateDocument, map[string]any{
		"knowledge_id": "doc-1",
		"content":      "updated",
		"folder_path":  "Reports/2026",
	}))
	doc = resultDocument(t, res, err)
	if doc.FolderPath != "Reports/2026" {
		t.Fatalf("document folder_path = %q, want Reports/2026", doc.FolderPath)
	}
	if len(stub.moves) != 1 || stub.moves[0].folderPath != "Reports/2026" || stub.moves[0].ids[0] != "doc-1" {
		t.Fatalf("unexpected move calls: %+v", stub.moves)
	}

	// An empty string moves the document back to the root.
	res, err = srv.handleUpdateDocument(ctx, folderCallRequest(types.MCPEndpointToolUpdateDocument, map[string]any{
		"knowledge_id": "doc-1",
		"content":      "updated",
		"folder_path":  "",
	}))
	doc = resultDocument(t, res, err)
	if doc.FolderPath != "" {
		t.Fatalf("document folder_path = %q, want root after empty folder_path", doc.FolderPath)
	}
	if len(stub.moves) != 2 || stub.moves[1].folderPath != "" {
		t.Fatalf("expected a move to the root, got %+v", stub.moves)
	}
}

func TestMoveDocumentToolMovesWithoutTouchingContent(t *testing.T) {
	srv, stub, ep := newFolderTestServer(t)
	ctx := mcpCallContext(1, &ep)

	res, err := srv.handleMoveDocument(ctx, folderCallRequest(types.MCPEndpointToolMoveDocument, map[string]any{
		"knowledge_id": "doc-1",
		"folder_path":  "Archive/2025",
	}))
	if err != nil || res == nil || res.IsError {
		t.Fatalf("move_document failed: %v %#v", err, res)
	}
	out, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("unexpected structured content %#v", res.StructuredContent)
	}
	if moved, _ := out["moved"].(bool); !moved {
		t.Fatalf("moved = %v, want true", out["moved"])
	}
	doc := resultDocument(t, res, err)
	if doc.ID != "doc-1" || doc.FolderPath != "Archive/2025" {
		t.Fatalf("unexpected document summary: %+v", doc)
	}
	if doc.UpdatedAt != stub.docs["doc-1"].UpdatedAt.Format("2006-01-02T15:04:05Z07:00") {
		t.Fatalf("updated_at = %q, want the persisted post-move timestamp %q",
			doc.UpdatedAt, stub.docs["doc-1"].UpdatedAt.Format("2006-01-02T15:04:05Z07:00"))
	}
	if len(stub.moves) != 1 || stub.moves[0].folderPath != "Archive/2025" || stub.moves[0].ids[0] != "doc-1" {
		t.Fatalf("unexpected move calls: %+v", stub.moves)
	}
	if len(stub.updated) != 0 || len(stub.created) != 0 {
		t.Fatalf("move_document must not update content: updated=%d created=%d",
			len(stub.updated), len(stub.created))
	}
}

func TestMoveDocumentToolRequiresFolderPath(t *testing.T) {
	srv, stub, ep := newFolderTestServer(t)
	ctx := mcpCallContext(1, &ep)

	res, err := srv.handleMoveDocument(ctx, folderCallRequest(types.MCPEndpointToolMoveDocument, map[string]any{
		"knowledge_id": "doc-1",
	}))
	if msg := toolResultError(t, res, err); msg == "" {
		t.Fatal("expected folder_path to be required")
	}
	res, err = srv.handleMoveDocument(ctx, folderCallRequest(types.MCPEndpointToolMoveDocument, map[string]any{
		"knowledge_id": "doc-1",
		"folder_path":  42,
	}))
	if msg := toolResultError(t, res, err); msg == "" {
		t.Fatal("expected a non-string folder_path to be rejected")
	}
	if len(stub.moves) != 0 {
		t.Fatalf("invalid calls must not move the document: %+v", stub.moves)
	}
}

func TestListDocumentsFolderFilter(t *testing.T) {
	srv, stub, ep := newFolderTestServer(t)
	ctx := mcpCallContext(1, &ep)
	stub.listDocs = []*types.Knowledge{
		{ID: "doc-1", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "Doc 1", ParseStatus: "completed",
			FolderPath: "docs/spec"},
		{ID: "doc-2", TenantID: 1, KnowledgeBaseID: "kb-1", Title: "Doc 2", ParseStatus: "completed"},
	}

	cases := []struct {
		name      string
		args      map[string]any
		wantPath  string
		wantScope types.KnowledgeFolderScope
	}{
		{"omitted lists every folder", map[string]any{"knowledge_base_id": "kb-1"},
			"", types.FolderScopeAny},
		{"empty path lists the root", map[string]any{"knowledge_base_id": "kb-1", "folder_path": ""},
			"", types.FolderScopeExact},
		{"folder lists that folder only", map[string]any{"knowledge_base_id": "kb-1", "folder_path": "/docs/spec/"},
			"docs/spec", types.FolderScopeExact},
		{"recursive lists the subtree", map[string]any{
			"knowledge_base_id": "kb-1", "folder_path": "docs", "folder_recursive": true,
		}, "docs", types.FolderScopeSubtree},
	}
	for _, tc := range cases {
		res, err := srv.handleListDocuments(ctx, folderCallRequest(types.MCPEndpointToolListDocuments, tc.args))
		if err != nil || res == nil || res.IsError {
			t.Fatalf("%s: unexpected result: %v %#v", tc.name, err, res)
		}
		if stub.listFilter.FolderPath != tc.wantPath || stub.listFilter.FolderScope != tc.wantScope {
			t.Fatalf("%s: filter = %q/%q, want %q/%q", tc.name,
				stub.listFilter.FolderPath, stub.listFilter.FolderScope, tc.wantPath, tc.wantScope)
		}
		out := res.StructuredContent.(map[string]any)
		docs := out["documents"].([]documentSummary)
		if len(docs) != 2 || docs[0].FolderPath != "docs/spec" || docs[1].FolderPath != "" {
			t.Fatalf("%s: unexpected documents: %+v", tc.name, docs)
		}
	}

	// A non-string folder_path is a client error, not a silent fallback to the whole base.
	res, err := srv.handleListDocuments(ctx, folderCallRequest(types.MCPEndpointToolListDocuments, map[string]any{
		"knowledge_base_id": "kb-1",
		"folder_path":       7,
	}))
	if msg := toolResultError(t, res, err); msg == "" {
		t.Fatal("expected a non-string folder_path to be rejected")
	}
}
