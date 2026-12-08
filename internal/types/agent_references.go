package types

// AppendAgentKnowledgeReferences keeps the source identities returned by
// successful built-in retrieval tools. Inline answer markers and results
// from other tools cannot establish a source.
func AppendAgentKnowledgeReferences(refs References, calls []ToolCall) References {
	if len(calls) == 0 {
		return refs
	}
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if ref != nil {
			seen[ref.ID] = true
		}
	}
	for _, call := range calls {
		if call.Result == nil || !call.Result.Success {
			continue
		}
		data := call.Result.Data
		var key string
		switch call.Name {
		case "search_knowledge", "knowledge_search":
			key = "results"
		case "grep_chunks":
			key = "chunk_results"
		case "query_knowledge_graph":
			key = "results"
		case "read_document":
			if textIn(data, "display_type") == "knowledge_chunks_list" {
				key = "chunks"
			}
		}
		if key == "" {
			continue
		}
		for _, row := range agentReferenceRows(data, key) {
			id := textIn(row, "chunk_id", "faq_id")
			document := textIn(row, "knowledge_id")
			if document == "" && key == "chunks" {
				document = textIn(data, "knowledge_id")
			}
			base := textIn(row, "knowledge_base_id", "knowledge_base")
			if base == "" && key == "chunks" {
				base = textIn(data, "knowledge_base_id")
			}
			if id == "" || document == "" || seen[id] {
				continue
			}
			title := textIn(row, "knowledge_title")
			if title == "" && key == "chunks" {
				title = textIn(data, "knowledge_title")
			}
			content := []rune(textIn(row, "content", "match_snippet"))
			if len(content) > 1600 {
				content = content[:1600]
			}
			refs = append(refs, &SearchResult{
				ID: id, KnowledgeID: document, KnowledgeBaseID: base, KnowledgeTitle: title,
				Content: string(content), ChunkType: textIn(row, "chunk_type"),
			})
			seen[id] = true
		}
	}
	return refs
}

// AgentHistoryReferences also works on turns saved before retrieval
// references were persisted as a separate message field.
func AgentHistoryReferences(message *Message) References {
	if message == nil {
		return nil
	}
	if len(message.KnowledgeReferences) > 0 {
		return message.KnowledgeReferences
	}
	var refs References
	for _, step := range message.AgentSteps {
		refs = AppendAgentKnowledgeReferences(refs, step.ToolCalls)
	}
	return refs
}

func agentReferenceRows(data map[string]any, key string) []map[string]any {
	switch value := data[key].(type) {
	case []map[string]any:
		return value
	case []any:
		rows := make([]map[string]any, 0, len(value))
		for _, item := range value {
			if row, ok := item.(map[string]any); ok {
				rows = append(rows, row)
			}
		}
		return rows
	}
	if key != "chunks" {
		return nil
	}
	// The stored read-document projection retains these ids even though
	// the selected chunk bodies are omitted from persisted tool output.
	var rows []map[string]any
	switch ids := data["chunk_ids"].(type) {
	case []string:
		for _, id := range ids {
			rows = append(rows, map[string]any{"chunk_id": id})
		}
	case []any:
		for _, raw := range ids {
			if id, ok := raw.(string); ok {
				rows = append(rows, map[string]any{"chunk_id": id})
			}
		}
	}
	return rows
}

func textIn(row map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := row[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}
