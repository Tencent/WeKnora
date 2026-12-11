package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type sessionPromptRepo struct {
	interfaces.AgentPromptRepository
	rows  []*types.AgentPrompt
	calls int
}

func (r *sessionPromptRepo) ListBySession(
	_ context.Context, sessionID string, statuses []string,
) ([]*types.AgentPrompt, error) {
	r.calls++
	var out []*types.AgentPrompt
	for _, p := range r.rows {
		for _, s := range statuses {
			if p.SessionID == sessionID && p.Status == s {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

func TestAttachPendingPrompts(t *testing.T) {
	expires := time.Now().Add(time.Hour)
	caller := types.Principal{Type: "user", ID: "u1"}
	repo := &sessionPromptRepo{rows: []*types.AgentPrompt{
		{
			ID: "p1", SessionID: "s1", AssistantMessageID: "m1", UserID: caller.StorageID(),
			Kind: types.AgentPromptKindToolApproval, ToolCallID: "call-1", Status: types.AgentPromptSuspended,
			Request: types.JSON(`{"service_name":"svc"}`), ExpiresAt: &expires,
		},
		{
			ID: "p2", SessionID: "s1", AssistantMessageID: "m2", UserID: "user:someone-else",
			Kind: types.AgentPromptKindToolApproval, Status: types.AgentPromptSuspended,
		},
	}}
	h := &MessageHandler{Prompts: repo}
	ctx := types.WithPrincipal(context.Background(), caller)

	awaiting := func(id string) *types.Message {
		return &types.Message{ID: id, RunState: types.MessageRunStateAwaitingInput}
	}
	m1, m2, done := awaiting("m1"), awaiting("m2"), &types.Message{ID: "m3"}
	h.attachPendingPrompts(ctx, "s1", []*types.Message{m1, m2, done})

	require.NotNil(t, m1.PendingPrompt)
	assert.Equal(t, "p1", m1.PendingPrompt.ID)
	assert.Equal(t, "call-1", m1.PendingPrompt.ToolCallID)
	assert.JSONEq(t, `{"service_name":"svc"}`, string(m1.PendingPrompt.Request))
	assert.Equal(t, &expires, m1.PendingPrompt.ExpiresAt)
	assert.Nil(t, m2.PendingPrompt, "another user's prompt stays hidden")
	assert.Nil(t, done.PendingPrompt)

	repo.calls = 0
	h.attachPendingPrompts(ctx, "s1", []*types.Message{{ID: "m3"}})
	assert.Equal(t, 1, repo.calls, "completed messages also restore approval history")
}

func TestAttachResolvedApprovalHistory(t *testing.T) {
	caller := types.Principal{Type: "user", ID: "u1"}
	repo := &sessionPromptRepo{rows: []*types.AgentPrompt{
		{
			ID:                 "approved",
			SessionID:          "s",
			AssistantMessageID: "m",
			UserID:             caller.StorageID(),
			Kind:               types.AgentPromptKindToolApproval,
			Status:             types.AgentPromptDone,
			Response:           types.JSON(`{"approved":true}`),
		},
		{
			ID:                 "rejected",
			SessionID:          "s",
			AssistantMessageID: "m",
			UserID:             caller.StorageID(),
			Kind:               types.AgentPromptKindToolApproval,
			Status:             types.AgentPromptDone,
			Response:           types.JSON(`{"approved":false}`),
		},
		{
			ID:                 "other-owner",
			SessionID:          "s",
			AssistantMessageID: "m",
			UserID:             "other",
			Kind:               types.AgentPromptKindToolApproval,
			Status:             types.AgentPromptDone,
		},
		{
			ID:                 "other-tenant",
			TenantID:           9,
			SessionID:          "s",
			AssistantMessageID: "m",
			UserID:             caller.StorageID(),
			Kind:               types.AgentPromptKindToolApproval,
			Status:             types.AgentPromptDone,
		},
		{
			ID:                 "oauth",
			SessionID:          "s",
			AssistantMessageID: "m",
			UserID:             caller.StorageID(),
			Kind:               types.AgentPromptKindMCPOAuth,
			Status:             types.AgentPromptDone,
		},
	}}
	m := &types.Message{ID: "m", IsCompleted: true}
	(&MessageHandler{Prompts: repo}).attachPendingPrompts(
		types.WithPrincipal(context.Background(), caller),
		"s",
		[]*types.Message{m},
	)
	require.Len(t, m.PromptHistory, 2)
	require.Equal(t, "done", m.PromptHistory[0].Status)
	require.JSONEq(t, `{"approved":true}`, string(m.PromptHistory[0].Response))
	require.Nil(t, m.PendingPrompt)
}

type historyPagePrompts struct {
	interfaces.AgentPromptRepository
	ids  []string
	rows []*types.AgentPrompt
}

func (r *historyPagePrompts) ListByMessages(
	_ context.Context, _ string, ids, _ []string,
) ([]*types.AgentPrompt, error) {
	r.ids = append([]string{}, ids...)
	return r.rows, nil
}

func TestLoadMessagesHistoryPageStillDecoratesOnlyReturnedMessages(t *testing.T) {
	principal := types.Principal{Type: "user", ID: "u1"}
	prompts := &historyPagePrompts{rows: []*types.AgentPrompt{
		{
			ID: "selected-prompt", TenantID: 7, SessionID: "history", AssistantMessageID: "selected",
			UserID: principal.StorageID(), Kind: types.AgentPromptKindToolApproval, Status: types.AgentPromptSuspended,
		},
		{
			ID: "unreturned-prompt", TenantID: 7, SessionID: "history", AssistantMessageID: "lookahead",
			UserID: principal.StorageID(), Kind: types.AgentPromptKindToolApproval, Status: types.AgentPromptSuspended,
		},
	}}
	h := &MessageHandler{MessageService: &stubMessageService{getHistoryPage: func(context.Context, string,
		types.MessageHistoryOptions,
	) (*types.MessageHistoryPage, error) {
		return &types.MessageHistoryPage{
			Messages: []*types.Message{{
				ID: "selected", Role: "assistant",
				Content: "![fig](" + testResourceHandle + ")", RunState: types.MessageRunStateAwaitingInput,
			}},
			NextCursor: "opaque-next",
		}, nil
	}}, FileService: &stubResourceFileService{url: "https://cdn.example.com/selected.png"}, Prompts: prompts}
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		ctx := types.WithPrincipal(c.Request.Context(), principal)
		c.Request = c.Request.WithContext(types.WithCaller(ctx, types.Caller{
			TenantID: 7, UserID: "u1", Role: types.TenantRoleViewer,
		}))
		c.Next()
	})
	r.GET("/messages/:session_id/load", h.LoadMessages)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/messages/history/load?limit=1&resource_urls=public", nil)
	r.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		Data       []*types.Message `json:"data"`
		NextCursor string           `json:"next_cursor"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Len(t, body.Data, 1)
	require.Equal(t, "opaque-next", body.NextCursor)
	require.Equal(t, []string{"selected"}, prompts.ids)
	require.NotNil(t, body.Data[0].PendingPrompt)
	require.Equal(t, "selected-prompt", body.Data[0].PendingPrompt.ID)
	require.Contains(t, body.Data[0].Content, "https://cdn.example.com/selected.png")
	require.NotContains(t, response.Body.String(), "unreturned-prompt")
}
