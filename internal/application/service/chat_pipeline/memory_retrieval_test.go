package chatpipeline

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	documentaclnative "github.com/Tencent/WeKnora/internal/documentacl/native"
	documentaclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	documentaclstore "github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Phase two's claim is that memory changes what gets retrieved, not only what
// the answer prompt says. These tests hold the two places that has to be true:
// the query the retriever is given, and the order documents come back in.

type stubRetrievalMemory struct {
	stubMemoryService

	retrieval interfaces.RetrievalContext
	affinity  map[string]int
	askedFor  []string
}

func (s *stubRetrievalMemory) RetrievalContextFor(context.Context) interfaces.RetrievalContext {
	return s.retrieval
}

func (s *stubRetrievalMemory) DocumentAffinity(_ context.Context, ids []string) map[string]int {
	s.askedFor = ids
	return s.affinity
}

func TestWhoIsAskingReachesTheQueryRewriter(t *testing.T) {
	memoryService := &stubRetrievalMemory{
		retrieval: interfaces.RetrievalContext{
			Background:      "在做医学影像的后端",
			Interests:       []string{"医学影像分割"},
			Documents:       []string{"分割模型调参手册"},
			DocumentSources: []types.ToolDocumentSource{{KnowledgeBaseID: "kb", KnowledgeID: "doc"}},
			Items: []*types.MemoryItem{
				{ID: "m1", Kind: types.MemoryKindProfile, Content: "在做医学影像的后端"},
			},
		},
	}
	plugin := &PluginQueryUnderstand{
		memoryService: memoryService,
		config: &config.Config{Conversation: &config.ConversationConfig{
			RewritePromptSystem: "改写用户的问题。",
			RewritePromptUser:   "{{query}}",
		}},
	}

	chatManage := &types.ChatManage{}
	chatManage.Query = "分割怎么调参"

	_, userPrompt := plugin.buildPrompts(t.Context(), chatManage, nil)

	require.Contains(t, userPrompt, "在做医学影像的后端",
		"the same question means different things to different people, and only "+
			"the rewriter can act on that before retrieval runs")
	require.Contains(t, userPrompt, "医学影像分割")
	require.Contains(t, userPrompt, "分割模型调参手册")
	require.Contains(t, userPrompt, "分割怎么调参", "the question itself must survive")

	// Conditioning the rewriter is not a recall. The background is fed in
	// whole, relevant or not, so counting it as "memories this answer used"
	// would report unrelated memories on every single turn. That list is
	// MEMORY_RECALL's to build, from what the question actually matched.
	require.Empty(t, chatManage.UsedMemories)
}

func TestQueryRewriterIsUnchangedWithoutMemory(t *testing.T) {
	plugin := &PluginQueryUnderstand{
		memoryService: &stubRetrievalMemory{},
		config: &config.Config{Conversation: &config.ConversationConfig{
			RewritePromptSystem: "改写用户的问题。",
			RewritePromptUser:   "{{query}}",
		}},
	}
	chatManage := &types.ChatManage{}
	chatManage.Query = "分割怎么调参"

	_, userPrompt := plugin.buildPrompts(t.Context(), chatManage, nil)
	require.NotContains(t, userPrompt, "asker_background")
	require.Empty(t, chatManage.UsedMemories)
}

func TestFamiliarDocumentsRankHigher(t *testing.T) {
	memoryService := &stubRetrievalMemory{affinity: map[string]int{"doc-familiar": 8}}
	plugin := &PluginMemoryAffinity{memoryService: memoryService}

	chatManage := &types.ChatManage{
		PipelineState: types.PipelineState{RerankResult: []*types.SearchResult{
			{ID: "c1", KnowledgeID: "doc-stranger", Score: 0.80},
			{ID: "c2", KnowledgeID: "doc-familiar", Score: 0.78},
		}},
	}

	err := plugin.OnEvent(t.Context(), types.CHUNK_RERANK, chatManage, func() *PluginError {
		return nil
	})
	require.Nil(t, err)
	require.Equal(t, "c2", chatManage.RerankResult[0].ID,
		"between two comparable passages, prefer the document this person works from")
}

func TestAnUnrelatedDocumentIsNotDraggedToTheTop(t *testing.T) {
	// The signal is weak — it says the retriever kept picking a document, not
	// that the user found it useful — so it must never overturn a clear
	// relevance gap.
	memoryService := &stubRetrievalMemory{affinity: map[string]int{"doc-familiar": 1000}}
	plugin := &PluginMemoryAffinity{memoryService: memoryService}

	chatManage := &types.ChatManage{
		PipelineState: types.PipelineState{RerankResult: []*types.SearchResult{
			{ID: "c1", KnowledgeID: "doc-relevant", Score: 0.90},
			{ID: "c2", KnowledgeID: "doc-familiar", Score: 0.40},
		}},
	}

	err := plugin.OnEvent(t.Context(), types.CHUNK_RERANK, chatManage, func() *PluginError {
		return nil
	})
	require.Nil(t, err)
	require.Equal(t, "c1", chatManage.RerankResult[0].ID)
}

