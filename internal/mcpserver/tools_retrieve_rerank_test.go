package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func TestMCPSearchRerankDisabledByDefault(t *testing.T) {
	srv, _, _, ep := newDocumentSearchFixture(t)
	result, err := srv.handleSearchKnowledge(mcpCallContext(1, ep), mcp.CallToolRequest{
		Params: mcp.CallToolParams{Arguments: map[string]any{
			"query": "contract price", "knowledge_base_ids": []string{"Own"}, "limit": 1,
		}},
	})
	require.NoError(t, err)
	require.False(t, result.IsError)
	data := result.StructuredContent.(map[string]any)
	require.Len(t, data["results"], 1)
	require.JSONEq(t, `{"enabled":false,"applied":false,"outcome":"disabled"}`, jsonString(t, data["rerank"]))
	require.Contains(t, result.Content[0].(mcp.TextContent).Text, string(types.RerankOutcomeDisabled))
}

func jsonString(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

type endpointTestReranker struct {
	calls    int
	passages []string
	err      error
}

func (r *endpointTestReranker) GetModelID() string   { return "endpoint-model" }
func (r *endpointTestReranker) GetModelName() string { return "fixture" }
func (r *endpointTestReranker) Rerank(_ context.Context, _ string, passages []string) ([]rerank.RankResult, error) {
	r.calls++
	r.passages = append([]string(nil), passages...)
	if r.err != nil {
		return nil, r.err
	}
	var scores []rerank.RankResult
	for i, p := range passages {
		score := 0.1
		if strings.Contains(p, "doc-a") {
			score = 0.99
		}
		scores = append(scores, rerank.RankResult{Index: i, RelevanceScore: score})
	}
	return scores, nil
}

type endpointTestModels struct {
	interfaces.ModelService
	r             *endpointTestReranker
	lookupTenants []uint64
	loadTenants   []uint64
}

func (m *endpointTestModels) GetModelByID(ctx context.Context, id string) (*types.Model, error) {
	tenant := types.MustTenantIDFromContext(ctx)
	m.lookupTenants = append(m.lookupTenants, tenant)
	switch {
	case tenant == 1 && id == m.r.GetModelID():
		return &types.Model{ID: id, Type: types.ModelTypeRerank}, nil
	case tenant == 1 && id == "chat":
		return &types.Model{ID: id, Type: types.ModelTypeKnowledgeQA}, nil
	default:
		return nil, errors.New("model not visible")
	}
}

func (m *endpointTestModels) GetRerankModel(ctx context.Context, _ string) (rerank.Reranker, error) {
	m.loadTenants = append(m.loadTenants, types.MustTenantIDFromContext(ctx))
	return m.r, nil
}

func TestMCPSearchRerankExecution(t *testing.T) {
	for _, tc := range []struct {
		name, model, scope, outcome, wantDoc string
		fail, applied                        bool
		calls, candidates                    int
	}{
		{name: "default", scope: "Own", outcome: "disabled", wantDoc: "doc-b"},
		{
			name: "rank before limit", model: "endpoint-model", scope: "Own", outcome: "ok",
			wantDoc: "doc-a", applied: true, calls: 1, candidates: 2,
		},
		{
			name: "provider failure", model: "endpoint-model", scope: "Own", outcome: "model_error",
			wantDoc: "doc-b", fail: true, calls: 1, candidates: 2,
		},
		{name: "unavailable model", model: "missing", scope: "Own", outcome: "model_unavailable", wantDoc: "doc-b"},
		{name: "wrong model type", model: "chat", scope: "Own", outcome: "model_unavailable", wantDoc: "doc-b"},
		{
			name: "shared KB uses endpoint model", model: "endpoint-model", scope: "Shared", outcome: "ok",
			wantDoc: "doc-shared", applied: true, calls: 1, candidates: 1,
		},
		{name: "no candidates", model: "endpoint-model", scope: "Other", outcome: "no_candidates"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, kb, ep := newDocumentSearchFixture(t)
			srv.cfg.Conversation.EmbeddingTopK = 10
			srv.cfg.Conversation.KeywordThreshold = 0.1
			if tc.scope == "Other" {
				kb.rows = nil
			}
			ep.SearchRerankModelID = tc.model
			model := &endpointTestReranker{}
			if tc.fail {
				model.err = errors.New("private provider failure detail")
			}
			svc := &endpointTestModels{r: model}
			srv.modelService = svc
			// An external client's model ID cannot override the endpoint or enable a disabled model.
			args := map[string]any{
				"query": "contract price", "mode": "keyword", "limit": 1,
				"knowledge_base_ids": []string{tc.scope}, "model_id": "client-supplied",
			}
			req := mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: args}}
			result, err := srv.handleSearchKnowledge(mcpCallContext(1, ep), req)
			require.NoError(t, err)
			require.False(t, result.IsError, "%+v", result)
			data := result.StructuredContent.(map[string]any)
			expected := fmt.Sprintf(`{"enabled":%t,"applied":%t,"outcome":%q}`, tc.model != "", tc.applied, tc.outcome)
			require.JSONEq(t, expected, jsonString(t, data["rerank"]))
			text := result.Content[0].(mcp.TextContent).Text
			require.Contains(t, text, tc.outcome)
			require.NotContains(t, text, "private provider")
			require.NotContains(t, jsonString(t, data), "private provider")
			if tc.wantDoc != "" {
				rows := data["results"].([]map[string]any)
				require.Len(t, rows, 1)
				require.Equal(t, tc.wantDoc, rows[0]["knowledge_id"])
			} else {
				require.Empty(t, data["results"])
			}
			require.Equal(t, tc.calls, model.calls)
			require.Len(t, model.passages, tc.candidates)
			if tc.model == "" {
				require.Empty(t, svc.lookupTenants)
			} else {
				require.Equal(t, []uint64{1}, svc.lookupTenants)
			}
			if tc.model == "endpoint-model" {
				require.Equal(t, []uint64{1}, svc.loadTenants)
			} else {
				require.Empty(t, svc.loadTenants)
			}
		})
	}
}

func TestMCPGrepDoesNotUseEndpointReranker(t *testing.T) {
	srv, _, _, ep := newDocumentSearchFixture(t)
	ep.SearchRerankModelID = "endpoint-model"
	svc := &endpointTestModels{r: &endpointTestReranker{}}
	srv.modelService = svc
	args := map[string]any{"query": "contract", "knowledge_base_ids": []string{"Own"}}
	req := mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: args}}
	result, err := srv.handleGrepChunks(mcpCallContext(1, ep), req)
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.NotContains(t, result.StructuredContent, "rerank")
	require.Empty(t, svc.lookupTenants)
}
