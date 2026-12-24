package handler

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyKnowledgeBasePatchKeepsOmittedFields(t *testing.T) {
	name := "产品文档"
	kb := &types.KnowledgeBase{
		Name:        "旧名称",
		Description: "旧描述",
		ChunkingConfig: types.ChunkingConfig{
			ChunkSize:    512,
			ChunkOverlap: 50,
		},
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true, KeywordEnabled: true},
	}

	got, err := applyKnowledgeBasePatch(kb, PatchKnowledgeBaseRequest{Name: &name}, nil)
	require.NoError(t, err)
	assert.Equal(t, "产品文档", got.Name)
	assert.Equal(t, "旧描述", got.Description, "an omitted description stays")
	assert.Nil(t, got.Config)

	cleared := ""
	got, err = applyKnowledgeBasePatch(kb, PatchKnowledgeBaseRequest{Description: &cleared}, nil)
	require.NoError(t, err)
	assert.Equal(t, "旧名称", got.Name)
	assert.Empty(t, got.Description)

	blank := "  "
	_, err = applyKnowledgeBasePatch(kb, PatchKnowledgeBaseRequest{Name: &blank}, nil)
	require.Error(t, err)

	got, err = applyKnowledgeBasePatch(kb, PatchKnowledgeBaseRequest{}, map[string]json.RawMessage{
		"indexing_strategy": json.RawMessage(`{"wiki_enabled":true}`),
		"chunking_config":   json.RawMessage(`{"chunk_size":800}`),
	})
	require.NoError(t, err)
	require.NotNil(t, got.Config)
	require.NotNil(t, got.Config.IndexingStrategy)
	assert.True(t, got.Config.IndexingStrategy.VectorEnabled, "an omitted indexing flag stays on")
	assert.True(t, got.Config.IndexingStrategy.KeywordEnabled)
	assert.True(t, got.Config.IndexingStrategy.WikiEnabled)
	assert.False(t, got.Config.IndexingStrategy.GraphEnabled)
	assert.Equal(t, 800, got.Config.ChunkingConfig.ChunkSize)
	assert.Equal(t, 50, got.Config.ChunkingConfig.ChunkOverlap, "an omitted chunking field stays")
}

func TestFillOmittedIndexingFlagsKeepsDefaults(t *testing.T) {
	raw := []byte(`{"name":"产品文档","indexing_strategy":{"wiki_enabled":true}}`)
	kb := &types.KnowledgeBase{}
	require.NoError(t, decodeKnowledgeBaseCreate(raw, kb))
	assert.True(t, kb.IndexingStrategy.VectorEnabled)
	assert.True(t, kb.IndexingStrategy.KeywordEnabled)
	assert.True(t, kb.IndexingStrategy.WikiEnabled)
	assert.False(t, kb.IndexingStrategy.GraphEnabled)

	raw = []byte(`{"indexing_strategy":{"vector_enabled":false,"keyword_enabled":false,` +
		`"wiki_enabled":false,"graph_enabled":true}}`)
	explicit := &types.KnowledgeBase{}
	require.NoError(t, decodeKnowledgeBaseCreate(raw, explicit))
	assert.False(t, explicit.IndexingStrategy.VectorEnabled)
	assert.True(t, explicit.IndexingStrategy.GraphEnabled)
}

