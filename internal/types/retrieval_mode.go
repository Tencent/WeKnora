package types

import "fmt"

// RetrievalMode names a single retrieval method the user picks from the
// chat input's retrieval-mode group. Empty means the agent's normal pipeline.
type RetrievalMode string

const (
	// RetrievalModeVector runs vector (semantic) recall only.
	RetrievalModeVector RetrievalMode = "vector"
	// RetrievalModeKeyword runs keyword recall only.
	RetrievalModeKeyword RetrievalMode = "keyword"
	// RetrievalModeHybrid runs the normal dual recall with rerank.
	RetrievalModeHybrid RetrievalMode = "hybrid"
	// RetrievalModeWiki restricts the agent to wiki navigation tools.
	RetrievalModeWiki RetrievalMode = "wiki"
	// RetrievalModeGraph restricts the agent to the knowledge graph tool.
	RetrievalModeGraph RetrievalMode = "graph"
	// RetrievalModeMultimodal restricts retrieval to image and audio documents.
	RetrievalModeMultimodal RetrievalMode = "multimodal"
)

// ParseRetrievalMode validates a client-supplied retrieval mode. An empty
// string is no mode and valid; anything unknown is an error.
func ParseRetrievalMode(s string) (RetrievalMode, error) {
	switch RetrievalMode(s) {
	case "":
		return "", nil
	case RetrievalModeVector, RetrievalModeKeyword, RetrievalModeHybrid,
		RetrievalModeWiki, RetrievalModeGraph, RetrievalModeMultimodal:
		return RetrievalMode(s), nil
	default:
		return "", fmt.Errorf("unknown retrieval_mode %q", s)
	}
}

// RequiresAgentMode reports whether the mode runs on a tool-calling agent
// rather than the quick-answer pipeline.
func (m RetrievalMode) RequiresAgentMode() bool {
	return m == RetrievalModeWiki || m == RetrievalModeGraph
}
