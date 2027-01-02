package retriever

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	ollamaapi "github.com/ollama/ollama/api"
	"github.com/panjf2000/ants/v2"
)

// The fake refuses to embed the next window before the previous one is saved.
// A distinct vector per input also catches offsets accidentally reused across windows.
type windowEmbedder struct {
	embedding.Embedder
	repo      *windowRepository
	calls     int
	failCall  int
	failUntil int
	err       error
	short     bool
}

func (e *windowEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	e.calls++
	if (e.failCall > 0 && e.calls >= e.failCall) || (e.failUntil > 0 && e.calls <= e.failUntil) {
		return nil, e.err
	}
	return []float32{1}, nil
}

func (e *windowEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	e.calls++
	if (e.failCall > 0 && e.calls >= e.failCall) || (e.failUntil > 0 && e.calls <= e.failUntil) {
		return nil, e.err
	}
	e.repo.mu.Lock()
	saved := e.repo.saved
	e.repo.mu.Unlock()
	if saved != e.repo.expectedSaved {
		return nil, fmt.Errorf("embedded next window before saving the previous one: saved %d, want %d",
			saved, e.repo.expectedSaved)
	}
	if len(texts) > 200 {
		return nil, fmt.Errorf("unbounded embedding request: %d inputs", len(texts))
	}
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		n, err := strconv.Atoi(text)
		if err != nil {
			return nil, err
		}
		vectors[i] = []float32{float32(n)}
	}
	e.repo.expectedSaved += len(texts)
	if e.short {
		return vectors[:len(vectors)-1], nil
	}
	return vectors, nil
}

type windowRepository struct {
	saveOnlyRepository
	mu            sync.Mutex
	saved         int
	expectedSaved int
	seen          map[string]bool
	err           error
	cancel        context.CancelFunc
}

func (r *windowRepository) BatchSave(_ context.Context, rows []*types.IndexInfo, params map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	vectors := params["embedding"].(map[string][]float32)
	for _, row := range rows {
		n, _ := strconv.Atoi(row.Content)
		vector := vectors[row.SourceID]
		if len(vector) != 1 || vector[0] != float32(n) {
			return fmt.Errorf("wrong vector for %s: %v", row.SourceID, vector)
		}
		if r.seen[row.SourceID] {
			return fmt.Errorf("duplicate save: %s", row.SourceID)
		}
		r.seen[row.SourceID] = true
	}
	r.saved += len(rows)
	if r.cancel != nil {
		r.cancel()
	}
	return nil
}

func windowRows(n int) []*types.IndexInfo {
	rows := make([]*types.IndexInfo, n)
	for i := range rows {
		rows[i] = &types.IndexInfo{SourceID: fmt.Sprintf("source-%d", i), Content: strconv.Itoa(i)}
	}
	return rows
}

func TestBatchIndexEmbedsAndSavesBoundedWindows(t *testing.T) {
	for _, count := range []int{0, 1, 40, 200, 201, 437} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			repo := &windowRepository{seen: map[string]bool{}}
			model := &windowEmbedder{repo: repo}
			service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
			err := service.BatchIndex(context.Background(), model, windowRows(count),
				[]types.RetrieverType{types.VectorRetrieverType})
			if err != nil {
				t.Fatal(err)
			}
			if repo.saved != count || len(repo.seen) != count {
				t.Fatalf("saved %d rows (%d distinct), want %d", repo.saved, len(repo.seen), count)
			}
			if model.calls != (count+199)/200 {
				t.Fatalf("got %d embedding windows for %d rows", model.calls, count)
			}
		})
	}
}

func TestBatchIndexStopsAfterWindowSaveFailure(t *testing.T) {
	want := errors.New("save failed")
	repo := &windowRepository{seen: map[string]bool{}, err: want}
	model := &windowEmbedder{repo: repo}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	err := service.BatchIndex(context.Background(), model, windowRows(437),
		[]types.RetrieverType{types.VectorRetrieverType})
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
	if model.calls != 1 {
		t.Fatalf("continued embedding after save failure: %d calls", model.calls)
	}
}

