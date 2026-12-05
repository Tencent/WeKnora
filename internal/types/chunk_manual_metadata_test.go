package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDocumentQuestionsPreserveManualOrigin(t *testing.T) {
	chunk := &Chunk{ContentRevision: 2}
	require.NoError(t, chunk.SetDocumentMetadata(&DocumentChunkMetadata{CreatedManually: true}))
	require.NoError(t, chunk.SetDocumentGeneratedQuestions([]GeneratedQuestion{{ID: "q", Question: "why?"}}))
	meta, err := chunk.DocumentMetadata()
	require.NoError(t, err)
	require.True(t, meta.CreatedManually)
	require.Equal(t, 2, meta.GeneratedQuestionsRevision)
	require.Equal(t, "why?", meta.GeneratedQuestions[0].Question)
	chunk.Metadata = []byte(`invalid`)
	require.Error(t, chunk.SetDocumentGeneratedQuestions(nil), "do not silently discard malformed existing metadata")
}
