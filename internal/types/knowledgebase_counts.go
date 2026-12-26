package types

// KnowledgeBaseCounts contains grouped statistics for one knowledge base.
// The caller selects KnowledgeCount for documents or ChunkCount for FAQ bases.
type KnowledgeBaseCounts struct {
	KnowledgeCount  int64
	ChunkCount      int64
	ProcessingCount int64
}
