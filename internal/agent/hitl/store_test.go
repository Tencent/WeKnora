package hitl

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestMemoryStoreCreateKeepsCallerTimestamps(t *testing.T) {
	store := NewMemoryStore()
	created := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	row := &types.AgentPrompt{
		ID:        "p1",
		SessionID: "session-1",
		Status:    types.AgentPromptDone,
		CreatedAt: created,
		UpdatedAt: created,
	}

	require.NoError(t, store.Create(context.Background(), row))

	got, err := store.Get(context.Background(), "p1")
	require.NoError(t, err)
	require.Equal(t, created, got.CreatedAt)
	require.Equal(t, created, got.UpdatedAt)
}

func TestMemoryStoreListBySessionOrdersByExplicitCreatedAt(t *testing.T) {
	store := NewMemoryStore()
	base := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	for id, offset := range map[string]int{"newest": 2, "oldest": 0, "middle": 1} {
		require.NoError(t, store.Create(context.Background(), &types.AgentPrompt{
			ID:        id,
			SessionID: "session-1",
			Status:    types.AgentPromptDone,
			CreatedAt: base.Add(time.Duration(offset) * time.Second),
		}))
	}

	prompts, err := store.ListBySession(context.Background(), "session-1", []string{types.AgentPromptDone})
	require.NoError(t, err)
	require.Len(t, prompts, 3)
	require.Equal(t, "oldest", prompts[0].ID)
	require.Equal(t, "middle", prompts[1].ID)
	require.Equal(t, "newest", prompts[2].ID)
}

func TestMemorySuspensionStoreSaveKeepsCallerCreatedAt(t *testing.T) {
	store := NewMemorySuspensionStore()
	created := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	row := &types.AgentRunSuspension{
		AssistantMessageID: "message-1",
		PromptID:           "prompt-1",
		CreatedAt:          created,
	}

	require.NoError(t, store.Save(context.Background(), row))

	got, err := store.Get(context.Background(), "message-1")
	require.NoError(t, err)
	require.Equal(t, created, got.CreatedAt)
}
