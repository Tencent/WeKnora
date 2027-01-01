package retriever

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/utils"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	ollamaapi "github.com/ollama/ollama/api"
	"golang.org/x/sync/errgroup"
)

// safetyMaxChars is an absolute upper bound for any single embedding input.
// Beyond this we truncate (with a warning) instead of blindly forwarding to
// the embedding API, which would either error out or silently truncate in a
// model-specific way. Set well above any current chunkSize budget so it only
// kicks in for genuinely pathological inputs.
const safetyMaxChars = 20000

// embedRetryAttempts and embedRetryBaseDelay control the exponential backoff
// applied to BatchEmbedWithPool calls.
const (
	embedRetryAttempts  = 5
	embedRetryBaseDelay = 200 * time.Millisecond
)

var embeddingImagePayloadPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?is)<img\b[^>]*\bsrc=["']\s*data:image/[a-z0-9.+-]+;base64,[^"']+["'][^>]*>`),
	regexp.MustCompile(`(?is)!\[[^\]]*\]\(\s*data:image/[a-z0-9.+-]+;base64,[^)]+\)`),
	regexp.MustCompile(`(?i)data:image/[a-z0-9.+-]+;base64,[a-z0-9+/=]{200,}`),
	regexp.MustCompile(`(?i)data:[a-z0-9.+/-]+;base64,[a-z0-9+/=]{200,}`),
}

// KeywordsVectorHybridRetrieveEngineService implements a hybrid retrieval engine
// that supports both keyword-based and vector-based retrieval
type KeywordsVectorHybridRetrieveEngineService struct {
	indexRepository interfaces.RetrieveEngineRepository
	engineType      types.RetrieverEngineType
}

// NewKVHybridRetrieveEngine creates a new instance of the hybrid retrieval engine
// KV stands for KeywordsVector
func NewKVHybridRetrieveEngine(indexRepository interfaces.RetrieveEngineRepository,
	engineType types.RetrieverEngineType,
) interfaces.RetrieveEngineService {
	return &KeywordsVectorHybridRetrieveEngineService{indexRepository: indexRepository, engineType: engineType}
}

// EngineType returns the type of the retrieval engine
func (v *KeywordsVectorHybridRetrieveEngineService) EngineType() types.RetrieverEngineType {
	return v.engineType
}

// Retrieve performs retrieval based on the provided parameters
func (v *KeywordsVectorHybridRetrieveEngineService) Retrieve(ctx context.Context,
	params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	return v.indexRepository.Retrieve(ctx, params)
}

// Index creates embeddings for the content and saves it to the repository
// if vector retrieval is enabled in the retriever types
func (v *KeywordsVectorHybridRetrieveEngineService) Index(ctx context.Context,
	embedder embedding.Embedder, indexInfo *types.IndexInfo, retrieverTypes []types.RetrieverType,
) error {
	params := make(map[string]any)
	embeddingMap := make(map[string][]float32)
	if slices.Contains(retrieverTypes, types.VectorRetrieverType) {
		embeddingInput := sanitizeForEmbedding(ctx, indexInfo.Content)
		if strings.TrimSpace(embeddingInput) == "" {
			logger.Warnf(ctx, "skipping blank embedding input, source_id=%s chunk_id=%s",
				indexInfo.SourceID, indexInfo.ChunkID)
			return nil
		}
		embedding, err := embedder.Embed(ctx, embeddingInput)
		if err != nil {
			if isPermanentEmbeddingError(err) {
				return fmt.Errorf("%w: %w", ErrPermanentEmbedding, err)
			}
			return err
		}
		if !usableEmbedding(embedding) {
			logger.Warnf(ctx, "retriever: embed returned an unusable vector, source_id=%s chunk_id=%s",
				indexInfo.SourceID, indexInfo.ChunkID)
			return fmt.Errorf("embedding model returned an unusable vector for chunk %s", indexInfo.ChunkID)
		}
		embeddingMap[indexInfo.SourceID] = embedding
	}
	params["embedding"] = embeddingMap
	return v.indexRepository.Save(ctx, indexInfo, params)
}

// BatchIndex creates embeddings for multiple content items and saves them to the repository
// in batches for efficiency. Uses concurrent batch saving to improve performance.
func (v *KeywordsVectorHybridRetrieveEngineService) BatchIndex(ctx context.Context,
	embedder embedding.Embedder, indexInfoList []*types.IndexInfo, retrieverTypes []types.RetrieverType,
) error {
	if len(indexInfoList) == 0 {
		return nil
	}

	if slices.Contains(retrieverTypes, types.VectorRetrieverType) {
		const (
			batchSize      = 40
			maxConcurrency = 5
			windowSize     = batchSize * maxConcurrency
		)
		// Image indexing supplies vectors in the original row order. Validate
		// the full list before any writes, then give each window its own view;
		// the same precomputed embedder may be shared by multiple engines.
		precomputed, isPrecomputed := embedder.(*precomputedEmbedder)
		if isPrecomputed {
			if _, err := precomputed.take(len(indexInfoList)); err != nil {
				return err
			}
		} else {
			// A blank chunk would make the embedding provider reject the whole
			// batch or return fewer vectors. Dropping them keeps the vector
			// list aligned with indexInfoList; precomputed image vectors skip
			// the filter because their rows are already paired with vectors.
			indexInfoList = filterEmbeddable(ctx, indexInfoList)
			if len(indexInfoList) == 0 {
				return nil
			}
		}

		// Bound both embedding inputs and returned vectors, not just DB write
		// concurrency. Finish saving a window before embedding the next one so
		// text indexing does not retain every generated vector at once.
		for start := 0; start < len(indexInfoList); start += windowSize {
			if err := ctx.Err(); err != nil {
				return err
			}
			end := min(start+windowSize, len(indexInfoList))
			window := indexInfoList[start:end]
			contentList := make([]string, len(window))
			for i, indexInfo := range window {
				contentList[i] = sanitizeForEmbedding(ctx, indexInfo.Content)
			}
			windowEmbedder := embedder
			if isPrecomputed {
				windowEmbedder = &precomputedEmbedder{
					Embedder: precomputed.Embedder,
					vectors:  precomputed.vectors[start:end],
				}
			}
			embeddings, err := batchEmbedWithBackoff(ctx, windowEmbedder, contentList)
			if err != nil {
				return err
			}
			if len(embeddings) != len(window) {
				return fmt.Errorf("embedding model returned %d embeddings for %d inputs", len(embeddings), len(window))
			}
			// Retry the window once before giving up on any row: a one-off bad
			// reply should not cost the chunk its vector. Precomputed image
			// vectors are fixed input, not a provider reply, so they skip this.
			if !isPrecomputed {
				if unusable := countUnusableEmbeddings(embeddings); unusable > 0 {
					logger.Warnf(ctx,
						"retriever: %d/%d embeddings in this window are unusable; retrying the window once",
						unusable, len(window))
					if retry, retryErr := batchEmbedWithBackoff(ctx, windowEmbedder, contentList); retryErr != nil {
						logger.Warnf(ctx,
							"retriever: retrying the window failed, keeping the first answer: %v", retryErr)
					} else if len(retry) != len(window) {
						logger.Warnf(ctx,
							"retriever: retry returned %d embeddings for %d inputs, keeping the first answer",
							len(retry), len(window))
					} else {
						embeddings = retry
					}
				}
			}
			usable := make([]bool, len(window))
			usableCount := 0
			for i, vec := range embeddings {
				if usableEmbedding(vec) {
					usable[i] = true
					usableCount++
				}
			}
			if usableCount < len(window) {
				// Rows whose vector is still unusable after the retry are saved
				// without one where the store supports it, so keyword retrieval
				// still finds their text; other stores keep skipping them. One
				// bad reply must not fail (and re-run) the whole window.
				typeCasted, canVectorless := v.indexRepository.(interfaces.VectorlessIndexRepository)
				if canVectorless && typeCasted.SupportsVectorlessIndex() {
					withoutVector := make([][]float32, len(window))
					for i := range window {
						if usable[i] {
							withoutVector[i] = embeddings[i]
							continue
						}
						logger.Warnf(ctx,
							"retriever: saving chunk without a vector after a retry, source_id=%s chunk_id=%s",
							window[i].SourceID, window[i].ChunkID)
					}
					embeddings = withoutVector
				} else {
					if usableCount == 0 {
						return fmt.Errorf(
							"embedding model returned unusable vectors for all %d chunks in this window", len(window))
					}
					kept := window[:0]
					keptEmbeddings := embeddings[:0]
					for i := range window {
						if usable[i] {
							kept = append(kept, window[i])
							keptEmbeddings = append(keptEmbeddings, embeddings[i])
							continue
						}
						logger.Warnf(ctx, "retriever: skipping unusable embedding for source_id=%s chunk_id=%s",
							window[i].SourceID, window[i].ChunkID)
					}
					window = kept
					embeddings = keptEmbeddings
				}
			}
			chunks := utils.ChunkSlice(window, batchSize)
			if err := v.concurrentBatchSave(ctx, chunks, embeddings, batchSize); err != nil {
				return err
			}
		}
		return nil
	}

	// For non-vector retrieval, use concurrent batch saving as well
	chunks := utils.ChunkSlice(indexInfoList, 10)
	const maxConcurrency = 5
	if len(chunks) <= maxConcurrency {
		return v.concurrentBatchSaveNoEmbedding(ctx, chunks)
	}
	return v.boundedConcurrentBatchSaveNoEmbedding(ctx, chunks, maxConcurrency)
}

// filterEmbeddable drops chunks whose content is blank, because embedding
// providers reject empty inputs or return fewer vectors for them, and one
// blank chunk would fail the whole batch with an opaque write error. Blank
// means whitespace-only text; a chunk that carried only an inline image
// scrubs down to the "[image]" placeholder and is still embedded as text.
func filterEmbeddable(ctx context.Context, indexInfoList []*types.IndexInfo) []*types.IndexInfo {
	kept := make([]*types.IndexInfo, 0, len(indexInfoList))
	for _, indexInfo := range indexInfoList {
		if strings.TrimSpace(sanitizeForEmbedding(ctx, indexInfo.Content)) == "" {
			logger.Debugf(ctx, "skipping blank embedding input, source_id=%s chunk_id=%s",
				indexInfo.SourceID, indexInfo.ChunkID)
			continue
		}
		kept = append(kept, indexInfo)
	}
	if dropped := len(indexInfoList) - len(kept); dropped > 0 {
		logger.Warnf(ctx, "skipped %d/%d blank embedding inputs before batch embed", dropped, len(indexInfoList))
	}
	return kept
}

// ErrPermanentEmbedding indicates that the embedding provider rejected the
// request with a non-retryable client error (HTTP 4xx other than 408/429).
var ErrPermanentEmbedding = errors.New("embedding request failed permanently")

func embeddingHTTPStatus(err error) (int, bool) {
	var httpErr *api.HTTPError
	if errors.As(err, &httpErr) && httpErr != nil {
		return httpErr.StatusCode, true
	}
	var ollamaStatus ollamaapi.StatusError
	if errors.As(err, &ollamaStatus) {
		return ollamaStatus.StatusCode, true
	}
	var ollamaAuth ollamaapi.AuthorizationError
	if errors.As(err, &ollamaAuth) {
		return ollamaAuth.StatusCode, true
	}
	return 0, false
}

func isPermanentEmbeddingError(err error) bool {
	statusCode, ok := embeddingHTTPStatus(err)
	if !ok {
		return false
	}
	return statusCode >= http.StatusBadRequest &&
		statusCode < http.StatusInternalServerError &&
		statusCode != http.StatusRequestTimeout &&
		statusCode != http.StatusTooManyRequests
}

// IsServiceWidePermanentEmbeddingError reports whether err is a permanent
// embedding failure that leaves the configured provider or model unusable for
// every request (bad credentials, forbidden access, missing or retired model).
// Other permanent errors such as 400/422 can be specific to one input, so a
// batch caller should keep processing the remaining inputs after those.
func IsServiceWidePermanentEmbeddingError(err error) bool {
	if !isPermanentEmbeddingError(err) {
		return false
	}
	statusCode, _ := embeddingHTTPStatus(err)
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return true
	default:
		return false
	}
}

// batchEmbedWithBackoff calls BatchEmbedWithPool with exponential backoff on
// transient failures (200 / 400 / 800 / 1600 / 3200 ms). It returns the last
// embedding result on success or the last error if every attempt failed.
func batchEmbedWithBackoff(ctx context.Context, embedder embedding.Embedder, contentList []string) ([][]float32, error) {
	delay := embedRetryBaseDelay
	var (
		embeddings [][]float32
		err        error
	)
	for attempt := 0; attempt < embedRetryAttempts; attempt++ {
		embeddings, err = embedder.BatchEmbedWithPool(ctx, embedder, contentList)
		if err == nil {
			return embeddings, nil
		}
		if isPermanentEmbeddingError(err) {
			return nil, fmt.Errorf("%w: %w", ErrPermanentEmbedding, err)
		}
		logger.Errorf(ctx, "BatchEmbedWithPool attempt %d/%d failed: %v", attempt+1, embedRetryAttempts, err)
		if attempt+1 < embedRetryAttempts {
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			delay *= 2
		}
	}
	return embeddings, err
}

// usableEmbedding rejects values cosine distance cannot compare. It mirrors the
// memory subsystem's check from #5875: persisting a NaN, infinite, or
// zero-norm vector would either fail the PostgreSQL vector-column write or
// leave a value semantic recall can never match.
func usableEmbedding(vector []float32) bool {
	if len(vector) == 0 {
		return false
	}
	var norm float64
	for _, value := range vector {
		value64 := float64(value)
		if math.IsNaN(value64) || math.IsInf(value64, 0) {
			return false
		}
		norm += value64 * value64
	}
	return norm > 0
}

// countUnusableEmbeddings returns how many of the vectors usableEmbedding
// rejects.
func countUnusableEmbeddings(vectors [][]float32) int {
	unusable := 0
	for _, vector := range vectors {
		if !usableEmbedding(vector) {
			unusable++
		}
	}
	return unusable
}

// sanitizeForEmbedding caps content length at safetyMaxChars characters so
// pathologically large inputs cannot blow up the embedding API call. The
// truncation point is char-based, not token-based, so it sits well above any
// realistic token limit. We log a warning whenever truncation kicks in.
func sanitizeForEmbedding(ctx context.Context, content string) string {
	sanitized := content
	// Scrubbing only matters when an inline base64 payload is present; skip the
	// regex passes otherwise so the common (no-image) path stays cheap.
	if strings.Contains(content, "base64,") {
		for _, pattern := range embeddingImagePayloadPatterns {
			sanitized = pattern.ReplaceAllString(sanitized, "[image]")
		}
	}

	if utf8.RuneCountInString(sanitized) <= safetyMaxChars {
		return sanitized
	}
	runes := []rune(sanitized)
	logger.Warnf(ctx, "embedding input truncated: %d runes -> %d", len(runes), safetyMaxChars)
	return string(runes[:safetyMaxChars])
}

// concurrentBatchSave saves all batches concurrently without concurrency limit
func (v *KeywordsVectorHybridRetrieveEngineService) concurrentBatchSave(
	ctx context.Context,
	chunks [][]*types.IndexInfo,
	embeddings [][]float32,
	batchSize int,
) error {
	g, ctx := errgroup.WithContext(ctx)
	for i, indexChunk := range chunks {
		g.Go(func() error {
			params := make(map[string]any)
			embeddingMap := make(map[string][]float32)
			for j, indexInfo := range indexChunk {
				// An empty slot marks a row saved without a vector; it is left
				// out of the map so stores that support vectorless rows keep
				// the chunk searchable by keyword.
				if vec := embeddings[i*batchSize+j]; len(vec) > 0 {
					embeddingMap[indexInfo.SourceID] = vec
				}
			}
			params["embedding"] = embeddingMap
			return v.indexRepository.BatchSave(ctx, indexChunk, params)
		})
	}
	return g.Wait()
}

// concurrentBatchSaveNoEmbedding saves all batches concurrently without embeddings
func (v *KeywordsVectorHybridRetrieveEngineService) concurrentBatchSaveNoEmbedding(
	ctx context.Context,
	chunks [][]*types.IndexInfo,
) error {
	g, ctx := errgroup.WithContext(ctx)
	for _, indexChunk := range chunks {
		g.Go(func() error {
			params := make(map[string]any)
			return v.indexRepository.BatchSave(ctx, indexChunk, params)
		})
	}
	return g.Wait()
}

// boundedConcurrentBatchSaveNoEmbedding saves batches with bounded concurrency without embeddings
func (v *KeywordsVectorHybridRetrieveEngineService) boundedConcurrentBatchSaveNoEmbedding(
	ctx context.Context,
	chunks [][]*types.IndexInfo,
	maxConcurrency int,
) error {
	g, ctx := errgroup.WithContext(ctx)
	sem := make(chan struct{}, maxConcurrency)

	for _, indexChunk := range chunks {
		g.Go(func() error {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return ctx.Err()
			}

			params := make(map[string]any)
			return v.indexRepository.BatchSave(ctx, indexChunk, params)
		})
	}
	return g.Wait()
}

// DeleteByChunkIDList deletes vectors by their chunk IDs
func (v *KeywordsVectorHybridRetrieveEngineService) DeleteByChunkIDList(ctx context.Context,
	indexIDList []string, dimension int, knowledgeType string,
) error {
	return v.indexRepository.DeleteByChunkIDList(ctx, indexIDList, dimension, knowledgeType)
}

// DeleteBySourceIDList deletes vectors by their source IDs
func (v *KeywordsVectorHybridRetrieveEngineService) DeleteBySourceIDList(ctx context.Context,
	sourceIDList []string, dimension int, knowledgeType string,
) error {
	return v.indexRepository.DeleteBySourceIDList(ctx, sourceIDList, dimension, knowledgeType)
}

// DeleteByKnowledgeIDList deletes vectors by their knowledge IDs
func (v *KeywordsVectorHybridRetrieveEngineService) DeleteByKnowledgeIDList(ctx context.Context,
	knowledgeIDList []string, dimension int, knowledgeType string,
) error {
	return v.indexRepository.DeleteByKnowledgeIDList(ctx, knowledgeIDList, dimension, knowledgeType)
}

// Support returns the retriever types supported by this engine
func (v *KeywordsVectorHybridRetrieveEngineService) Support() []types.RetrieverType {
	return v.indexRepository.Support()
}

// EstimateStorageSize estimates the storage space needed for the provided index information
func (v *KeywordsVectorHybridRetrieveEngineService) EstimateStorageSize(
	ctx context.Context,
	embedder embedding.Embedder,
	indexInfoList []*types.IndexInfo,
	retrieverTypes []types.RetrieverType,
) int64 {
	params := make(map[string]any)
	if slices.Contains(retrieverTypes, types.VectorRetrieverType) {
		embeddingMap := make(map[string][]float32)
		// just for estimate storage size
		for _, indexInfo := range indexInfoList {
			embeddingMap[indexInfo.ChunkID] = make([]float32, embedder.GetDimensions())
		}
		params["embedding"] = embeddingMap
	}
	return v.indexRepository.EstimateStorageSize(ctx, indexInfoList, params)
}

// CopyIndices copies indices from a source knowledge base to a target knowledge base
func (v *KeywordsVectorHybridRetrieveEngineService) CopyIndices(
	ctx context.Context,
	sourceKnowledgeBaseID string,
	sourceToTargetKBIDMap map[string]string,
	sourceToTargetChunkIDMap map[string]string,
	targetKnowledgeBaseID string,
	dimension int,
	knowledgeType string,
) error {
	logger.Infof(ctx, "Copy indices from knowledge base %s to %s, mapping relation count: %d",
		sourceKnowledgeBaseID, targetKnowledgeBaseID, len(sourceToTargetChunkIDMap),
	)
	return v.indexRepository.CopyIndices(
		ctx, sourceKnowledgeBaseID, sourceToTargetKBIDMap, sourceToTargetChunkIDMap, targetKnowledgeBaseID, dimension, knowledgeType,
	)
}

// BatchUpdateChunkEnabledStatus updates the enabled status of chunks in batch
func (v *KeywordsVectorHybridRetrieveEngineService) BatchUpdateChunkEnabledStatus(
	ctx context.Context,
	chunkStatusMap map[string]bool,
) error {
	return v.indexRepository.BatchUpdateChunkEnabledStatus(ctx, chunkStatusMap)
}

// BatchUpdateChunkTagID updates the tag ID of chunks in batch
func (v *KeywordsVectorHybridRetrieveEngineService) BatchUpdateChunkTagID(
	ctx context.Context,
	chunkTagMap map[string]string,
) error {
	return v.indexRepository.BatchUpdateChunkTagID(ctx, chunkTagMap)
}

// ValidateKnowledgeIndexMove checks backend support before any mutation.
func (v *KeywordsVectorHybridRetrieveEngineService) ValidateKnowledgeIndexMove(ctx context.Context) error {
	if _, ok := v.indexRepository.(interfaces.KnowledgeIndexMover); !ok {
		return fmt.Errorf("retriever %s does not support moving indices", v.EngineType())
	}
	if validator, ok := v.indexRepository.(interface{ ValidateKnowledgeIndexMove(context.Context) error }); ok {
		return validator.ValidateKnowledgeIndexMove(ctx)
	}

	return nil
}

// MoveKnowledgeIndices delegates metadata relocation to the supported backend.
func (v *KeywordsVectorHybridRetrieveEngineService) MoveKnowledgeIndices(
	ctx context.Context,
	sourceKB, targetKB, knowledgeID string,
	chunkIDs []string,
	dimension int,
	knowledgeType string,
) error {
	if err := v.ValidateKnowledgeIndexMove(ctx); err != nil {
		return err
	}
	return v.indexRepository.(interfaces.KnowledgeIndexMover).MoveKnowledgeIndices(
		ctx,
		sourceKB,
		targetKB,
		knowledgeID,
		chunkIDs,
		dimension,
		knowledgeType,
	)
}
