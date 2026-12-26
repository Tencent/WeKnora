package openaicompletions

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestChatStream_IndexlessParallelCallsWithoutIDStayApart covers the gateway
// shape left after #4593: no index and no id, but the parallel calls carry
// different function names. Resolving by id alone merges them and the
// assembler splices the names and arguments together.
func TestChatStream_IndexlessParallelCallsWithoutIDStayApart(t *testing.T) {
	calls := streamCalls(t,
		toolChunk(
			`{"type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}`,
			""),
		toolChunk(
			`{"type":"function","function":{"name":"get_time","arguments":"{\"tz\":\"UTC\"}"}}`,
			"tool_calls"),
	)
	require.Len(t, calls, 2)
	assert.Equal(t, "get_weather", calls[0].Function.Name)
	assert.Equal(t, `{"city":"Paris"}`, calls[0].Function.Arguments)
	assert.Equal(t, "get_time", calls[1].Function.Name)
	assert.Equal(t, `{"tz":"UTC"}`, calls[1].Function.Arguments)
}

// TestChatStream_IndexlessRepeatedNameContinuesOneCall covers the opposite
// gateway (vLLM Ascend style): every fragment repeats the whole function name
// and carries no id, so the name cannot decide a new call while the arguments
// are still incomplete.
func TestChatStream_IndexlessRepeatedNameContinuesOneCall(t *testing.T) {
	calls := streamCalls(t,
		toolChunk(`{"type":"function","function":{"name":"get_weather","arguments":"{\"city\":"}}`, ""),
		toolChunk(`{"type":"function","function":{"name":"get_weather","arguments":"\"Paris\"}"}}`, "tool_calls"),
	)
	require.Len(t, calls, 1)
	assert.Equal(t, "get_weather", calls[0].Function.Name)
	assert.Equal(t, `{"city":"Paris"}`, calls[0].Function.Arguments)
}

// TestChatStream_IndexlessSameNameTwiceStartsNewCall pins the tie-break: the
// same function invoked twice in parallel, with its arguments already complete
// when the second entry arrives, must become two calls.
func TestChatStream_IndexlessSameNameTwiceStartsNewCall(t *testing.T) {
	calls := streamCalls(t,
		toolChunk(
			`{"type":"function","function":{"name":"wiki_search","arguments":"{\"q\":\"a\"}"}}`,
			""),
		toolChunk(
			`{"type":"function","function":{"name":"wiki_search","arguments":"{\"q\":\"b\"}"}}`,
			"tool_calls"),
	)
	require.Len(t, calls, 2)
	assert.Equal(t, "wiki_search", calls[0].Function.Name)
	assert.Equal(t, `{"q":"a"}`, calls[0].Function.Arguments)
	assert.Equal(t, "wiki_search", calls[1].Function.Name)
	assert.Equal(t, `{"q":"b"}`, calls[1].Function.Arguments)
}
