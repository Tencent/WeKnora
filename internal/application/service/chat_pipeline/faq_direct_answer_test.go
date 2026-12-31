package chatpipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// The direct-answer threshold is compared against the score before boosts,
// and the FAQ that cleared it is the one marked exact — not whichever FAQ
// happens to rank first after boosting.
func TestIntoChatMessage_ExactFAQUsesPreBoostScore(t *testing.T) {
	cm := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query: "refund policy",
			SummaryConfig: types.SummaryConfig{
				ContextTemplate: "{{contexts}}",
			},
		},
		PipelineState: types.PipelineState{
			MergeResult: []*types.SearchResult{
				{
					ID: "boosted", Content: "boosted but middling", ChunkType: string(types.ChunkTypeFAQ), Score: 1.02,
					Metadata: map[string]string{"composite_score": "0.8500"},
				},
				{
					ID: "strong", Content: "strong match", ChunkType: string(types.ChunkTypeFAQ), Score: 0.98,
					Metadata: map[string]string{"composite_score": "0.9300"},
				},
			},
		},
	}
	cm.FAQPriorityEnabled = true
	cm.FAQDirectAnswerThreshold = 0.9

	plugin := &PluginIntoChatMessage{}
	next := func() *PluginError { return nil }
	if err := plugin.OnEvent(context.Background(), types.INTO_CHAT_MESSAGE, cm, next); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(cm.UserContent, `id="FAQ-1" match="exact"`) {
		t.Fatalf("boosted FAQ below the threshold was marked exact: %s", cm.UserContent)
	}
	if !strings.Contains(cm.UserContent, `id="FAQ-2" match="exact"`) {
		t.Fatalf("the FAQ that cleared the threshold was not marked exact: %s", cm.UserContent)
	}
}

func TestDirectFAQReachesModelContext(t *testing.T) {
	for _, tt := range []struct {
		name       string
		enabled    bool
		threshold  float64
		wantDirect bool
		omitted    bool
	}{
		{"first qualifying FAQ, before boosts", true, 0.9, true, false},
		{"below threshold", true, 0.99, false, false},
		{"priority off", false, 0.9, false, false},
		{"selected answer unavailable", true, 0.9, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cm := &types.ChatManage{}
			cm.Query = "Can I return a sale item?"
			cm.SummaryConfig.ContextTemplate = "{{contexts}}"
			cm.FAQPriorityEnabled = tt.enabled
			cm.FAQDirectAnswerThreshold = tt.threshold
			cm.MergeResult = []*types.SearchResult{
				{
					ID: "policy-chunk", KnowledgeID: "terms-library", ChunkType: "text",
					Content: "Returns within 30 days", Score: 1,
				},
				{
					ID: "boosted", KnowledgeID: "faq-library", ChunkType: "faq",
					Content: "Standard returns", Score: 1.02,
					Metadata: map[string]string{"composite_score": "0.85"},
				},
				{
					ID: "sale-answer", KnowledgeID: "faq-library", ChunkType: "faq",
					Content: "Sale items are final", Score: 0.9,
				},
				{ID: "other", KnowledgeID: "faq-library", ChunkType: "faq", Content: "Exchanges", Score: 0.9},
			}
			// Rewritten results without verified citation bodies are omitted.
			cm.MergeResult[2].ContentRewritten = tt.omitted
			plugin := &PluginIntoChatMessage{}
			next := func() *PluginError { return nil }
			if err := plugin.OnEvent(t.Context(), types.INTO_CHAT_MESSAGE, cm, next); err != nil {
				t.Fatal(err)
			}
			messages, registry := prepareMessagesWithModelContext(t.Context(), cm)
			messages = registry.EncodeMessages(messages)
			body := messages[len(messages)-1].Content
			const marker = `role="direct_answer"`
			require.Contains(t, body, "Returns within 30 days")
			require.NotContains(t, body, "sale-answer")
			if !tt.wantDirect {
				require.NotContains(t, body, marker)
				require.NotContains(t, messages[0].Content, marker)
				return
			}
			handle := registry.ChunkHandle("sale-answer")
			require.NotEmpty(t, handle)
			require.Contains(t, messages[0].Content, marker)
			require.Equal(t, 1, strings.Count(body, marker))
			require.Regexp(t, `<chunk id="`+handle+`"[^>]*`+marker, body)
			require.Contains(t, body, "Sale items are final")
		})
	}
}
