package retriever

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// replaceEngine stands in for a store. It notes the order it is asked to
// delete and save in and, like KeywordsVectorHybridRetrieveEngineService,
// asks its embedder for every text of the row list at once when it serves
// vector recall.
type replaceEngine struct {
	interfaces.RetrieveEngineService
	support   []types.RetrieverType
	deleteErr error
	calls     []string
	deleted   []string
	saved     int // rows of the last BatchIndex
	vectors   int // vectors the embedder returned for them
}

func (*replaceEngine) EngineType() types.RetrieverEngineType {
	return types.SQLiteRetrieverEngineType
}

func (e *replaceEngine) Support() []types.RetrieverType { return e.support }

func (e *replaceEngine) DeleteByChunkIDList(_ context.Context, ids []string, _ int, _ string) error {
	e.calls = append(e.calls, "delete")
	if e.deleteErr != nil {
		return e.deleteErr
	}
	e.deleted = append(e.deleted, ids...)
	return nil
}

func (e *replaceEngine) DeleteBySourceIDList(_ context.Context, ids []string, _ int, _ string) error {
	e.calls = append(e.calls, "delete-source")
	if e.deleteErr != nil {
		return e.deleteErr
	}
	e.deleted = append(e.deleted, ids...)
	return nil
}

func (e *replaceEngine) BatchIndex(
	ctx context.Context, model embedding.Embedder, items []*types.IndexInfo, retrieverTypes []types.RetrieverType,
) error {
	e.calls = append(e.calls, "index")
	e.saved = len(items)
	if slices.Contains(retrieverTypes, types.VectorRetrieverType) {
		texts := make([]string, len(items))
		for i, item := range items {
			texts[i] = item.Content
		}
		vectors, err := model.BatchEmbedWithPool(ctx, model, texts)
		if err != nil {
			return err
		}
		e.vectors = len(vectors)
	}
	return nil
}

// replaceEmbedder counts the calls made on the model itself. The precomputed
// embedder the engines receive answers from stored vectors and never reaches
// it.
type replaceEmbedder struct {
	embedding.Embedder
	err   error
	calls int
}

func (e *replaceEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	e.calls++
	if e.err != nil {
		return nil, e.err
	}
	vectors := make([][]float32, len(texts))
	for i := range vectors {
		vectors[i] = []float32{1}
	}
	return vectors, nil
}

func (*replaceEmbedder) GetDimensions() int { return 1 }

func compositeFor(engine *replaceEngine) *CompositeRetrieveEngine {
	return &CompositeRetrieveEngine{engineInfos: []*engineInfo{{
		retrieveEngine: engine,
		retrieverType:  engine.support,
	}}}
}

func replaceRows(contents ...string) []*types.IndexInfo {
	rows := make([]*types.IndexInfo, len(contents))
	for i, content := range contents {
		rows[i] = &types.IndexInfo{Content: content, SourceID: "row-" + strconv.Itoa(i), ChunkID: "chunk-1"}
	}
	return rows
}

func TestReplaceByChunkIDListEmbedsBeforeDelete(t *testing.T) {
	model := &replaceEmbedder{}
	engine := &replaceEngine{support: []types.RetrieverType{types.VectorRetrieverType}}

	err := compositeFor(engine).ReplaceByChunkIDList(
		context.Background(), model, []string{"c1", "c2"}, 1, "document",
		replaceRows("alpha", "   ", "gamma"))

	require.NoError(t, err)
	require.Equal(t, []string{"delete", "index"}, engine.calls)
	require.Equal(t, []string{"c1", "c2"}, engine.deleted)
	require.Equal(t, 1, model.calls, "the rows are embedded once, before anything is deleted")
	require.Equal(t, 2, engine.saved, "the blank row is dropped, as BatchIndex drops it")
	require.Equal(t, 2, engine.vectors, "every saved row arrives with its vector")
}

