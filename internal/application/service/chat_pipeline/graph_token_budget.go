package chatpipeline

import (
	"os"
	"strconv"
	"strings"
)

func graphEntityExtractionTokenBudget() int {
	return graphTokenBudget("GRAPH_ENTITY_EXTRACTION_MAX_TOKENS", entityExtractionMaxTokens)
}

// GraphExampleTextMaxTokens is the completion budget for generating graph
// example passages in the initialization API, separate from structured extraction.
func GraphExampleTextMaxTokens() int {
	return graphTokenBudget("GRAPH_EXAMPLE_TEXT_MAX_TOKENS", 4096)
}

func graphTokenBudget(name string, fallback int) int {
	if value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && value > 0 {
		return value
	}
	return fallback
}
