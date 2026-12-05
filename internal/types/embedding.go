package types

// SourceType represents the type of content source
type SourceType int

const (
	ChunkSourceType   SourceType = iota // Source is a text chunk
	PassageSourceType                   // Source is a passage
	SummarySourceType                   // Source is a summary
	// ImageSourceType is an image embedded by a multimodal embedding model.
	// Its vector lives in the text space but scores lower against a text
	// query than text does, and its Content is not what was embedded, so
	// retrieval gives it its own threshold and never counts it as a
	// keyword hit.
	ImageSourceType
)

// MatchType represents the type of matching algorithm
type MatchType int

const (
	MatchTypeEmbedding MatchType = iota
	MatchTypeKeywords
	MatchTypeNearByChunk
	MatchTypeHistory
	MatchTypeParentChunk   // 父Chunk匹配类型
	MatchTypeRelationChunk // 关系Chunk匹配类型
	MatchTypeGraph
	MatchTypeWebSearch    // 网络搜索匹配类型
	MatchTypeDirectLoad   // Deprecated: reserved to preserve serialized enum values
	MatchTypeDataAnalysis // 数据分析匹配类型
)

// IsDirectMatch reports whether this hit was matched by the retrieval itself,
// as opposed to being attached afterwards as surrounding context.
//
// The distinction matters for usage counting: a parent or neighbouring chunk
// the response pulled in for readability was never "found" by the query, so
// counting it as a chunk hit would let one match report as three.
func (m MatchType) IsDirectMatch() bool {
	switch m {
	case MatchTypeParentChunk, MatchTypeNearByChunk, MatchTypeRelationChunk:
		return false
	}
	return true
}

// IndexInfo contains information about indexed content
type IndexInfo struct {
	ID              string     // Unique identifier
	Content         string     // Content text
	SourceID        string     // ID of the source document
	SourceType      SourceType // Type of the source
	ChunkID         string     // ID of the text chunk
	KnowledgeID     string     // ID of the knowledge
	KnowledgeBaseID string     // ID of the knowledge base
	KnowledgeType   string     // Type of the knowledge (e.g., "faq", "manual")
	TagID           string     // Tag ID for categorization (used for FAQ priority filtering)
	IsEnabled       bool       // Whether the chunk is enabled for retrieval
	IsRecommended   bool       // Whether the chunk is recommended
}