func TestBatchIndexStopsBeforeNextWindowOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo := &windowRepository{seen: map[string]bool{}, cancel: cancel}
	model := &windowEmbedder{repo: repo}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	err := service.BatchIndex(ctx, model, windowRows(437), []types.RetrieverType{types.VectorRetrieverType})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want cancellation", err)
	}
	if model.calls != 1 {
		t.Fatalf("continued embedding after cancellation: %d calls", model.calls)
	}
}

func TestBatchIndexKeepsEarlierWindowsOnEmbeddingFailure(t *testing.T) {
	want := errors.New("embedding failed")
	repo := &windowRepository{seen: map[string]bool{}}
	model := &windowEmbedder{repo: repo, failCall: 2, err: want}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	err := service.BatchIndex(context.Background(), model, windowRows(437),
		[]types.RetrieverType{types.VectorRetrieverType})
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
	if repo.saved != 200 {
		t.Fatalf("saved %d rows, want first window only", repo.saved)
	}
}

func TestBatchIndexVectorsPreservesPrecomputedWindows(t *testing.T) {
	repositories := []*windowRepository{
		{seen: map[string]bool{}},
		{seen: map[string]bool{}},
	}
	engine := &CompositeRetrieveEngine{}
	for _, repo := range repositories {
		engine.engineInfos = append(engine.engineInfos, &engineInfo{
			retrieveEngine: &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo},
			retrieverType:  []types.RetrieverType{types.VectorRetrieverType},
		})
	}
	rows := windowRows(437)
	vectors := make([][]float32, len(rows))
	for i := range vectors {
		vectors[i] = []float32{float32(i)}
	}
	// A nil model proves that precomputed image vectors never call the text model.
	if err := engine.BatchIndexVectors(context.Background(), nil, rows, vectors); err != nil {
		t.Fatal(err)
	}
	for _, repo := range repositories {
		if repo.saved != len(rows) {
			t.Fatalf("saved %d rows, want %d", repo.saved, len(rows))
		}
	}
}

func TestBatchIndexRejectsIncompleteWindowVectorsBeforeSaving(t *testing.T) {
	repo := &windowRepository{seen: map[string]bool{}}
	model := &windowEmbedder{repo: repo, short: true}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	err := service.BatchIndex(context.Background(), model, windowRows(201),
		[]types.RetrieverType{types.VectorRetrieverType})
	if err == nil || !strings.Contains(err.Error(), "199 embeddings for 200 inputs") {
		t.Fatalf("got %v, want embedding count error", err)
	}
	if repo.saved != 0 || model.calls != 1 {
		t.Fatalf("saved %d rows with %d model calls after incomplete vectors", repo.saved, model.calls)
	}
}

func TestBatchIndexStopsRetryOnPermanentEmbeddingErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{
			name:       "400 bad request",
			err:        &api.HTTPError{StatusCode: http.StatusBadRequest, Body: "bad input"},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "401 unauthorized",
			err:        &api.HTTPError{StatusCode: http.StatusUnauthorized, Body: "invalid key"},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "403 forbidden",
			err:        &api.HTTPError{StatusCode: http.StatusForbidden, Body: "access denied"},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "404 not found",
			err:        &api.HTTPError{StatusCode: http.StatusNotFound, Body: "model missing"},
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "410 gone",
			err:        &api.HTTPError{StatusCode: http.StatusGone, Body: "model retired"},
			wantStatus: http.StatusGone,
		},
		{
			name:       "wrapped 410 gone",
			err:        fmt.Errorf("provider: %w", &api.HTTPError{StatusCode: http.StatusGone, Body: "retired"}),
			wantStatus: http.StatusGone,
		},
		{
			name:       "422 unprocessable",
			err:        &api.HTTPError{StatusCode: http.StatusUnprocessableEntity, Body: "invalid"},
			wantStatus: http.StatusUnprocessableEntity,
		},
		{
			name: "ollama 400 status error",
			err: fmt.Errorf("ollama: %w", ollamaapi.StatusError{
				StatusCode:   http.StatusBadRequest,
				ErrorMessage: "bad model",
			}),
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "ollama 401 authorization error",
			err: fmt.Errorf("ollama: %w", ollamaapi.AuthorizationError{
				StatusCode: http.StatusUnauthorized,
				Status:     "401 Unauthorized",
			}),
			wantStatus: http.StatusUnauthorized,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &windowRepository{seen: map[string]bool{}}
			model := &windowEmbedder{repo: repo, failCall: 1, err: tc.err}
			service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}

			err := service.BatchIndex(
				context.Background(), model, windowRows(1), []types.RetrieverType{types.VectorRetrieverType},
			)
			if !errors.Is(err, ErrPermanentEmbedding) {
				t.Fatalf("got %v, want ErrPermanentEmbedding", err)
			}
			gotStatus, ok := embeddingHTTPStatus(err)
			if !ok || gotStatus != tc.wantStatus {
				t.Fatalf("got status=(%d,%v), want %d", gotStatus, ok, tc.wantStatus)
			}
			if model.calls != 1 {
				t.Fatalf("expected 1 attempt, got %d", model.calls)
			}
			if repo.saved != 0 {
				t.Fatalf("expected 0 saved rows, got %d", repo.saved)
			}
		})
	}
}