func TestReplaceByChunkIDListKeepsEntriesWhenEmbeddingFails(t *testing.T) {
	// A 4xx fails at once; a 5xx would only add the backoff sleeps before
	// the same return.
	model := &replaceEmbedder{err: &api.HTTPError{StatusCode: http.StatusBadRequest}}
	engine := &replaceEngine{support: []types.RetrieverType{types.VectorRetrieverType}}

	err := compositeFor(engine).ReplaceByChunkIDList(
		context.Background(), model, []string{"c1"}, 1, "document", replaceRows("alpha"))

	require.ErrorIs(t, err, ErrPermanentEmbedding)
	require.Equal(t, 1, model.calls)
	require.Empty(t, engine.calls, "nothing is deleted or saved")
}

func TestReplaceByChunkIDListOnKeywordOnlyEngineDoesNotEmbed(t *testing.T) {
	model := &replaceEmbedder{}
	engine := &replaceEngine{support: []types.RetrieverType{types.KeywordsRetrieverType}}

	err := compositeFor(engine).ReplaceByChunkIDList(
		context.Background(), model, []string{"c1"}, 1, "document",
		replaceRows("alpha", "   ", "gamma"))

	require.NoError(t, err)
	require.Equal(t, []string{"delete", "index"}, engine.calls)
	require.Zero(t, model.calls, "no engine serves vector recall, so nothing is embedded")
	require.Equal(t, 3, engine.saved, "a keyword engine keeps every row, blank ones included")
	require.Zero(t, engine.vectors)
}

func TestReplaceByChunkIDListWithoutRowsStillDeletes(t *testing.T) {
	// A window of chunks that are all disabled has nothing to index. The
	// entries they used to have must still go.
	model := &replaceEmbedder{}
	engine := &replaceEngine{support: []types.RetrieverType{types.VectorRetrieverType}}

	err := compositeFor(engine).ReplaceByChunkIDList(
		context.Background(), model, []string{"c1", "c2"}, 1, "document", nil)

	require.NoError(t, err)
	require.Zero(t, model.calls)
	require.Equal(t, []string{"delete", "index"}, engine.calls)
	require.Equal(t, []string{"c1", "c2"}, engine.deleted)
	require.Zero(t, engine.saved)
}

type hybridReplaceRepo struct {
	interfaces.RetrieveEngineRepository
	mu        sync.Mutex
	deleted   []string
	vectorsBy map[string][]float32
}

func (*hybridReplaceRepo) Support() []types.RetrieverType {
	return []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType}
}

func (r *hybridReplaceRepo) DeleteByChunkIDList(_ context.Context, ids []string, _ int, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deleted = append(r.deleted, ids...)
	return nil
}

func (r *hybridReplaceRepo) BatchSave(_ context.Context, list []*types.IndexInfo, params map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.vectorsBy == nil {
		r.vectorsBy = make(map[string][]float32)
	}
	embMap, _ := params["embedding"].(map[string][]float32)
	for _, info := range list {
		r.vectorsBy[info.SourceID] = embMap[info.SourceID]
	}
	return nil
}

type distinctVectorEmbedder struct {
	embedding.Embedder
	calls int
}

func (e *distinctVectorEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	e.calls++
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		n, _ := strconv.Atoi(text)
		vectors[i] = []float32{float32(n)}
	}
	return vectors, nil
}

func (*distinctVectorEmbedder) GetDimensions() int { return 1 }

func TestReplaceByChunkIDListHybridEngineMultiWindowAlignment(t *testing.T) {
	// Exercise the real KeywordsVectorHybridRetrieveEngineService across more
	// than replaceEmbedWindow (200) rows with blank rows interspersed so
	// precomputedEmbedder window slicing stays aligned end to end.
	rows := make([]*types.IndexInfo, 0, 210)
	for i := 1; i <= 205; i++ {
		if i == 50 || i == 201 {
			rows = append(rows, &types.IndexInfo{
				Content: "   ", SourceID: "blank-" + strconv.Itoa(i), ChunkID: "c1",
			})
		}
		rows = append(rows, &types.IndexInfo{
			Content: strconv.Itoa(i), SourceID: "row-" + strconv.Itoa(i), ChunkID: "c1",
		})
	}
	repo := &hybridReplaceRepo{}
	hybrid := NewKVHybridRetrieveEngine(repo, types.SQLiteRetrieverEngineType)
	composite := &CompositeRetrieveEngine{engineInfos: []*engineInfo{{
		retrieveEngine: hybrid,
		retrieverType:  []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType},
	}}}
	model := &distinctVectorEmbedder{}

	err := composite.ReplaceByChunkIDList(context.Background(), model, []string{"c1"}, 1, "document", rows)
	require.NoError(t, err)
	require.Equal(t, 2, model.calls, "205 non-blank rows span two 200-row embedding windows")
	require.Equal(t, []string{"c1"}, repo.deleted)
	require.Len(t, repo.vectorsBy, 205)
	for i := 1; i <= 205; i++ {
		require.Equal(t, []float32{float32(i)}, repo.vectorsBy["row-"+strconv.Itoa(i)], "row %d vector mismatch", i)
	}
}

