package search

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/cli/internal/cmdutil"
	"github.com/Tencent/WeKnora/cli/internal/iostreams"
	sdk "github.com/Tencent/WeKnora/client"
)

func TestSearchRejectsInvalidPageSizeBeforeClient(t *testing.T) {
	for name, newCommand := range map[string]func(*cmdutil.Factory) *cobra.Command{
		"docs": NewCmdDocs, "sessions": NewCmdSessions,
	} {
		t.Run(name, func(t *testing.T) {
			iostreams.SetForTest(t)
			t.Setenv("WEKNORA_KB_ID", "kb_test")
			called := false
			cmd := newCommand(&cmdutil.Factory{Client: func() (*sdk.Client, error) {
				called = true
				return nil, errors.New("client unavailable")
			}})
			cmd.SetArgs([]string{"test query", "--page-size", "0"})
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			var typed *cmdutil.Error
			require.ErrorAs(t, cmd.Execute(), &typed)
			assert.Equal(t, cmdutil.CodeInputInvalidArgument, typed.Code)
			assert.Contains(t, typed.Message, "--page-size")
			assert.False(t, called)
		})
	}
}
