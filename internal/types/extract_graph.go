package types

// ChunkContext represents chunk content with surrounding context
type ChunkContext struct {
	ChunkID     string `json:"chunk_id"`
	Content     string `json:"content"`
	PrevContent string `json:"prev_content,omitempty"` // Previous chunk content for context
	NextContent string `json:"next_content,omitempty"` // Next chunk content for context
}

// PromptTemplateStructured represents the prompt template structured
type PromptTemplateStructured struct {
	Description string      `json:"description"`
	Tags        []string    `json:"tags"`
	Examples    []GraphData `json:"examples"`
}

type GraphNode struct {
	Name       string   `json:"name,omitempty"`
	Chunks     []string `json:"chunks,omitempty"`
	Attributes []string `json:"attributes,omitempty"`
	// Retrieval identities are local to the graph query, not extraction configuration.
	ID          string `json:"-" yaml:"-"`
	KnowledgeID string `json:"-" yaml:"-"`
}

// GraphRelation represents the relation of the graph
type GraphRelation struct {
	Node1 string `json:"node1,omitempty"`
	Node2 string `json:"node2,omitempty"`
	Type  string `json:"type,omitempty"`
	// Names are for display; these identities link to the actual document instances.
	ID       string `json:"-" yaml:"-"`
	SourceID string `json:"-" yaml:"-"`
	TargetID string `json:"-" yaml:"-"`
}

type GraphData struct {
	Text     string           `json:"text,omitempty"`
	Node     []*GraphNode     `json:"node,omitempty"`
	Relation []*GraphRelation `json:"relation,omitempty"`
}

// NameSpace represents the name space of the knowledge base and knowledge
type NameSpace struct {
	KnowledgeBase string `json:"knowledge_base"`
	Knowledge     string `json:"knowledge"`
}

// Labels returns the labels of the name space
func (n NameSpace) Labels() []string {
	res := make([]string, 0)
	if n.KnowledgeBase != "" {
		res = append(res, n.KnowledgeBase)
	}
	if n.Knowledge != "" {
		res = append(res, n.Knowledge)
	}
	return res
}

// GraphDatabaseEngine names the enabled graph database backend. Exactly one
// backend may be enabled at a time; the empty value means no backend is
// enabled.
type GraphDatabaseEngine string

const (
	// GraphEngineNeo4j is the Neo4j graph backend (NEO4J_ENABLE=true).
	GraphEngineNeo4j GraphDatabaseEngine = "Neo4j"
	// GraphEngineFalkorDB is the FalkorDB graph backend (FALKORDB_ENABLE=true).
	GraphEngineFalkorDB GraphDatabaseEngine = "FalkorDB"
)
