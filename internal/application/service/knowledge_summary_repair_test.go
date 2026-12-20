package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestParseDocumentSummaryOutput_UnescapedQuotes covers the Tencent/WeKnora#7070
// failure shape: the model writes ASCII quotes around a quoted term inside the
// summary value without escaping them. The quote after the term closed the
// string early, and Go reported 'ä' — the first UTF-8 byte of the next CJK
// character — as the offending character. The repair pass must recover the
// reply instead of permanently failing the summary.
func TestParseDocumentSummaryOutput_UnescapedQuotes(t *testing.T) {
	broken := `{"summary": "介绍"参数分发"模块。", "gist": "参数分发", "topics": ["参数管理"],` +
		` "doc_type": "manual", "typical_question": "什么是"参数分发"？"}`
	out, err := parseDocumentSummaryOutput(broken)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, `介绍"参数分发"模块。`, out.Summary)
	require.NotNil(t, out.Profile)
	assert.Equal(t, &types.KnowledgeProfile{
		Gist:            "参数分发",
		Topics:          []string{"参数管理"},
		DocType:         "manual",
		TypicalQuestion: `什么是"参数分发"？`,
	}, out.Profile)

	// Fenced replies go through the same repair.
	out, err = parseDocumentSummaryOutput("```json\n" + broken + "\n```")
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, `介绍"参数分发"模块。`, out.Summary)

	// A reply that is broken quotes PLUS an unescaped newline must stay
	// rejected: the repair pass fixes quote structure only, and the raw
	// control character keeps the JSON invalid.
	mixed := "{\"summary\": \"介绍\"参数分发\"\n模块。\"}"
	_, err = parseDocumentSummaryOutput(mixed)
	require.ErrorIs(t, err, errSummaryOutputNotParsable)
}
