package chatpipeline

import (
	"context"
	"database/sql"
	"testing"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type dataAnalysisACLChat struct {
	scriptedChat
	afterPlan func()
}

func (c *dataAnalysisACLChat) Chat(
	ctx context.Context, messages []chat.Message, options *chat.ChatOptions,
) (*types.ChatResponse, error) {
	response, err := c.scriptedChat.Chat(ctx, messages, options)
	c.afterPlan()
	return response, err
}

func TestQuickAnswerTableDocumentACL(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name      string
		allowed   bool
		revoke    bool
		wantCalls int
	}{
		{name: "denied before loading"},
		{name: "current grant", allowed: true, wantCalls: 1},
		{name: "revoked during planning", allowed: true, revoke: true, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := sql.Open("duckdb", ":memory:")
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			localFiles := filesvc.NewLocalFileService(t.TempDir(), "")
			savedPath, err := localFiles.SaveBytes(ctx, []byte("amount\n42\n"), 7, "data.csv", false)
			require.NoError(t, err)
			knowledge := &types.Knowledge{
				ID: testKnowledgeID, KnowledgeBaseID: "kb", TenantID: 7,
				FileType: "csv", FileName: "data.csv", FilePath: savedPath,
			}
			allowed := tc.allowed
			manager := NewEventManager()
			manager.documentACL = modelACLFixture(func(kb, doc string) (bool, error) {
				require.Equal(t, knowledge.KnowledgeBaseID, kb)
				require.Equal(t, knowledge.ID, doc)
				return allowed, nil
			})
			model := &dataAnalysisACLChat{
				scriptedChat: scriptedChat{replies: []string{
					`{"needs_analysis":true,"sql":"SELECT COUNT(*) AS total FROM dataset"}`,
				}},
				afterPlan: func() { allowed = !tc.revoke },
			}
			NewPluginDataAnalysis(
				manager, &stubModelService{model: model},
				&analysisStorageKBService{kb: &types.KnowledgeBase{ID: "kb", TenantID: 7}},
				&analysisStorageKnowledgeService{knowledge: knowledge},
				localFiles, nil, nil, db, nil,
			)
			turn := &types.ChatManage{}
			turn.SessionID = "table-acl-fixture"
			turn.Query = "count rows"
			turn.MergeResult = []*types.SearchResult{{
				KnowledgeID: knowledge.ID, KnowledgeBaseID: knowledge.KnowledgeBaseID,
				KnowledgeFilename: knowledge.FileName, ChunkType: string(types.ChunkTypeTableSummary),
			}}
			pluginErr := manager.Trigger(ctx, types.DATA_ANALYSIS, turn)
			require.Len(t, model.calls, tc.wantCalls)
			require.Nil(t, turn.DataAnalysisFailure)
			if allowed {
				require.Nil(t, pluginErr)
				require.Len(t, turn.MergeResult, 1)
				require.Equal(t, types.MatchTypeDataAnalysis, turn.MergeResult[0].MatchType)
				require.Equal(t, testKnowledgeID, turn.MergeResult[0].KnowledgeID)
			} else {
				require.NotNil(t, pluginErr)
				require.ErrorIs(t, pluginErr.Err, errModelDocumentAccess)
				require.Empty(t, turn.MergeResult)
			}
		})
	}
}

func TestQuickAnswerRechecksTableFailureSource(t *testing.T) {
	turn := &types.ChatManage{}
	turn.DataAnalysisFailure = &types.DataAnalysisFailure{
		FileName:       "fixture.csv",
		Reason:         "fixture error",
		DocumentSource: types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: testKnowledgeID},
	}
	allowed := true
	checker := modelACLFixture(func(kb, doc string) (bool, error) {
		require.Equal(t, "kb", kb)
		require.Equal(t, testKnowledgeID, doc)
		return allowed, nil
	})
	require.NoError(t, checkAnswerDocuments(t.Context(), turn, checker))
	allowed = false
	require.ErrorIs(t, checkAnswerDocuments(t.Context(), turn, checker), errModelDocumentAccess)
}
