package mcpserver

import (
	"context"
	"testing"
	"time"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/ratelimit"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func TestGuardToolAppliesMCPOutputBudget(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured int
		want       int
	}{
		{name: "unset uses default", configured: 0, want: agenttools.DefaultMaxToolOutput},
		{name: "configured overrides default", configured: 50000, want: 50000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := &Server{
				cfg:     &config.Config{MCPMaxToolOutputChars: tc.configured},
				limiter: ratelimit.New(nil, "test", time.Minute, "test"),
			}
			ep := &types.MCPEndpoint{
				ID: "ep-budget", TenantID: 1, Enabled: true,
				Tools: types.StringArray{types.MCPEndpointToolSearchKnowledge},
			}
			called := false
			next := func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				called = true
				require.Equal(t, tc.want, agenttools.OutputBudget(ctx))
				return mcp.NewToolResultText("ok"), nil
			}
			result, err := srv.guardTool(next)(mcpCallContext(1, ep), mcp.CallToolRequest{
				Params: mcp.CallToolParams{Name: types.MCPEndpointToolSearchKnowledge},
			})
			require.NoError(t, err)
			require.True(t, called)
			require.NotNil(t, result)
			require.False(t, result.IsError)
		})
	}
}
