package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMCPMaxToolOutputCharsEnvOverride(t *testing.T) {
	for value, want := range map[string]int{
		"50000":        50000,
		" 60000 ":      60000,
		"":             0,
		"0":            0,
		"-1":           0,
		"not-a-number": 0,
	} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("WEKNORA_MCP_MAX_TOOL_OUTPUT_CHARS", value)
			cfg := &Config{}
			applyMCPEnvOverrides(cfg)
			require.Equal(t, want, cfg.MCPMaxToolOutputChars)
		})
	}
}

func TestValidateConfigRejectsNegativeMCPOutputBudget(t *testing.T) {
	require.ErrorContains(t,
		ValidateConfig(&Config{MCPMaxToolOutputChars: -1}),
		"mcp_max_tool_output_chars must be >= 0")
	require.NoError(t, ValidateConfig(&Config{MCPMaxToolOutputChars: 50000}))
}
