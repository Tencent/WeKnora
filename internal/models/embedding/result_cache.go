package embedding

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

const embeddingCacheTTL = 10 * time.Minute

type embeddingCacheKey struct {
	model [32]byte
	text  [32]byte
	query bool
}

type embeddingCacheEntry struct {
	key     embeddingCacheKey
	vector  []float32
	expires time.Time
}

// vectorCache retains only hashes and copied vectors. The conservative charge
// includes entry/map/list overhead as well as the vector's payload.
type vectorCache struct {
	mu          sync.Mutex
	entries     map[embeddingCacheKey]*list.Element
	recent      *list.List
	used, limit int
}

func newVectorCache(limit int) *vectorCache {
	return &vectorCache{entries: make(map[embeddingCacheKey]*list.Element), recent: list.New(), limit: limit}
}

func vectorCacheCharge(vector []float32) int { return 256 + len(vector)*4 }

func (c *vectorCache) remove(e *list.Element) {
	entry := e.Value.(embeddingCacheEntry)
	c.used -= vectorCacheCharge(entry.vector)
	delete(c.entries, entry.key)
	c.recent.Remove(e)
}

func (c *vectorCache) get(key embeddingCacheKey, now time.Time) ([]float32, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil {
		return nil, false
	}
	entry := e.Value.(embeddingCacheEntry)
	if !now.Before(entry.expires) {
		c.remove(e)
		return nil, false
	}
	c.recent.MoveToFront(e)
	return slices.Clone(entry.vector), true
}

func (c *vectorCache) put(key embeddingCacheKey, vector []float32, now time.Time) {
	charge := vectorCacheCharge(vector)
	if len(vector) == 0 || charge > c.limit {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		c.remove(e)
	}
	for c.used+charge > c.limit {
		c.remove(c.recent.Back())
	}
	entry := embeddingCacheEntry{key: key, vector: slices.Clone(vector), expires: now.Add(embeddingCacheTTL)}
	c.entries[key] = c.recent.PushFront(entry)
	c.used += charge
}

var processEmbeddingCache struct {
	sync.Mutex
	cache *vectorCache
}

// wrapEmbeddingResultCache is opt-in, shared by rebuilt clients for the same
// complete model configuration, and isolated by the model's owner workspace.
func wrapEmbeddingResultCache(inner Embedder, config Config, pooler EmbedderPooler) Embedder {
	size, err := strconv.Atoi(os.Getenv("WEKNORA_EMBEDDING_CACHE_BYTES"))
	if err != nil || size <= 0 || size > 256<<20 || config.TenantID == 0 || config.ModelID == "" {
		return inner
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		return inner
	}
	processEmbeddingCache.Lock()
	if processEmbeddingCache.cache == nil || processEmbeddingCache.cache.limit != size {
		processEmbeddingCache.cache = newVectorCache(size)
	}
	cache := processEmbeddingCache.cache
	processEmbeddingCache.Unlock()
	return &resultCachedEmbedder{Embedder: inner, pooler: pooler, cache: cache, model: sha256.Sum256(encoded)}
}

type resultCachedEmbedder struct {
	Embedder
	pooler EmbedderPooler
	cache  *vectorCache
	model  [32]byte
}

func (e *resultCachedEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	vectors, err := e.BatchEmbed(ctx, []string{text})
	if err != nil {
		return nil, err
	}
	return vectors[0], nil
}

func (e *resultCachedEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(texts) == 0 {
		return nil, nil
	}
	keys := make([]embeddingCacheKey, len(texts))
	result := make([][]float32, len(texts))
	missing := make([]string, 0, len(texts))
	positions := make([]int, 0, len(texts))
	now := time.Now()
	for i, text := range texts {
		keys[i] = embeddingCacheKey{model: e.model, text: sha256.Sum256([]byte(text)), query: types.IsEmbedQuery(ctx)}
		if vector, hit := e.cache.get(keys[i], now); hit {
			result[i] = vector
		} else {
			missing = append(missing, text)
			positions = append(positions, i)
		}
	}
	if len(missing) == 0 {
		return result, ctx.Err()
	}
	vectors, err := e.Embedder.BatchEmbed(ctx, missing)
	if err != nil {
		return nil, err
	}
	if len(vectors) != len(missing) {
		return nil, fmt.Errorf("embedding cache: %d vectors for %d inputs", len(vectors), len(missing))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i, vector := range vectors {
		if len(vector) == 0 {
			return nil, fmt.Errorf("embedding cache: empty vector at input %d", positions[i])
		}
	}
	now = time.Now()
	for i, vector := range vectors {
		index := positions[i]
		e.cache.put(keys[index], vector, now)
		result[index] = vector
	}
	return result, nil
}

func (e *resultCachedEmbedder) BatchEmbedWithPool(
	ctx context.Context, _ Embedder, texts []string,
) ([][]float32, error) {
	if e.pooler == nil {
		return e.BatchEmbed(ctx, texts)
	}
	return e.pooler.BatchEmbedWithPool(ctx, e, texts)
}

func (e *resultCachedEmbedder) AcceptsImages() bool      { _, ok := AsImageEmbedder(e.Embedder); return ok }
func (e *resultCachedEmbedder) ImageLimits() ImageLimits { return imageLimitsOf(e.Embedder) }
func (e *resultCachedEmbedder) BatchEmbedImages(ctx context.Context, images []Image) ([][]float32, error) {
	image, err := imageSide(e.Embedder)
	if err != nil {
		return nil, err
	}
	return image.BatchEmbedImages(ctx, images)
}
