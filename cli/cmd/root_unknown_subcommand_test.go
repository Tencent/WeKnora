package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
)

// TestAgentInvoke_NowReturnsUnknownSubcommand verifies the deleted v0.6
// command emits a typed envelope rather than cobra's free-form exit-2 prose.
func TestAgentInvoke_NowReturnsUnknownSubcommand(t *testing.T) {
	root := NewRootCmd(cmdutil.New())
	root.SetArgs([]string{"agent", "invoke", "ag_x", "q"})
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	err := root.Execute()
	ce := cmdutil.AsError(err)
	if ce == nil || ce.Code != cmdutil.CodeInputUnknownSubcommand {
		t.Errorf("expected CodeInputUnknownSubcommand, got %v", err)
	}
}

func TestUnknownSubcommand_EmitsTypedEnvelope(t *testing.T) {
	t.Cleanup(func() { cmdutil.SetFormatMode("") })

	root := NewRootCmd(cmdutil.New())
	var stderr bytes.Buffer
	root.SetErr(&stderr)
	root.SetArgs([]string{"fooo"})

	err := root.Execute()
	if err == nil {
		t.Fatal("expected unknown-subcommand error, got nil")
	}

	// Force JSON mode for PrintError regardless of how PersistentPreRunE
	// resolved it during the test invocation (no TTY in test buffer).
	cmdutil.SetFormatMode("json")
	mapped := MapCobraError(err)
	cmdutil.PrintError(&stderr, mapped)

	got := stderr.String()
	if !strings.Contains(got, `"type":"input.unknown_subcommand"`) {
		t.Errorf("expected typed code; got %q", got)
	}
	if !strings.Contains(got, `"available":[`) {
		t.Errorf("expected detail.available[]; got %q", got)
	}
	if !strings.Contains(got, `"retry_argv":["weknora","--help"]`) {
		t.Errorf("expected retry_argv; got %q", got)
	}
}

// A mistyped command that also carries an empty positional - the usual cause is
// a shell variable that failed to capture - used to be reported by the input
// hygiene gate as "argument N is empty" because hygiene runs before dispatch.
// The unknown subcommand is the error the caller can act on, so it must win.
func TestUnknownSubcommand_WinsOverEmptyArgument(t *testing.T) {
	root := NewRootCmd(cmdutil.New())
	root.SetArgs([]string{"tag", "create", ""})
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})

	ce := cmdutil.AsError(root.Execute())
	if ce == nil {
		t.Fatal("expected a typed error")
	}
	if ce.Code != cmdutil.CodeInputUnknownSubcommand {
		t.Fatalf("code = %s, want %s (%s)", ce.Code, cmdutil.CodeInputUnknownSubcommand, ce.Message)
	}
	if !strings.Contains(ce.Message, `"tag"`) {
		t.Errorf("message = %q, want it to name the unknown subcommand", ce.Message)
	}
}
