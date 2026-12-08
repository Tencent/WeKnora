package session

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRegenerationRequestUsesPersistedQuestionAndScope(t *testing.T) {
	question := &types.Message{
		Content: "原问题", Channel: "api",
		Attachments: types.MessageAttachments{{ID: "original-attachment", FileName: "source.txt"}},
	}
	answer := &types.Message{
		AgentID: "original-agent", ModelID: "original-model",
		ExecutionContext: types.MessageExecutionContext{
			KnowledgeBaseIDs: []string{"original-kb"}, KnowledgeIDs: []string{"original-document"},
			SkillNames: []string{"original-skill"}, WebSearchEnabled: true,
		},
	}
	req, err := regenerationRequest(question, answer)
	require.NoError(t, err)
	require.Equal(t, question.Content, req.Query)
	require.Equal(t, answer.AgentID, req.AgentID)
	require.Equal(t, answer.ModelID, req.SummaryModelID)
	require.Equal(t, []string{"original-kb"}, req.KnowledgeBaseIDs)
	require.Equal(t, []string{"original-document"}, req.KnowledgeIDs)
	require.Equal(t, []string{"original-attachment"}, req.AttachmentIDs)
	require.Equal(t, []string{"original-skill"}, req.SkillNames)
	require.True(t, req.WebSearchEnabled)
}

func TestRegenerationRequestRejectsUnrecoverableInput(t *testing.T) {
	question := &types.Message{Content: "原问题"}
	answer := &types.Message{}
	_, err := regenerationRequest(question, answer)
	require.ErrorContains(t, err, "原资料范围")
	answer.ExecutionContext.KnowledgeBaseIDs = []string{"original-kb"}
	question.Attachments = types.MessageAttachments{{FileName: "legacy.txt"}}
	_, err = regenerationRequest(question, answer)
	require.ErrorContains(t, err, "旧版附件")
}
