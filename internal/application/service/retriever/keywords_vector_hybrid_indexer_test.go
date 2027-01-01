package retriever

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type capturingEmbedder struct {
	embedding.Embedder
	text       string
	batchTexts []string
}

func (e *capturingEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	e.text = text
	return []float32{1}, nil
}

func (e *capturingEmbedder) BatchEmbedWithPool(
	ctx context.Context,
	model embedding.Embedder,
	texts []string,
) ([][]float32, error) {
	e.batchTexts = append([]string(nil), texts...)
	embeddings := make([][]float32, len(texts))
	for i := range texts {
		embeddings[i] = []float32{1}
	}
	return embeddings, nil
}

type saveOnlyRepository struct {
	interfaces.RetrieveEngineRepository
}

func (r *saveOnlyRepository) Save(ctx context.Context, indexInfo *types.IndexInfo, params map[string]any) error {
	return nil
}

func (r *saveOnlyRepository) BatchSave(
	ctx context.Context,
	indexInfoList []*types.IndexInfo,
	params map[string]any,
) error {
	return nil
}

func TestIndexRemovesInlineImagePayloadBeforeEmbedding(t *testing.T) {
	ctx := context.Background()
	embedder := &capturingEmbedder{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: &saveOnlyRepository{}}
	payload := strings.Repeat("A", 300)
	content := "before <img src=\"data:image/png;base64," + payload + "\"> after"

	err := service.Index(ctx, embedder, &types.IndexInfo{
		Content:  content,
		SourceID: "source-1",
	}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("Index returned error: %v", err)
	}
	assertImagePayloadRemoved(t, embedder.text, payload)
}

func TestBatchIndexRemovesInlineImagePayloadBeforeEmbedding(t *testing.T) {
	ctx := context.Background()
	embedder := &capturingEmbedder{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: &saveOnlyRepository{}}
	payload := strings.Repeat("A", 300)
	content := "before ![chart](data:image/png;base64," + payload + ") after"

	err := service.BatchIndex(ctx, embedder, []*types.IndexInfo{{
		Content:  content,
		SourceID: "source-1",
	}}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("BatchIndex returned error: %v", err)
	}
	if len(embedder.batchTexts) != 1 {
		t.Fatalf("expected one embedding input, got %d", len(embedder.batchTexts))
	}
	assertImagePayloadRemoved(t, embedder.batchTexts[0], payload)
}

func TestBatchIndexTruncatesOversizedEmbeddingInput(t *testing.T) {
	ctx := context.Background()
	embedder := &capturingEmbedder{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: &saveOnlyRepository{}}

	err := service.BatchIndex(ctx, embedder, []*types.IndexInfo{{
		Content:  strings.Repeat("x", safetyMaxChars+10),
		SourceID: "source-1",
	}}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("BatchIndex returned error: %v", err)
	}
	if len(embedder.batchTexts) != 1 {
		t.Fatalf("expected one embedding input, got %d", len(embedder.batchTexts))
	}
	if got := len([]rune(embedder.batchTexts[0])); got > safetyMaxChars {
		t.Fatalf("embedding input length = %d, want <= %d", got, safetyMaxChars)
	}
}

type capturingBatchRepository struct {
	interfaces.RetrieveEngineRepository
	saved [][]string // per BatchSave call, the source IDs in that batch
}

func (r *capturingBatchRepository) BatchSave(
	_ context.Context,
	indexInfoList []*types.IndexInfo,
	_ map[string]any,
) error {
	ids := make([]string, 0, len(indexInfoList))
	for _, indexInfo := range indexInfoList {
		ids = append(ids, indexInfo.SourceID)
	}
	r.saved = append(r.saved, ids)
	return nil
}

// TestBatchIndexSkipsBlankEmbeddingInputs records that whitespace-only
// chunks are dropped before the embed call: embedding providers reject
// empty inputs or return fewer vectors for them, and one blank chunk
// failed the whole document with an opaque VECTORSTORE_WRITE_FAILED
// (#4199). A chunk that is only an inline image payload scrubs down to
// the "[image]" placeholder text and is NOT blank — it still embeds.
func TestBatchIndexSkipsBlankEmbeddingInputs(t *testing.T) {
	ctx := context.Background()
	embedder := &capturingEmbedder{}
	repo := &capturingBatchRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}

	imageOnly := `<img src="data:image/png;base64,` + strings.Repeat("A", 300) + `">`
	err := service.BatchIndex(ctx, embedder, []*types.IndexInfo{
		{Content: "alpha", SourceID: "s1"},
		{Content: "  \n\t ", SourceID: "s2"},
		{Content: imageOnly, SourceID: "s3"},
		{Content: "beta", SourceID: "s4"},
	}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("BatchIndex returned error: %v", err)
	}

	if got := strings.Join(embedder.batchTexts, ","); got != "alpha,[image],beta" {
		t.Fatalf("embedding inputs = %q, want [alpha [image] beta]", embedder.batchTexts)
	}
	// Alignment: saved rows must be exactly the embedded ones, in order.
	if len(repo.saved) != 1 {
		t.Fatalf("expected one save batch, got %d", len(repo.saved))
	}
	if got := strings.Join(repo.saved[0], ","); got != "s1,s3,s4" {
		t.Fatalf("saved source IDs = %q, want [s1 s3 s4]", repo.saved[0])
	}
}

