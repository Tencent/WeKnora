package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/mark3labs/mcp-go/mcp"
)

func addDocumentTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolAddDocument,
		mcp.WithDescription("Add a document to a knowledge base from Markdown text or from a URL. Text documents "+
			"are stored as editable Markdown pages; URLs are fetched and parsed asynchronously. Optionally file "+
			"the document in a folder. Returns the new document id."),
		mcp.WithString("knowledge_base_id", mcp.Required(), mcp.Description("Knowledge base id or exact name")),
		mcp.WithString("title", mcp.Required(), mcp.Description("Document title")),
		mcp.WithString("content", mcp.Description("Markdown content; required unless url is given")),
		mcp.WithString("url", mcp.Description("Web page or file URL to import instead of content")),
		mcp.WithBoolean("publish", mcp.Description("For text documents: publish immediately (default true) or keep "+
			"as draft")),
		mcp.WithString("folder_path", mcp.Description("Optional folder path relative to the knowledge base root, "+
			"e.g. \"reports/2026\"; intermediate folders are created on demand. Omit or pass an empty string to "+
			"file the document at the root.")),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true),
	)
}

func updateDocumentTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolUpdateDocument,
		mcp.WithDescription("Replace the content (and optionally the title) of a Markdown document created from "+
			"text, and optionally move it to another folder. The document is re-indexed asynchronously."),
		mcp.WithString("knowledge_id", mcp.Required(), mcp.Description("Document id")),
		mcp.WithString("content", mcp.Required(), mcp.Description("New Markdown content")),
		mcp.WithString("title", mcp.Description("New title; keeps the current title when omitted")),
		mcp.WithBoolean("publish", mcp.Description("Publish (default true) or keep as draft")),
		mcp.WithString("folder_path", mcp.Description("New folder path relative to the knowledge base root; omit "+
			"to keep the current folder, pass an empty string to move the document to the root")),
		mcp.WithDestructiveHintAnnotation(true),
	)
}

func moveDocumentTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolMoveDocument,
		mcp.WithDescription("Move a document to another folder without re-parsing or re-indexing it. Folders are "+
			"created on demand; only the document's folder changes."),
		mcp.WithString("knowledge_id", mcp.Required(), mcp.Description("Document id")),
		mcp.WithString("folder_path", mcp.Required(), mcp.Description("Target folder path relative to the "+
			"knowledge base root, e.g. \"reports/2026\"; pass an empty string to move the document back to the "+
			"root")),
		mcp.WithDestructiveHintAnnotation(true),
	)
}

func deleteDocumentTool() mcp.Tool {
	return mcp.NewTool(types.MCPEndpointToolDeleteDocument,
		mcp.WithDescription("Permanently delete a document and its index data from its knowledge base."),
		mcp.WithString("knowledge_id", mcp.Required(), mcp.Description("Document id")),
		mcp.WithDestructiveHintAnnotation(true),
	)
}

func manualStatus(publish bool) string {
	if publish {
		return types.ManualKnowledgeStatusPublish
	}
	return types.ManualKnowledgeStatusDraft
}

// normalizeMCPFolderPath validates a client-supplied folder path before any
// write, so an invalid path cannot leave a document half-filed. The empty
// string is the knowledge base root and always valid.
func normalizeMCPFolderPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	safe, ok := secutils.ValidateInput(trimmed)
	if !ok {
		return "", fmt.Errorf("invalid folder_path: the path contains disallowed characters")
	}
	return types.NormalizeKnowledgeFolderPath(safe), nil
}