func TestKnowledgeBaseRerankThresholdEdits(t *testing.T) {
	zero, negative := 0.0, -0.3
	for _, tc := range []struct {
		edit      string
		present   bool
		threshold *float64
	}{
		{`{}`, false, nil},
		{`{"retrieval_config":null}`, true, nil},
		{`{"retrieval_config":{}}`, true, nil},
		{`{"retrieval_config":{"rerank_threshold":null}}`, true, nil},
		{`{"retrieval_config":{"rerank_threshold":0}}`, true, &zero},
		{`{"retrieval_config":{"rerank_threshold":-0.3}}`, true, &negative},
	} {
		t.Run(tc.edit, func(t *testing.T) {
			var put UpdateKnowledgeBaseRequest
			require.NoError(t, json.Unmarshal([]byte(`{"name":"kb","config":`+tc.edit+`}`), &put))
			var patch PatchKnowledgeBaseRequest
			var sections map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(tc.edit), &patch))
			require.NoError(t, json.Unmarshal([]byte(tc.edit), &sections))
			kb := &types.KnowledgeBase{Description: "keep", ChunkingConfig: types.ChunkingConfig{ChunkSize: 1024}}
			put.preserveOmittedSettings(kb)
			got, err := applyKnowledgeBasePatch(kb, patch, sections)
			require.NoError(t, err)
			if !tc.present {
				require.Nil(t, put.Config.RetrievalConfig)
				require.Nil(t, got.Config)
				return
			}
			require.Equal(t, "keep", put.Description)
			require.Equal(t, "keep", got.Description)
			require.Equal(t, 1024, put.Config.ChunkingConfig.ChunkSize)
			require.Equal(t, 1024, got.Config.ChunkingConfig.ChunkSize)
			want := &types.KnowledgeBaseRetrievalConfig{RerankThreshold: tc.threshold}
			require.Equal(t, want, put.Config.RetrievalConfig)
			require.NotNil(t, got.Config)
			require.Equal(t, want, got.Config.RetrievalConfig)
		})
	}
}

func TestKnowledgeBaseRerankThresholdAndExplicitChunkSize(t *testing.T) {
	var put UpdateKnowledgeBaseRequest
	const body = `{"description":"","config":{"chunking_config":{"chunk_size":512},` +
		`"retrieval_config":{"rerank_threshold":0.1}}}`
	require.NoError(t, json.Unmarshal([]byte(body), &put))
	put.preserveOmittedSettings(&types.KnowledgeBase{
		Description: "old", ChunkingConfig: types.ChunkingConfig{ChunkSize: 1024},
	})
	require.Empty(t, put.Description)
	require.Equal(t, 512, put.Config.ChunkingConfig.ChunkSize)
}

func TestKnowledgeBaseRetrievalRejectsUnsupportedFields(t *testing.T) {
	for _, raw := range []string{`{"rerank_top_k":5}`, `{"rerank_threshold":0.08,"typo":true}`} {
		section := `{"retrieval_config":` + raw + `}`
		require.ErrorContains(t, decodeKnowledgeBaseCreate([]byte(section), &types.KnowledgeBase{}), "rerank_threshold")
		var put UpdateKnowledgeBaseRequest
		require.ErrorContains(t, json.Unmarshal([]byte(`{"config":`+section+`}`), &put), "rerank_threshold")
		var patch PatchKnowledgeBaseRequest
		require.NoError(t, json.Unmarshal([]byte(section), &patch))
		sections := map[string]json.RawMessage{"retrieval_config": json.RawMessage(raw)}
		_, err := applyKnowledgeBasePatch(&types.KnowledgeBase{}, patch, sections)
		require.ErrorContains(t, err, "rerank_threshold")
	}
}

func TestKnowledgeBaseRetrievalDefaultsVisibleOnlyToOwner(t *testing.T) {
	var kb types.KnowledgeBase
	require.NoError(t, json.Unmarshal([]byte(`{"retrieval_config":{"rerank_threshold":0.08}}`), &kb))
	kb.TenantID = 1
	owner := buildKBResponse(&kb, types.StoreDisplay{}, 1, nil)
	shared := buildKBResponse(&kb, types.SharedStoreDisplay(), 2, nil)
	unbound := buildKBResponse(&kb, types.StoreDisplay{}, 2, nil)
	require.Contains(t, owner, "retrieval_config")
	require.NotContains(t, shared, "retrieval_config")
	require.NotContains(t, unbound, "retrieval_config")
}