func TestBatchIndexAllBlankInputsSucceedsWithNothingIndexed(t *testing.T) {
	ctx := context.Background()
	embedder := &capturingEmbedder{}
	repo := &capturingBatchRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}

	err := service.BatchIndex(ctx, embedder, []*types.IndexInfo{
		{Content: " ", SourceID: "s1"},
		{Content: "\t", SourceID: "s2"},
	}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("BatchIndex returned error: %v", err)
	}
	if len(embedder.batchTexts) != 0 || len(repo.saved) != 0 {
		t.Fatalf("all-blank input must not embed or save anything")
	}
}

func TestIndexSkipsBlankEmbeddingInput(t *testing.T) {
	ctx := context.Background()
	embedder := &capturingEmbedder{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: &saveOnlyRepository{}}

	err := service.Index(ctx, embedder, &types.IndexInfo{
		Content:  "   ",
		SourceID: "source-1",
	}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("Index returned error: %v", err)
	}
	if embedder.text != "" {
		t.Fatalf("blank input must not reach the embedding provider, got %q", embedder.text)
	}
}

func assertImagePayloadRemoved(t *testing.T, content string, payload string) {
	t.Helper()
	if strings.Contains(content, "data:image/png;base64") || strings.Contains(content, payload) {
		t.Fatalf("embedding input still contains inline image payload: %q", content)
	}
	if !strings.Contains(content, "before") || !strings.Contains(content, "after") {
		t.Fatalf("embedding input should preserve surrounding text, got %q", content)
	}
}

type capturingEstimateRepository struct {
	interfaces.RetrieveEngineRepository
	embeddingParams map[string][]float32
}

func (r *capturingEstimateRepository) EstimateStorageSize(
	_ context.Context,
	_ []*types.IndexInfo,
	params map[string]any,
) int64 {
	if m, ok := params["embedding"].(map[string][]float32); ok {
		r.embeddingParams = m
	}
	return 0
}

type fixedDimensionEmbedder struct {
	embedding.Embedder
	dimensions int
}

func (e *fixedDimensionEmbedder) GetDimensions() int { return e.dimensions }

// TestEstimateStorageSizeKeysEmbeddingMapBySourceID records that the
// estimation must key the placeholder embedding map by SourceID, the same
// key Index and BatchIndex use: backends look the vector up by SourceID,
// so a ChunkID key makes every row whose SourceID differs from its ChunkID
// (FAQ similar-question rows, generated-question rows) estimate as zero
// vector bytes, and rows sharing one ChunkID collapse into a single entry.
func TestEstimateStorageSizeKeysEmbeddingMapBySourceID(t *testing.T) {
	ctx := context.Background()
	embedder := &fixedDimensionEmbedder{dimensions: 1024}
	repo := &capturingEstimateRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}

	service.EstimateStorageSize(ctx, embedder, []*types.IndexInfo{
		{ChunkID: "chunk-1", SourceID: "chunk-1-0"},
		{ChunkID: "chunk-1", SourceID: "chunk-1-1"},
		{ChunkID: "chunk-2", SourceID: "chunk-2"},
	}, []types.RetrieverType{types.VectorRetrieverType})

	if len(repo.embeddingParams) != 3 {
		t.Fatalf("embedding map has %d entries, want 3 (one per SourceID)", len(repo.embeddingParams))
	}
	for _, want := range []string{"chunk-1-0", "chunk-1-1", "chunk-2"} {
		vec, ok := repo.embeddingParams[want]
		if !ok {
			gotKeys := make([]string, 0, len(repo.embeddingParams))
			for k := range repo.embeddingParams {
				gotKeys = append(gotKeys, k)
			}
			slices.Sort(gotKeys)
			t.Fatalf("embedding map missing SourceID key %q, got keys %v", want, gotKeys)
		}
		if len(vec) != 1024 {
			t.Fatalf("embedding for %q has %d dimensions, want 1024", want, len(vec))
		}
	}
	// The placeholder values are only read by the backends, so every entry
	// must share one backing slice instead of allocating a vector per row.
	first := repo.embeddingParams["chunk-1-0"]
	for _, key := range []string{"chunk-1-1", "chunk-2"} {
		if &repo.embeddingParams[key][0] != &first[0] {
			t.Fatalf("embedding for %q does not share the placeholder backing slice", key)
		}
	}
}
