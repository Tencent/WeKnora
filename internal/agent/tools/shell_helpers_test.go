package tools

import (
	"os"
	"testing"
)

// requireBash skips the test unless /bin/bash exists, because the shell tools
// invoke it by that exact path.
func requireBash(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("/bin/bash is not available")
	}
	return "/bin/bash"
}
