package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConversationSnippet(t *testing.T) {
	require.Equal(t, "…cdefg…", snippet("abcdefghij", "cdefghi", 5))
	require.Equal(t, "hello", snippet(" hello ", "hello", 5))
	require.Equal(t, "abcde…", snippet("abcdef", "semantic", 5))
	require.Equal(t, "abcde…", snippet("abcdef", "de", 5))
	require.Equal(t, "…dEFgh…", snippet("abcdEFghij", "ef", 5))
	require.Equal(t, "…界票号AB", snippet(strings.Repeat("İ", 6)+"世界票号AB", "票号ab", 5))
}
