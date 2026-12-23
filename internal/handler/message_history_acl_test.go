package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLoadMessagesIsolatesLegacyAnswerWithoutDocumentSources(t *testing.T) {
	legacy := &types.Message{
		ID: "old-answer", Role: "assistant", Content: "fixture private answer", IsCompleted: true,
		KnowledgeReferences: types.References{
			{KnowledgeID: "fixture-private-doc", Content: "fixture private reference"},
		},
		AgentSteps: types.AgentSteps{{Thought: "fixture private thought"}},
	}
	const caption = "description without source proof"
	user := &types.Message{
		ID: "question", Role: "user", Content: "my question",
		Images: types.MessageImages{{URL: "fixture-image.png", Caption: caption}},
	}
	h := &MessageHandler{MessageService: &stubMessageService{
		getRecent: func(context.Context, string, int) ([]*types.Message, error) {
			return []*types.Message{user, legacy}, nil
		},
		getBeforeTime: func(context.Context, string, time.Time, int) ([]*types.Message, error) {
			return []*types.Message{user, legacy}, nil
		},
	}}
	r := gin.New()
	r.GET("/messages/:session_id/load", h.LoadMessages)
	for _, suffix := range []string{"", "?before_time=2099-01-01T00:00:00Z"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/messages/session/load"+suffix, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "old-answer")
		require.Contains(t, w.Body.String(), "my question")
		require.Contains(t, w.Body.String(), "fixture-image.png")
		require.NotContains(t, w.Body.String(), "fixture private")
		require.NotContains(t, w.Body.String(), caption)
	}
	require.Equal(t, "fixture private answer", legacy.Content)
	require.Equal(t, caption, user.Images[0].Caption)
}

func TestLoadMessagesRechecksAllHistoricalDocuments(t *testing.T) {
	proven := &types.Message{
		ID: "answer", Role: "assistant", Content: "recorded answer", IsCompleted: true,
		KnowledgeReferences: types.References{{KnowledgeID: "primary"}},
		ExecutionContext: types.MessageExecutionContext{DocumentProvenance: &types.MessageDocumentProvenance{
			Version: types.MessageDocumentSourceVersion,
			Sources: []types.ToolDocumentSource{
				{KnowledgeBaseID: "kb", KnowledgeID: "primary"},
				{KnowledgeBaseID: "kb", KnowledgeID: "contributor"},
			},
		}},
	}
	currentGrant := true
	h := &MessageHandler{
		historyDocumentAccess: historyACLCheck(func(_ context.Context, kbID, docID string) (bool, error) {
			return kbID == "kb" && (docID == "primary" || currentGrant), nil
		}),
		MessageService: &stubMessageService{
			getRecent: func(_ context.Context, _ string, _ int) ([]*types.Message, error) {
				return []*types.Message{proven}, nil
			},
			getBeforeTime: func(_ context.Context, _ string, _ time.Time, _ int) ([]*types.Message, error) {
				return []*types.Message{proven}, nil
			},
		},
	}
	r := gin.New()
	r.GET("/messages/:session_id/load", h.LoadMessages)
	for _, cursor := range []string{"", "?before_time=2099-01-01T00:00:00Z"} {
		currentGrant = true
		granted := httptest.NewRecorder()
		r.ServeHTTP(granted, httptest.NewRequest(http.MethodGet, "/messages/session/load"+cursor, nil))
		require.Equal(t, http.StatusOK, granted.Code, granted.Body.String())
		require.Contains(t, granted.Body.String(), "recorded answer")
		require.NotContains(t, granted.Body.String(), "document_provenance")

		currentGrant = false
		revoked := httptest.NewRecorder()
		r.ServeHTTP(revoked, httptest.NewRequest(http.MethodGet, "/messages/session/load"+cursor, nil))
		require.Equal(t, http.StatusOK, revoked.Code, revoked.Body.String())
		require.Contains(t, revoked.Body.String(), unavailableHistoryAnswer)
		require.NotContains(t, revoked.Body.String(), "recorded answer")
		require.NotContains(t, revoked.Body.String(), "primary")
	}
	require.Equal(t, "recorded answer", proven.Content, "authorization must not rewrite stored content")
}

type historyACLCheck func(context.Context, string, string) (bool, error)

func (f historyACLCheck) Check(ctx context.Context, kbID, docID string) (bool, error) {
	return f(ctx, kbID, docID)
}

func TestHistoryDocumentIsolationDoesNotAdvertiseUnverifiablePendingRun(t *testing.T) {
	pending := &types.Message{
		ID: "pending", Role: "assistant", RunState: types.MessageRunStateAwaitingInput,
		PendingPrompt: &types.PendingPromptView{ID: "private-prompt"},
	}
	h := &MessageHandler{}
	visible := h.filterHistoryDocuments(t.Context(), []*types.Message{pending})[0]
	require.True(t, visible.IsCompleted)
	require.Empty(t, visible.RunState)
	require.Nil(t, visible.PendingPrompt)
	require.Contains(t, visible.Content, "Send a new message")
	require.Equal(t, types.MessageRunStateAwaitingInput, pending.RunState)
	require.False(t, pending.IsCompleted)
}
