package tools

import (
	"fmt"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// DefaultMaxToolOutput is the default maximum character (rune) count for tool output.
	// Outputs exceeding this limit are truncated with head + tail preservation.
	// This counts Unicode characters (runes), not bytes, so CJK text is treated fairly.
	DefaultMaxToolOutput = 24000

	// headRatio controls the head/tail split when truncating (70% head, 30% tail).
	headRatio = 0.7

	// truncationMarkerReserve is the rune budget reserved for the truncation marker itself.
	truncationMarkerReserve = 200
)

// MaxToolOutputForRun is the rune ceiling of one tool result in an agent run.
// An explicit per-agent setting wins; otherwise DefaultMaxToolOutput grows
// with the run's tool-result budget (types.ScaleWithToolResultBudget), so a
// large window is not read through results cut for a 32K budget.
func MaxToolOutputForRun(configured, maxContextTokens int) int {
	if configured > 0 {
		return configured
	}
	return types.ScaleWithToolResultBudget(DefaultMaxToolOutput, maxContextTokens)
}

// TruncateToolOutput truncates tool output that exceeds maxChars runes, preserving
// the head (70%) and tail (30%) sections with a truncation marker in between.
// This prevents large tool results from consuming the entire LLM context window
// while keeping the most useful parts (headers/summaries at the start, conclusions at the end).
//
// maxChars is counted in Unicode characters (runes), not bytes, ensuring consistent
// behavior across English, Chinese, and other multi-byte character sets.
//
// If maxChars <= 0 or the output is within the limit, it is returned unchanged.
func TruncateToolOutput(output string, maxChars int) string {
	runeCount := utf8.RuneCountInString(output)
	if maxChars <= 0 || runeCount <= maxChars {
		return output
	}

	usable := maxChars - truncationMarkerReserve
	if usable <= 0 {
		return string([]rune(output)[:maxChars])
	}

	headSize := int(float64(usable) * headRatio)
	tailSize := usable - headSize
	if tailSize <= 0 {
		tailSize = 0
	}

	runes := []rune(output)
	marker := fmt.Sprintf(
		"\n\n... [output truncated: %d → %d chars, showing first %d + last %d] ...\n\n",
		runeCount, maxChars, headSize, tailSize,
	)

	if tailSize == 0 {
		return string(runes[:headSize]) + marker
	}
	return string(runes[:headSize]) + marker + string(runes[len(runes)-tailSize:])
}

// truncatedOutputKeptRanges returns the half-open rune intervals [start, end)
// of output preserved by TruncateToolOutput(output, maxChars).
func truncatedOutputKeptRanges(runeCount, maxChars int) [][2]int {
	if maxChars <= 0 || runeCount <= maxChars {
		return [][2]int{{0, runeCount}}
	}
	usable := maxChars - truncationMarkerReserve
	if usable <= 0 {
		return [][2]int{{0, maxChars}}
	}
	headSize := int(float64(usable) * headRatio)
	tailSize := max(usable-headSize, 0)
	if tailSize == 0 {
		return [][2]int{{0, headSize}}
	}
	return [][2]int{{0, headSize}, {runeCount - tailSize, runeCount}}
}
