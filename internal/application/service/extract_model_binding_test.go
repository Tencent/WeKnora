package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// graphBindingModelService captures which model id + fallback chain the graph
// task actually resolves, and what completion budget the extractor was given.
type graphBindingModelService struct {
	stubModelService
	gotID       string
	gotFallback []string
}

func (s *graphBindingModelService) GetChatModelWithFallback(
	ctx context.Context, id string, fallback []string,
) (chat.Chat, error) {
	s.gotID, s.gotFallback = id, fallback
	return s.chatModel, nil
}

type noopGraphEngine struct {
	interfaces.RetrieveGraphRepository
}

func (noopGraphEngine) AddGraph(context.Context, types.NameSpace, []*types.GraphData) error {
	return nil
}

// budgetSpyChat records the ChatOptions the extractor passes down.
type budgetSpyChat struct {
	graphReplyChat
	gotMaxTokens int
}

func (c *budgetSpyChat) Chat(
	ctx context.Context, msgs []chat.Message, opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	if opts != nil {
		c.gotMaxTokens = opts.MaxTokens
	}
	return c.graphReplyChat.Chat(ctx, msgs, opts)
}

// Graph extraction historically silently reused kb.SummaryModelID with no
// fallback chain. An explicit extract_config.model_id must win over the
// enqueue-time summary binding, carry its own fallback chain, and scale the
// output budget with the model's declared max output. Empty keeps the
// inherited summary binding (and its chain) for in-flight tasks.
func TestChunkExtractModelBinding(t *testing.T) {
	const validJSON = `[{"entity":"A","entity_attributes":["x"]}]`
	newPayload := func() *asynq.Task {
		raw, err := json.Marshal(types.ExtractChunkPayload{
			TenantID: 1, ChunkID: "c1", ModelID: "summary-model",
		})
		require.NoError(t, err)
		return asynq.NewTask(types.TypeChunkExtract, raw)
	}

	cases := []struct {
		name         string
		extractCfg   types.ExtractConfig
		wantID       string
		wantFallback []string
		wantBudget   int
	}{
		{
			name:         "empty binding inherits summary model and chain",
			extractCfg:   types.ExtractConfig{Enabled: true},
			wantID:       "summary-model",
			wantFallback: []string{"summary-backup"},
			wantBudget:   8192, // summary model declares no output limit
		},
		{
			name: "explicit binding wins with its own chain and adaptive budget",
			extractCfg: types.ExtractConfig{
				Enabled: true, ModelID: "graph-model",
				FallbackModelIDs: []string{"graph-backup"},
			},
			wantID:       "graph-model",
			wantFallback: []string{"graph-backup"},
			wantBudget:   16384, // half of the declared 32768
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spy := &budgetSpyChat{graphReplyChat: graphReplyChat{
				resp: &types.ChatResponse{Content: validJSON, FinishReason: "stop"},
			}}
			models := &graphBindingModelService{stubModelService: stubModelService{
				chatModel: spy,
				modelsByID: map[string]*types.Model{
					"graph-model": {
						ID: "graph-model", Type: types.ModelTypeKnowledgeQA,
						Parameters: types.ModelParameters{MaxOutputTokens: 32768},
					},
				},
			}}
			cfg := tc.extractCfg
			svc := &ChunkExtractService{
				template:     &types.PromptTemplateStructured{Description: "extract"},
				modelService: models,
				knowledgeBaseRepo: graphKBRepo{kb: &types.KnowledgeBase{
					ID: "kb1", ExtractConfig: &cfg,
					SummaryModelID:          "summary-model",
					SummaryFallbackModelIDs: []string{"summary-backup"},
				}},
				chunkRepo: graphChunkRepo{chunk: &types.Chunk{
					ID: "c1", KnowledgeBaseID: "kb1", Content: "A is x",
				}},
				graphEngine: noopGraphEngine{},
			}
			err := svc.Handle(context.Background(), newPayload())
			require.NoError(t, err)
			require.Equal(t, tc.wantID, models.gotID)
			require.Equal(t, tc.wantFallback, models.gotFallback)
			require.Equal(t, tc.wantBudget, spy.gotMaxTokens)
		})
	}
}
