package tencentvectordb

import (
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/tencent/vectordatabase-sdk-go/tcvdbtext/encoder"
)

func TestSupportIncludesKeywordAndVectorRetrieval(t *testing.T) {
	repo := NewTencentVectorDBRetrieveEngineRepository(nil, "", nil)

	supports := repo.Support()

	assert.Contains(t, supports, types.KeywordsRetrieverType)
	assert.Contains(t, supports, types.VectorRetrieverType)
}

func TestToDocumentIncludesSparseVector(t *testing.T) {
	embedding := &vectorEmbedding{
		ID:              "chunk-1",
		Content:         "腾讯云向量数据库支持关键词检索",
		SourceID:        "source-1",
		SourceType:      int(types.ChunkSourceType),
		ChunkID:         "chunk-1",
		KnowledgeID:     "knowledge-1",
		KnowledgeBaseID: "kb-1",
		TagID:           "tag-1",
		Embedding:       []float32{0.1, 0.2},
		SparseVector: []encoder.SparseVecItem{
			{TermId: 10, Score: 0.3},
			{TermId: 20, Score: 0.7},
		},
		IsEnabled: true,
	}

	doc := toDocument(embedding)

	assert.Equal(t, embedding.ID, doc.Id)
	assert.Equal(t, embedding.Embedding, doc.Vector)
	assert.Equal(t, embedding.SparseVector, doc.SparseVector)
	assert.Equal(t, "腾讯云向量数据库支持关键词检索", doc.Fields[fieldContent].String())
	assert.Equal(t, uint64(1), doc.Fields[fieldIsEnabled].Uint64())
}

func TestBaseFilterBuildsTencentVectorDBCondition(t *testing.T) {
	repo := &repository{}

	filter, err := repo.baseFilter(types.RetrieveParams{
		KnowledgeBaseIDs:    []string{"kb-1"},
		KnowledgeIDs:        []string{"knowledge-1", "knowledge-2"},
		TagIDs:              []string{"tag-1"},
		ExcludeKnowledgeIDs: []string{"knowledge-9"},
		ExcludeChunkIDs:     []string{"chunk-9"},
	})
	assert.NoError(t, err)
	cond := filter.Cond()

	for _, want := range []string{
		"is_enabled=1",
		"knowledge_base_id in (\"kb-1\")",
		"knowledge_id in (\"knowledge-1\",\"knowledge-2\")",
		"tag_id in (\"tag-1\")",
		"knowledge_id not in (\"knowledge-9\")",
		"chunk_id not in (\"chunk-9\")",
	} {
		assert.True(t, strings.Contains(cond, want), "condition %q should contain %q", cond, want)
	}
}

func TestTencentVectorDBDefaultsToReplicaNumberOne(t *testing.T) {
	repo := NewTencentVectorDBRetrieveEngineRepository(nil, "", nil).(*repository)

	assert.Equal(t, 1, repo.replicasNum)
}

func TestTencentVectorDBUsesEnvReplicaNumber(t *testing.T) {
	t.Setenv(envTencentVectorDBReplicaNum, "0")
	repo := NewTencentVectorDBRetrieveEngineRepository(nil, "", nil).(*repository)

	assert.Equal(t, 0, repo.replicasNum)
}

func TestTencentVectorDBUsesPositiveEnvReplicaNumber(t *testing.T) {
	t.Setenv(envTencentVectorDBReplicaNum, "3")
	repo := NewTencentVectorDBRetrieveEngineRepository(nil, "", nil).(*repository)

	assert.Equal(t, 3, repo.replicasNum)
}

func TestTencentVectorDBUsesConfiguredReplicaNumber(t *testing.T) {
	t.Setenv(envTencentVectorDBReplicaNum, "0")
	repo := NewTencentVectorDBRetrieveEngineRepository(nil, "", &types.IndexConfig{
		ReplicaNumber: 2,
	}).(*repository)

	assert.Equal(t, 2, repo.replicasNum)
}

func TestCollectionNameUsesDimensionSuffixByDefault(t *testing.T) {
	repo := NewTencentVectorDBRetrieveEngineRepository(nil, "", nil).(*repository)

	assert.Equal(t, "weknora_embeddings_1024", repo.collectionName(1024))
	assert.True(t, repo.matchesCollection("weknora_embeddings_1024"))
	assert.False(t, repo.matchesCollection("weknora_embeddings"))
}

func TestCollectionNameRespectsExplicitCollectionName(t *testing.T) {
	repo := NewTencentVectorDBRetrieveEngineRepository(nil, "", &types.IndexConfig{
		CollectionName: "custom_collection",
	}).(*repository)

	assert.Equal(t, "custom_collection", repo.collectionName(1024))
	assert.True(t, repo.matchesCollection("custom_collection"))
	assert.False(t, repo.matchesCollection("custom_collection_1024"))
}

func TestCollectionAlreadyExistsErrorDetection(t *testing.T) {
	assert.True(t, isCollectionAlreadyExistsErr(errors.New("code: 15202, collection already exists")))
	assert.True(t, isCollectionAlreadyExistsErr(errors.New("Collection Already Exist")))
	assert.False(t, isCollectionAlreadyExistsErr(errors.New("permission denied")))
	assert.False(t, isCollectionAlreadyExistsErr(nil))
}

func TestInvalidVectorFilterIDs(t *testing.T) {
	repo := &repository{}
	for _, id := range []string{"", "non id", "quoted\"id", "escaped\\id", "id\n"} {
		_, err := repo.baseFilter(types.RetrieveParams{KnowledgeBaseIDs: []string{"valid", id}})
		assert.Error(t, err)
		assert.Error(t, repo.MoveKnowledgeIndices(t.Context(), id, "dest", "doc", nil, 42, ""))
		assert.Error(t, repo.DeleteByChunkIDList(t.Context(), []string{id}, 42, ""))
	}
}
