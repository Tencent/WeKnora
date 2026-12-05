package tools

import (
	"os/exec"
	"testing"
)

// testBash is the bash these cases spawn. /bin/bash does not exist on Windows, so naming it
// directly fails before the case runs; a host without any bash cannot run them at all.
func testBash(t *testing.T) string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is required")
	}
	return bash
}

// lookupBash is testBash for the fixture types, which have no *testing.T to skip with.
func lookupBash() (string, error) {
	return exec.LookPath("bash")
}