func TestBatchIndexRetriesTransientEmbeddingErrors(t *testing.T) {
	for _, status := range []int{
		http.StatusRequestTimeout,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusServiceUnavailable,
	} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			repo := &windowRepository{seen: map[string]bool{}}
			model := &windowEmbedder{
				repo:      repo,
				failUntil: 1,
				err:       &api.HTTPError{StatusCode: status, Body: "try again"},
			}
			service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}

			err := service.BatchIndex(
				context.Background(), model, windowRows(1), []types.RetrieverType{types.VectorRetrieverType},
			)
			if err != nil {
				t.Fatalf("BatchIndex failed on recoverable HTTP %d: %v", status, err)
			}
			if model.calls != 2 {
				t.Fatalf("expected 2 attempts for transient HTTP %d, got %d", status, model.calls)
			}
			if repo.saved != 1 {
				t.Fatalf("expected 1 saved row, got %d", repo.saved)
			}
		})
	}
}

func TestIndexWrapsPermanentEmbeddingErrors(t *testing.T) {
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: &saveOnlyRepository{}}
	row := &types.IndexInfo{Content: "hello", SourceID: "source-1"}

	permanentModel := &windowEmbedder{failCall: 1, err: &api.HTTPError{StatusCode: http.StatusGone, Body: "retired"}}
	err := service.Index(context.Background(), permanentModel, row, []types.RetrieverType{types.VectorRetrieverType})
	if !errors.Is(err, ErrPermanentEmbedding) {
		t.Fatalf("got %v, want ErrPermanentEmbedding", err)
	}
	var httpErr *api.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusGone {
		t.Fatalf("expected wrapped HTTP 410, got %v", err)
	}

	transientModel := &windowEmbedder{failCall: 1, err: &api.HTTPError{StatusCode: http.StatusServiceUnavailable}}
	err = service.Index(context.Background(), transientModel, row, []types.RetrieverType{types.VectorRetrieverType})
	if errors.Is(err, ErrPermanentEmbedding) {
		t.Fatalf("transient 503 must not wrap ErrPermanentEmbedding: %v", err)
	}
}

func TestBatchIndexStopsRetryOnDeterministicOllamaSizeError(t *testing.T) {
	repo := &windowRepository{seen: map[string]bool{}}
	model := &windowEmbedder{
		repo:     repo,
		failCall: 1,
		err: fmt.Errorf("ollama: %w", ollamaapi.StatusError{
			StatusCode: http.StatusInternalServerError,
			ErrorMessage: "input (2196 tokens) is too large to process. " +
				"increase the physical batch size (current batch size: 2048)",
		}),
	}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}

	err := service.BatchIndex(
		context.Background(), model, windowRows(1), []types.RetrieverType{types.VectorRetrieverType},
	)
	if !errors.Is(err, ErrPermanentEmbedding) {
		t.Fatalf("got %v, want ErrPermanentEmbedding", err)
	}
	if model.calls != 1 {
		t.Fatalf("expected 1 attempt, got %d", model.calls)
	}
	if repo.saved != 0 {
		t.Fatalf("expected 0 saved rows, got %d", repo.saved)
	}
}

