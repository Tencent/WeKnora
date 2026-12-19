package chatpipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type modelACLFixture func(string, string) (bool, error)

func (f modelACLFixture) Check(_ context.Context, kb, doc string) (bool, error) {
	return f(kb, doc)
}

type aclCountingChat struct {
	openStreamChat
	calls int
}

func (m *aclCountingChat) ChatStream(
	ctx context.Context,
	messages []chat.Message,
	options *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.calls++
	return m.openStreamChat.ChatStream(ctx, messages, options)
}

func TestModelAdmissionRechecksDocumentsBeforeOpeningStream(t *testing.T) {
	for _, tc := range []struct {
		name  string
		allow bool
		err   error
	}{
		{name: "current grant", allow: true},
		{name: "revoked contributing document"},
		{name: "authorization unavailable", err: errors.New("fixture unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &aclCountingChat{openStreamChat: openStreamChat{closeStream: true}}
			plugin := &PluginChatCompletionStream{
				modelService: &stubModelService{model: model},
				documentACL: modelACLFixture(func(kb, doc string) (bool, error) {
					require.Equal(t, "fixture-kb", kb)
					if doc == "merged-primary" {
						return true, nil
					}
					require.Equal(t, "merged-contributor", doc)
					return tc.allow, tc.err
				}),
			}
			cm := &types.ChatManage{}
			cm.UserContent = "Current question with prepared document context"
			cm.EventBus = &syncEventBus{}
			cm.MergeResult = []*types.SearchResult{{
				KnowledgeBaseID: "fixture-kb", KnowledgeID: "merged-primary",
				CitationSources: []*types.SearchResult{{
					KnowledgeBaseID: "fixture-kb", KnowledgeID: "merged-contributor",
				}},
			}}
			got := plugin.OnEvent(t.Context(), types.CHAT_COMPLETION_STREAM, cm, func() *PluginError { return nil })
			if tc.allow {
				require.Nil(t, got)
				require.Equal(t, 1, model.calls)
			} else {
				require.NotNil(t, got)
				require.ErrorIs(t, got.Err, errModelDocumentAccess)
				require.Zero(t, model.calls)
			}
		})
	}
}

func TestModelAdmissionPreservesExternalWebResultsAndRequiresDocumentBinding(t *testing.T) {
	manager := NewEventManager()
	web := &types.SearchResult{
		KnowledgeID: "web-reference",
		MatchType:   types.MatchTypeWebSearch,
		ChunkType:   string(types.ChunkTypeWebSearch),
	}
	require.NoError(t, manager.CheckModelDocuments(t.Context(), []*types.SearchResult{web}))
	require.ErrorIs(
		t,
		manager.CheckModelDocuments(t.Context(), []*types.SearchResult{{KnowledgeID: "unbound-document"}}),
		errModelDocumentAccess,
	)
}

func TestAnswerDocumentProvenanceTracksMergedSources(t *testing.T) {
	primary := &types.SearchResult{KnowledgeID: "primary", KnowledgeBaseID: "kb"}
	contributor := &types.SearchResult{KnowledgeID: "contributor", KnowledgeBaseID: "kb"}
	primary.CitationSources = []*types.SearchResult{contributor}
	cm := &types.ChatManage{PipelineState: types.PipelineState{
		MergeResult: []*types.SearchResult{primary, contributor},
	}}
	proof := answerDocumentProvenance(cm)
	require.NotNil(t, proof)
	require.ElementsMatch(t, []types.ToolDocumentSource{
		{KnowledgeBaseID: "kb", KnowledgeID: "primary"},
		{KnowledgeBaseID: "kb", KnowledgeID: "contributor"},
	}, proof.Sources)
	cm.History = []*types.History{{DocumentProvenance: &types.MessageDocumentProvenance{
		Version: types.MessageDocumentSourceVersion,
		Sources: []types.ToolDocumentSource{{KnowledgeBaseID: "other-kb", KnowledgeID: "prior-doc"}},
	}}}
	require.Contains(t, answerDocumentProvenance(cm).Sources, types.ToolDocumentSource{
		KnowledgeBaseID: "other-kb", KnowledgeID: "prior-doc",
	})
	cm.History[0].DocumentProvenance = nil
	require.Nil(t, answerDocumentProvenance(cm))
	cm.History = nil
	cm.MemoryPrompt = "User prefers concise responses"
	require.Equal(t, proof, answerDocumentProvenance(cm))
	cm.QuotedContext = "quote with unverified origin"
	require.Nil(t, answerDocumentProvenance(cm))
}
