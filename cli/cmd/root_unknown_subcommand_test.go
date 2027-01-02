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

// A mistyped subcommand followed by an empty positional - the usual cause is
// a shell variable that failed to capture, e.g. `weknora doc viwe "$ID"` -
// must still report the unknown subcommand. The input-hygiene gate runs in the
// root PersistentPreRunE, before the group command's guard RunE reports the
// typo, so it used to mask the actionable "did you mean" error with
// "argument 2 is empty".
func TestUnknownSubcommand_WinsOverEmptyArgument(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		want     string
		wantHint string
	}{
		{
			name:     "group typo then empty",
			args:     []string{"doc", "viwe", ""},
			want:     `unknown subcommand "viwe" for "weknora doc"`,
			wantHint: "did you mean: view?",
		},
		{
			name: "root typo then empty",
			args: []string{"fooo", ""},
			want: `unknown subcommand "fooo" for "weknora"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := NewRootCmd(cmdutil.New())
			root.SetArgs(tt.args)
			root.SetOut(&bytes.Buffer{})
			root.SetErr(&bytes.Buffer{})

			ce := cmdutil.AsError(root.Execute())
			if ce == nil {
				t.Fatal("expected a typed error")
			}
			if ce.Code != cmdutil.CodeInputUnknownSubcommand {
				t.Fatalf("code = %s, want %s (%s)", ce.Code, cmdutil.CodeInputUnknownSubcommand, ce.Message)
			}
			if !strings.Contains(ce.Message, tt.want) {
				t.Errorf("message = %q, want it to contain %q", ce.Message, tt.want)
			}
			if tt.wantHint != "" && !strings.Contains(ce.Hint, tt.wantHint) {
				t.Errorf("hint = %q, want it to contain %q", ce.Hint, tt.wantHint)
			}
		})
	}
}

// An empty first positional names no subcommand at all, so the input gate
// still rejects it as an empty argument instead of reporting
// `unknown subcommand ""`.
func TestEmptyFirstPositional_StillRejected(t *testing.T) {
	root := NewRootCmd(cmdutil.New())
	root.SetArgs([]string{"doc", ""})
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})

	ce := cmdutil.AsError(root.Execute())
	if ce == nil {
		t.Fatal("expected a typed error")
	}
	if ce.Code != cmdutil.CodeInputInvalidArgument {
		t.Fatalf("code = %s, want %s (%s)", ce.Code, cmdutil.CodeInputInvalidArgument, ce.Message)
	}
	if ce.Message != "argument 1 is empty" {
		t.Errorf("message = %q, want %q", ce.Message, "argument 1 is empty")
	}
}