func TestRerankIsUntouchedWithoutAffinity(t *testing.T) {
	plugin := &PluginMemoryAffinity{memoryService: &stubRetrievalMemory{}}
	chatManage := &types.ChatManage{
		PipelineState: types.PipelineState{RerankResult: []*types.SearchResult{
			{ID: "c1", KnowledgeID: "doc-a", Score: 0.80},
			{ID: "c2", KnowledgeID: "doc-b", Score: 0.78},
		}},
	}
	err := plugin.OnEvent(t.Context(), types.CHUNK_RERANK, chatManage, func() *PluginError {
		return nil
	})
	require.Nil(t, err)
	require.Equal(t, 0.80, chatManage.RerankResult[0].Score)
	require.Equal(t, 0.78, chatManage.RerankResult[1].Score)
}

func TestMemoryDocumentSourcesAreRequiredAndRechecked(t *testing.T) {
	source := types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: "doc"}
	granted := true
	checker := historyChecker(func(_ context.Context, kb, doc string) (bool, error) {
		return granted && kb == "kb" && doc == "doc", nil
	})
	memory := &stubRetrievalMemory{retrieval: interfaces.RetrievalContext{Documents: []string{"fixture title"}}}
	plugin := &PluginQueryUnderstand{memoryService: memory}
	turn := &types.ChatManage{}
	require.Empty(t, plugin.memoryBackground(t.Context(), turn))
	mem := &stubRetrievalMemory{retrieval: interfaces.RetrievalContext{Background: "User prefers concise responses"}}
	require.Contains(
		t,
		(&PluginQueryUnderstand{memoryService: mem}).memoryBackground(t.Context(), turn),
		"concise responses",
	)
	require.Empty(t, answerDocumentProvenance(turn).Sources)
	memory.retrieval.DocumentSources = []types.ToolDocumentSource{source}
	require.Contains(t, plugin.memoryBackground(t.Context(), turn), "fixture title")
	require.NoError(t, checkAnswerDocuments(t.Context(), turn, checker))
	require.Equal(t, []types.ToolDocumentSource{source}, answerDocumentProvenance(turn).Sources)
	granted = false
	require.ErrorIs(t, checkAnswerDocuments(t.Context(), turn, checker), errModelDocumentAccess)
}

func verifiedNativeSQLiteChecker(t *testing.T) *documentaclnative.ContentAccess {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connection.Close()) })
	nativeDB, err := documentaclstore.ForNativeSQLite(db)
	require.NoError(t, err)
	authorizer := documentaclservice.New(documentaclstore.New(nativeDB), time.Now)
	return documentaclnative.NewContentAccess(nil, authorizer, nil)
}

func TestNativeSQLiteRewriterKeepsFamiliarTitles(t *testing.T) {
	checker := verifiedNativeSQLiteChecker(t)
	plugin := &PluginQueryUnderstand{
		memoryService: &stubRetrievalMemory{
			retrieval: interfaces.RetrievalContext{Documents: []string{"Operating guide"}},
		},
		documentACL: checker,
	}
	turn := &types.ChatManage{}
	require.Contains(t, plugin.memoryBackground(t.Context(), turn), "Operating guide")
	require.Empty(t, turn.MemoryDocumentSources)
	require.NoError(t, checkInputDocuments(t.Context(), turn, checker))
}

type captionMemoryMessages struct {
	interfaces.MessageService
	saved chan string
}

func (*captionMemoryMessages) GetMessage(context.Context, string, string) (*types.Message, error) {
	return &types.Message{Images: types.MessageImages{{URL: "fixture-image"}}}, nil
}

func (m *captionMemoryMessages) UpdateMessageImages(
	_ context.Context, _, _ string, images types.MessageImages,
) error {
	m.saved <- images[0].Caption
	return nil
}

func TestImageCaptionPersistenceRespectsDocumentACLMode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		native bool
		proof  *types.MessageDocumentProvenance
	}{
		{name: "verified SQLite with legacy history", native: true},
		{name: "ACL with document-backed history", proof: &types.MessageDocumentProvenance{
			Version: types.MessageDocumentSourceVersion,
			Sources: []types.ToolDocumentSource{{KnowledgeBaseID: "kb", KnowledgeID: "doc"}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var checker modelDocumentChecker = historyChecker(func(context.Context, string, string) (bool, error) {
				return true, nil
			})
			if tc.native {
				checker = verifiedNativeSQLiteChecker(t)
			}
			messages := &captionMemoryMessages{saved: make(chan string, 1)}
			reply := &types.ChatResponse{Content: `{"image_description":"fixture caption","intent":"kb_search"}`}
			plugin := &PluginQueryUnderstand{
				documentACL:    checker,
				messageService: messages,
				modelService:   &stubModelService{model: fixedChat{resp: reply}},
				config:         &config.Config{Conversation: &config.ConversationConfig{}},
			}
			turn := &types.ChatManage{}
			turn.SessionID, turn.UserMessageID = "session", "message"
			turn.Query, turn.Images = "Describe the image", []string{"fixture-image"}
			turn.ChatModelSupportsVision = true
			turn.History = []*types.History{{DocumentProvenance: tc.proof}}
			err := plugin.OnEvent(t.Context(), types.QUERY_UNDERSTAND, turn, func() *PluginError { return nil })
			require.Nil(t, err)
			require.Equal(t, "fixture caption", turn.ImageDescription)

			if tc.native {
				select {
				case caption := <-messages.saved:
					require.Equal(t, "fixture caption", caption)
				case <-time.After(time.Second):
					t.Fatal("native image caption was not persisted")
				}
				return
			}
			select {
			case <-messages.saved:
				t.Fatal("caption dependent on document permissions was persisted")
			case <-time.After(30 * time.Millisecond):
			}
		})
	}
}
