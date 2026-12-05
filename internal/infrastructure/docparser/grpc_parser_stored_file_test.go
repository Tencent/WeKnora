package docparser

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadStoredFileContentRespectsGRPCFileLimit(t *testing.T) {
	t.Setenv("MAX_FILE_SIZE_MB", "1")
	const capBytes = 1 << 20
	reader := &GRPCDocumentReader{}

	t.Run("exact limit is accepted", func(t *testing.T) {
		input := bytes.NewReader(make([]byte, capBytes))
		result, err := reader.ReadStoredFileContent(input)
		require.NoError(t, err)
		require.Len(t, result, capBytes)
	})

	t.Run("detect oversize without reading the remainder", func(t *testing.T) {
		input := bytes.NewReader(make([]byte, 2*capBytes))
		result, err := reader.ReadStoredFileContent(input)
		require.ErrorContains(t, err, "MAX_FILE_SIZE_MB")
		require.Empty(t, result)
		require.Equal(t, capBytes-1, input.Len(), "read at most the limit plus one byte")
	})
}
