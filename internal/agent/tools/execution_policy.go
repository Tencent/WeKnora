package tools

// IsNativeDocumentResultTool identifies tools that bind results to document sources.
func IsNativeDocumentResultTool(name string) bool {
	switch SuccessorToolName(name) {
	case ToolSearchKnowledge, ToolReadDocument, ToolListDocuments, ToolSearchConversations,
		ToolDataSchema, ToolDataAnalysis:
		return true
	default:
		return false
	}
}

// CanRunConcurrently is an explicit allowlist of built-in reads. Mutations,
// arbitrary code, and unknown/MCP tools form execution barriers. In particular,
// a file write must finish before the next shell or skill call starts.
func CanRunConcurrently(name string) bool {
	switch name {
	case ToolSearchKnowledge, ToolReadDocument, ToolListDocuments,
		ToolQueryKnowledgeGraph, ToolSearchConversations,
		ToolSearchMemory, ToolDataSchema, ToolWebSearch, ToolWebFetch,
		ToolReadFile, ToolListSandboxFiles,
		ToolWikiSearch, ToolWikiReadPage, ToolWikiReadIssue:
		return true
	default:
		return false
	}
}