type lateOversizeEmbedder struct {
	pooler embedding.EmbedderPooler
	mu     sync.Mutex
	calls  [][]string
	failOn string
}

func (e *lateOversizeEmbedder) Embed(context.Context, string) ([]float32, error) {
	return nil, errors.New("unexpected Embed call")
}

func (e *lateOversizeEmbedder) BatchEmbed(_ context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	e.calls = append(e.calls, append([]string(nil), texts...))
	e.mu.Unlock()
	for _, text := range texts {
		if strings.Contains(text, e.failOn) {
			return nil, fmt.Errorf("provider rejected input: %w", embedding.ErrEmbeddingInputTooLarge)
		}
	}
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{1}
	}
	return out, nil
}

func (e *lateOversizeEmbedder) BatchEmbedWithPool(
	ctx context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	return e.pooler.BatchEmbedWithPool(ctx, e, texts)
}

func (e *lateOversizeEmbedder) GetModelName() string { return "late-oversize" }
func (e *lateOversizeEmbedder) GetDimensions() int   { return 1 }
func (e *lateOversizeEmbedder) GetModelID() string   { return "late-oversize" }

func TestBatchEmbedDoesNotReplayTimedOutOverBudgetInput(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	secutils.ResetSSRFWhitelistForTest()
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)
	t.Setenv("BATCH_EMBED_SIZE", "2")
	pool, err := ants.NewPool(1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Release)

	var mu sync.Mutex
	var calls []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		calls = append(calls, len(body.Input))
		mu.Unlock()
		if len(body.Input) == 2 {
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1]},{"index":1,"embedding":[2]}]}`))
			return
		}
		// The runner logged a size error but never sent HTTP headers.
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	model, err := embedding.NewEmbedder(embedding.Config{
		Source: types.ModelSourceRemote, Provider: "generic", ModelName: "bge-m3",
		BaseURL: server.URL + "/v1", ExtraConfig: map[string]string{"max_batch_tokens": "1600"},
		Spec: &types.ModelSpecOverride{Compat: map[string]any{"request_timeout_seconds": 1}},
	}, embedding.NewBatchEmbedder(pool), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err = batchEmbedWithBackoff(ctx, model, []string{"first", "second", strings.Repeat("中", 2200)})
	if ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrPermanentEmbedding) ||
		!strings.Contains(err.Error(), "embedding input 2") {
		t.Errorf("expected a single-input timeout at index 2, parent=%v, got %v", ctx.Err(), err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 || calls[0] != 2 || calls[1] != 1 {
		t.Errorf("expected one normal batch and one isolated input, got %v", calls)
	}
}

func TestBatchEmbedWithBackoffStopsOnLateDeterministicSizeError(t *testing.T) {
	t.Setenv("BATCH_EMBED_SIZE", "2")
	pool, err := ants.NewPool(1)
	if err != nil {
		t.Fatalf("new pool: %v", err)
	}
	t.Cleanup(pool.Release)
	model := &lateOversizeEmbedder{
		pooler: embedding.NewBatchEmbedder(pool),
		failOn: "oversized-third",
	}

	_, err = batchEmbedWithBackoff(context.Background(), model, []string{"first", "second", "oversized-third"})
	if err == nil {
		t.Fatal("expected size failure")
	}
	if !errors.Is(err, ErrPermanentEmbedding) {
		t.Fatalf("got %v, want ErrPermanentEmbedding", err)
	}
	if !strings.Contains(err.Error(), "embedding input 2") {
		t.Fatalf("error must report original input index 2: %v", err)
	}
	if strings.Contains(err.Error(), "embedding input 0") {
		t.Fatalf("error must not report chunk-local input index 0: %v", err)
	}

	model.mu.Lock()
	defer model.mu.Unlock()
	if len(model.calls) != 2 {
		t.Fatalf("expected one attempt per count chunk (2 calls), got %d: %v", len(model.calls), model.calls)
	}
	if len(model.calls[0]) != 2 || len(model.calls[1]) != 1 {
		t.Fatalf("unexpected chunk calls: %v", model.calls)
	}
}