// optionalFolderPathArg reads the optional folder_path argument and reports
// whether the caller supplied it at all. The distinction matters: an empty
// folder_path moves a document to the root, while omitting it keeps the
// current folder.
func optionalFolderPathArg(req mcp.CallToolRequest) (folderPath string, supplied bool, err error) {
	raw, ok := req.GetArguments()["folder_path"]
	if !ok {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok {
		return "", false, fmt.Errorf("folder_path must be a string")
	}
	folderPath, err = normalizeMCPFolderPath(value)
	if err != nil {
		return "", false, err
	}
	return folderPath, true, nil
}

// refreshedMovedDocument returns the persisted document after a folder move so
// the response carries the updated_at written by MoveKnowledgeToFolder. The
// pre-move value is only a fallback when the read-back fails.
func refreshedMovedDocument(
	ctx context.Context, s *Server, fallback *types.Knowledge, folderPath string,
) *types.Knowledge {
	if refreshed, err := s.knowledgeService.GetKnowledgeByIDOnly(ctx, fallback.ID); err == nil && refreshed != nil {
		return refreshed
	}
	fallback.FolderPath = folderPath
	return fallback
}

func (s *Server) handleAddDocument(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	selector, err := req.RequireString("knowledge_base_id")
	if err != nil {
		return mcp.NewToolResultError("knowledge_base_id is required"), nil
	}
	title := strings.TrimSpace(req.GetString("title", ""))
	if title == "" {
		return mcp.NewToolResultError("title is required"), nil
	}
	content := req.GetString("content", "")
	url := strings.TrimSpace(req.GetString("url", ""))
	if strings.TrimSpace(content) == "" && url == "" {
		return mcp.NewToolResultError("either content or url is required"), nil
	}
	folderPath, _, err := optionalFolderPathArg(req)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	kbs, err := s.selectKnowledgeBases(ctx, ep, []string{selector})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	kb := kbs[0]
	ctx, err = s.scopedKBContext(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if err := access.RequireKBWrite(ctx, kb); err != nil {
		return mcp.NewToolResultError("this endpoint is not allowed to write to knowledge base " + kb.ID), nil
	}

	var created *types.Knowledge
	if url != "" {
		created, err = s.knowledgeService.CreateKnowledgeFromURL(
			ctx, kb.ID, url, "", "", nil, title, nil, askChannel, nil,
		)
	} else {
		created, err = s.knowledgeService.CreateKnowledgeFromManual(ctx, kb.ID, &types.ManualKnowledgePayload{
			Title:   title,
			Content: content,
			Status:  manualStatus(req.GetBool("publish", true)),
			Channel: askChannel,
		}, askChannel)
	}
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to add document", err), nil
	}
	if folderPath != "" {
		// Folders are derived from each document's stored path, so filing the
		// new document is a plain re-classification: nothing is re-parsed.
		if _, err := s.knowledgeService.MoveKnowledgeToFolder(ctx, kb.ID, []string{created.ID}, folderPath); err != nil {
			return mcp.NewToolResultErrorFromErr(
				fmt.Sprintf("document %s was created but filing it into folder %q failed", created.ID, folderPath),
				err), nil
		}
		created = refreshedMovedDocument(ctx, s, created, folderPath)
	}
	return jsonResult(map[string]any{
		"knowledge_base_id": kb.ID,
		"document":          summarizeKnowledge(created),
		"note": "Indexing runs asynchronously; the document becomes searchable once parse_status is " +
			"completed.",
	})
}

func (s *Server) handleUpdateDocument(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	knowledgeID, err := req.RequireString("knowledge_id")
	if err != nil {
		return mcp.NewToolResultError("knowledge_id is required"), nil
	}
	content := req.GetString("content", "")
	if strings.TrimSpace(content) == "" {
		return mcp.NewToolResultError("content is required"), nil
	}
	folderPath, folderSupplied, err := optionalFolderPathArg(req)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	existing, kb, err := s.knowledgeInScope(ctx, ep, knowledgeID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ctx, err = s.scopedKBContext(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	title := strings.TrimSpace(req.GetString("title", ""))
	if title == "" {
		title = existing.Title
	}
	updated, err := s.knowledgeService.UpdateManualKnowledge(ctx, existing.ID, &types.ManualKnowledgePayload{
		Title:   title,
		Content: content,
		Status:  manualStatus(req.GetBool("publish", true)),
		Channel: askChannel,
	})
	if err != nil {
		return mcp.NewToolResultErrorFromErr("failed to update document", err), nil
	}
	if folderSupplied {
		// Omitted folder_path keeps the current folder; an empty string moves
		// the document back to the root.
		if _, err := s.knowledgeService.MoveKnowledgeToFolder(ctx, kb.ID, []string{existing.ID}, folderPath); err != nil {
			return mcp.NewToolResultErrorFromErr(
				fmt.Sprintf("document %s was updated but moving it to folder %q failed", existing.ID, folderPath),
				err), nil
		}
		updated = refreshedMovedDocument(ctx, s, updated, folderPath)
	}
	return jsonResult(map[string]any{
		"document": summarizeKnowledge(updated),
		"note":     "Re-indexing runs asynchronously.",
	})
}

func (s *Server) handleMoveDocument(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	knowledgeID, err := req.RequireString("knowledge_id")
	if err != nil {
		return mcp.NewToolResultError("knowledge_id is required"), nil
	}
	rawFolderPath, err := req.RequireString("folder_path")
	if err != nil {
		return mcp.NewToolResultError(
			"folder_path is required; pass an empty string to move the document to the root"), nil
	}
	folderPath, err := normalizeMCPFolderPath(rawFolderPath)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	existing, kb, err := s.knowledgeInScope(ctx, ep, knowledgeID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ctx, err = s.scopedKBContext(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if err := access.RequireKBWrite(ctx, kb); err != nil {
		return mcp.NewToolResultError("this endpoint is not allowed to write to knowledge base " + kb.ID), nil
	}
	if _, err := s.knowledgeService.MoveKnowledgeToFolder(ctx, kb.ID, []string{existing.ID}, folderPath); err != nil {
		return mcp.NewToolResultErrorFromErr("failed to move document", err), nil
	}
	existing = refreshedMovedDocument(ctx, s, existing, folderPath)
	return jsonResult(map[string]any{
		"knowledge_base_id": kb.ID,
		"moved":             true,
		"document":          summarizeKnowledge(existing),
		"note":              "Only the folder changed; the document was not re-parsed.",
	})
}

func (s *Server) handleDeleteDocument(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ep, err := endpointFromContext(ctx)
	if err != nil {
		return mcp.NewToolResultError("unauthorized"), nil
	}
	knowledgeID, err := req.RequireString("knowledge_id")
	if err != nil {
		return mcp.NewToolResultError("knowledge_id is required"), nil
	}
	existing, kb, err := s.knowledgeInScope(ctx, ep, knowledgeID)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ctx, err = s.scopedKBContext(ctx, kb, types.OrgRoleEditor)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if err := s.knowledgeService.DeleteKnowledge(ctx, existing.ID); err != nil {
		return mcp.NewToolResultErrorFromErr("failed to delete document", err), nil
	}
	return jsonResult(map[string]any{
		"deleted":      true,
		"knowledge_id": existing.ID,
		"title":        existing.Title,
	})
}