func TestReplaceByChunkIDListDeleteFailureOnOneEngineStillWritesHealthyEngine(t *testing.T) {
	model := &replaceEmbedder{}
	healthy := &replaceEngine{support: []types.RetrieverType{types.KeywordsRetrieverType}}
	broken := &replaceEngine{
		support:   []types.RetrieverType{types.VectorRetrieverType},
		deleteErr: errors.New("vector store delete failed"),
	}
	composite := &CompositeRetrieveEngine{engineInfos: []*engineInfo{
		{retrieveEngine: healthy, retrieverType: healthy.support},
		{retrieveEngine: broken, retrieverType: broken.support},
	}}

	err := composite.ReplaceByChunkIDList(
		context.Background(), model, []string{"c1"}, 1, "document", replaceRows("alpha"))

	require.ErrorContains(t, err, "vector store delete failed")
	require.Equal(t, []string{"delete", "index"}, healthy.calls, "healthy engine still completes its replacement")
	require.Equal(t, 1, healthy.saved)
	require.Equal(t, []string{"delete"}, broken.calls)
}

func TestReplaceBySourceIDListEmbedsBeforeDelete(t *testing.T) {
	model := &replaceEmbedder{}
	engine := &replaceEngine{support: []types.RetrieverType{types.VectorRetrieverType}}

	err := compositeFor(engine).ReplaceBySourceIDList(
		context.Background(), model, []string{"row-0", "row-1"}, 1, "faq",
		replaceRows("alpha", "beta"))

	require.NoError(t, err)
	require.Equal(t, []string{"delete-source", "index"}, engine.calls,
		"only the listed source IDs are deleted, never the whole chunk")
	require.Equal(t, []string{"row-0", "row-1"}, engine.deleted)
	require.Equal(t, 1, model.calls, "the rows are embedded once, before anything is deleted")
	require.Equal(t, 2, engine.saved)
	require.Equal(t, 2, engine.vectors, "every saved row arrives with its vector")
}

func TestReplaceBySourceIDListKeepsEntriesWhenEmbeddingFails(t *testing.T) {
	model := &replaceEmbedder{err: &api.HTTPError{StatusCode: http.StatusBadRequest}}
	engine := &replaceEngine{support: []types.RetrieverType{types.VectorRetrieverType}}

	err := compositeFor(engine).ReplaceBySourceIDList(
		context.Background(), model, []string{"row-0"}, 1, "faq", replaceRows("alpha"))

	require.ErrorIs(t, err, ErrPermanentEmbedding)
	require.Equal(t, 1, model.calls)
	require.Empty(t, engine.calls, "nothing is deleted or saved")
}

func TestReplaceBySourceIDListDeleteFailureSkipsWrite(t *testing.T) {
	model := &replaceEmbedder{}
	engine := &replaceEngine{
		support:   []types.RetrieverType{types.VectorRetrieverType},
		deleteErr: errors.New("delete failed"),
	}

	err := compositeFor(engine).ReplaceBySourceIDList(
		context.Background(), model, []string{"row-0"}, 1, "faq", replaceRows("alpha"))

	require.Error(t, err)
	require.Equal(t, []string{"delete-source"}, engine.calls,
		"a failed delete does not write rows that would duplicate the old ones")
}
