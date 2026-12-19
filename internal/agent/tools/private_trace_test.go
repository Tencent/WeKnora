package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type privateHistory struct{ interfaces.MessageService }

func (privateHistory) SearchMessages(context.Context, *types.MessageSearchParams) (*types.MessageSearchResult, error) {
	return &types.MessageSearchResult{}, nil
}

func TestPrivateToolsPreventSubsequentSharing(t *testing.T) {
	memory := NewSearchMemoryTool(&stubMemorySearch{result: interfaces.MemorySearchResult{
		Available: true, Items: []*types.MemoryItem{{Kind: types.MemoryKindFact, Content: "私人记录"}},
	}})
	history := NewSearchConversationsTool(privateHistory{}, "owner", "current")
	for _, call := range []func(context.Context, json.RawMessage) (*types.ToolResult, error){
		memory.Execute, history.Execute,
	} {
		ctx, r := trace.Start(t.Context(), nil, true, false)
		_, err := call(ctx, json.RawMessage(`{"query":"差旅"}`))
		require.NoError(t, err)
		ctx = trace.Begin(ctx, "agent_tool", "后续查询")
		trace.Scope(ctx, "kb", []string{"kb"}, 1)
		snap, ok := r.Seal()
		require.True(t, ok)
		require.True(t, snap.Personalized)
	}
}
