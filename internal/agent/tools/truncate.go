package tools

import (
	"fmt"
	"strings"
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
// with a context window above types.DefaultMaxContextTokens
// (types.ScaleWithContextWindow).
func MaxToolOutputForRun(configured, maxContextTokens int) int {
	if configured > 0 {
		return configured
	}
	return types.ScaleWithContextWindow(DefaultMaxToolOutput, maxContextTokens)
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
	if maxChars <= 0 || len(output) <= maxChars {
		return output
	}
	runeCount := utf8.RuneCountInString(output)
	if runeCount <= maxChars {
		return output
	}

	// Single-byte runes already have byte offsets. For multibyte text, walk
	// in from both ends without materializing the discarded middle as []rune.
	headSize, tailSize := truncatedOutputSizes(maxChars)
	headEnd, tailStart := headSize, len(output)-tailSize
	if runeCount != len(output) {
		headEnd, tailStart = 0, len(output)
		for range headSize {
			_, size := utf8.DecodeRuneInString(output[headEnd:])
			headEnd += size
		}
		for range tailSize {
			_, size := utf8.DecodeLastRuneInString(output[:tailStart])
			tailStart -= size
		}
	}

	head := normalizeToolOutputUTF8(output[:headEnd])
	if tailSize == 0 {
		// A small prefix must not keep the entire tool output alive.
		return strings.Clone(head)
	}
	tail := normalizeToolOutputUTF8(output[tailStart:])
	marker := fmt.Sprintf(
		"\n\n... [output truncated: %d → %d chars, showing first %d + last %d] ...\n\n",
		runeCount, maxChars, headSize, tailSize,
	)
	return head + marker + tail
}

// Preserve the old []rune conversion's one replacement rune per invalid byte.
func normalizeToolOutputUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	return string([]rune(s))
}

// Keep the rendered text and Wiki search evidence on the same rune budget.
func truncatedOutputSizes(maxChars int) (head, tail int) {
	usable := maxChars - truncationMarkerReserve
	if usable <= 0 {
		return maxChars, 0
	}
	head = int(float64(usable) * headRatio)
	return head, usable - head
}

// truncatedOutputKeptRanges returns the half-open rune intervals [start, end)
// of output preserved by TruncateToolOutput(output, maxChars).
func truncatedOutputKeptRanges(runeCount, maxChars int) [][2]int {
	if maxChars <= 0 || runeCount <= maxChars {
		return [][2]int{{0, runeCount}}
	}
	headSize, tailSize := truncatedOutputSizes(maxChars)
	if tailSize == 0 {
		return [][2]int{{0, headSize}}
	}
	return [][2]int{{0, headSize}, {runeCount - tailSize, runeCount}}
}
