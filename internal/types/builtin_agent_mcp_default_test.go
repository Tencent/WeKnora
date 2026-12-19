package types

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The built-in reasoning agent is what a fresh workspace opens by default.
// Its MCP scope must be explicit: an empty mode is treated as "none" by the
// chat composer and by registerMCPTools, so the @ picker would omit the MCP
// group even though the editor has always presented this agent as using all
// enabled services.
func TestBuiltinSmartReasoningEnablesMCPForMentionPicker(t *testing.T) {
	require.NoError(t, LoadBuiltinAgentsConfig(filepath.Join("..", "..", "config")))

	agent := GetBuiltinAgent(BuiltinSmartReasoningID, 1)
	require.NotNil(t, agent)
	require.Equal(t, "all", agent.Config.MCPSelectionMode,
		"builtin-smart-reasoning must explicitly select all enabled MCP services")
}
