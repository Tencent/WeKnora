package quality

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	repo "github.com/Tencent/WeKnora/internal/application/repository/quality"
	lite "github.com/Tencent/WeKnora/internal/application/repository/retriever/sqlite"
	"github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/reranking"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Fusion returns isolated experiment settings or the production fallback.
type Fusion interface {
	Fuse(
		context.Context,
		[][]*types.IndexWithScore,
		[][]*types.IndexWithScore,
		*types.RetrievalConfig,
	) []*types.IndexWithScore
}

const maxSource = 256 << 10

func (s *Service) source(ctx context.Context, a Actor, scope Scope) (string, error) {
	if len(scope.Documents) != 1 || len(scope.Tags) != 0 || len(scope.KBs) != 1 {
		return "", ErrInvalid
	}
	id := scope.Documents[0]
	docs, err := s.deps.Documents.GetKnowledgeBatch(ctx, a.Tenant, []string{id})
	if err != nil || len(docs) != 1 || docs[0] == nil || docs[0].TenantID != a.Tenant ||
		docs[0].KnowledgeBaseID != scope.KBs[0] ||
		docs[0].ID != id {
		return "", ErrMissing
	}
	doc := docs[0]
	if doc.ParseStatus != "completed" || doc.EnableStatus != "enabled" ||
		!doc.IsManual() && !allowed(strings.ToLower(doc.FileType), "txt", "md", "markdown") {
		return "", ErrInvalid
	}
	reader, _, err := s.deps.Documents.GetKnowledgeFile(ctx, id)
	if err != nil {
		return "", err
	}
	defer func() { _ = reader.Close() }()
	raw, err := io.ReadAll(io.LimitReader(reader, maxSource+1))
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || len(raw) > maxSource || !utf8.Valid(raw) {
		return "", ErrInvalid
	}
	return string(raw), nil
}

func validVector(v []float32, dim int) bool {
	if len(v) == 0 || len(v) > 4096 || len(v) != dim {
		return false
	}
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
	}
	return true
}

// One connection to a fresh private :memory: database per arm and attempt.
// The SQLite retriever never receives a production DB or a live collection ID.
func (s *Service) runIndex(
	ctx context.Context,
	a Actor,
	spec Spec,
	p Plan,
	f Frozen,
	ks []int,
	it repo.Item,
) (Result, error) {
	fusion, ok := s.deps.Runner.(Fusion)
	if !ok || f.Index == nil {
		return Result{}, ErrInvalid
	}
	source, err := s.source(ctx, a, spec.Scope)
	if err != nil {
		return Result{}, err
	}
	var r repo.Run
	if err := repo.ByID(s.deps.Store.DB(ctx), a.Tenant, it.RunID).Take(&r).Error; err != nil {
		return Result{}, err
	}
	var m Manifest
	if json.Unmarshal(r.Manifest, &m) != nil || m.Files[spec.Scope.Documents[0]] != Fingerprint(source) {
		return Result{}, ErrStale
	}
	parts, _ := chunker.SplitWithDiagnostics(
		source,
		chunker.SplitterConfig{
			ChunkSize:    f.Index.Size,
			ChunkOverlap: f.Index.Overlap,
			Separators:   []string{"\n\n", "\n", "。", " "},
		},
	)
	if len(parts) == 0 || len(parts) > 128 {
		return Result{}, ErrInvalid
	}
	ledger := repo.Resource{
		Row:            repo.NewRow(a.Tenant),
		RunID:          it.RunID,
		Arm:            it.Arm,
		Backend:        "sqlite_memory",
		Namespace:      uuid.NewString(),
		ResourceRef:    it.ID,
		OwnershipToken: it.LeaseToken,
		State:          "building",
		ExpiresAt:      time.Now().UTC().Add(10 * time.Minute),
	}
	if err := s.deps.Store.DB(ctx).Create(&ledger).Error; err != nil {
		return Result{}, err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		repo.ByID(s.deps.Store.DB(cleanup), a.Tenant, ledger.ID).
			Where("ownership_token=? AND namespace=?", it.LeaseToken, ledger.Namespace).
			Delete(&repo.Resource{})
	}()
	private, err := database.OpenSQLite(":memory:", &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = database.CloseDB(private) }()
	store := lite.NewSQLiteRetrieveEngineRepository(private)
	if !private.Migrator().HasTable("lite_embeddings_fts") {
		return Result{}, ErrConflict
	}
	embedder, err := s.deps.Models.GetEmbeddingModel(ctx, f.Index.Embedding)
	if err != nil {
		return Result{}, err
	}
	qvec, err := embedder.Embed(types.WithEmbedQuery(ctx), p.Query)
	if err != nil {
		return Result{}, err
	}
	if !validVector(qvec, len(qvec)) {
		return Result{}, ErrInvalid
	}
	docID := uuid.NewString()
	lookup := map[string]chunker.Chunk{}
	for batch := range slices.Chunk(parts, 16) {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		texts := make([]string, len(batch))
		for j, part := range batch {
			texts[j] = part.EmbeddingContent()
		}
		vectors, err := embedder.BatchEmbed(ctx, texts)
		if err != nil {
			return Result{}, err
		}
		if len(vectors) != len(batch) {
			return Result{}, ErrConflict
		}
		byID := map[string][]float32{}
		var indices []*types.IndexInfo
		for j, part := range batch {
			if !validVector(vectors[j], len(qvec)) {
				return Result{}, ErrConflict
			}
			key := uuid.NewString()
			lookup[key] = part
			byID[key] = vectors[j]
			indices = append(
				indices,
				&types.IndexInfo{
					ID:              key,
					SourceID:        key,
					ChunkID:         key,
					SourceType:      types.ChunkSourceType,
					KnowledgeID:     docID,
					KnowledgeBaseID: ledger.Namespace,
					Content:         part.Content,
					IsEnabled:       true,
				},
			)
		}
		if err := store.BatchSave(ctx, indices, map[string]any{"embedding": byID}); err != nil {
			return Result{}, err
		}
	}
	cfg := p.Effective
	hits, err := store.Retrieve(
		ctx,
		types.RetrieveParams{
			Query:            p.Query,
			Embedding:        qvec,
			KnowledgeBaseIDs: []string{ledger.Namespace},
			TopK:             cfg.EmbeddingTopK,
		},
	)
	if err != nil {
		return Result{}, err
	}
	var vector, keyword [][]*types.IndexWithScore
	for _, list := range hits {
		if list.Error != nil {
			return Result{}, list.Error
		}
		if list.RetrieverType == types.VectorRetrieverType {
			vector = append(vector, list.Results)
		} else {
			keyword = append(keyword, list.Results)
		}
	}
	fused := fusion.Fuse(ctx, vector, keyword, &cfg.RetrievalConfig)
	var rows []*types.SearchResult
	for _, item := range fused[:min(len(fused), cfg.EmbeddingTopK)] {
		part, ok := lookup[item.ChunkID]
		if !ok || item.KnowledgeBaseID != ledger.Namespace {
			return Result{}, ErrConflict
		}
		rows = append(
			rows,
			&types.SearchResult{
				ID:              item.ChunkID,
				Content:         part.Content,
				Score:           item.Score,
				KnowledgeID:     docID,
				KnowledgeBaseID: ledger.Namespace,
			},
		)
	}
	if cfg.RerankEnabled && len(rows) > 0 {
		model, err := s.deps.Models.GetRerankModel(ctx, cfg.RerankModelID)
		if err != nil {
			return Result{}, err
		}
		ranked := reranking.Rerank(
			ctx,
			model,
			p.Query,
			rows,
			reranking.Options{
				TopK:             cfg.RerankTopK,
				Threshold:        cfg.RerankThreshold,
				MaxCandidates:    max(reranking.DefaultMaxCandidates, cfg.RerankTopK),
				FallbackMinScore: reranking.FallbackMinScore(true),
			},
		)
		if ranked.Diagnostics.Outcome == types.RerankOutcomeModelError {
			return Result{}, ErrUnavailable
		}
		rows = ranked.Results
	}
	var ranked []chunker.Chunk
	for _, row := range rows[:min(len(rows), cfg.RerankTopK)] {
		ranked = append(ranked, lookup[row.ID])
	}
	ranking, err := mapRanges(source, spec, ranked)
	if err != nil {
		return Result{}, err
	}
	result := Result{Rows: ranking, Calls: 1, Score: scoreAt(spec, ranking, spec.Assert.K)}
	for _, k := range ks {
		result.AtK = append(result.AtK, scoreAt(spec, ranking, k))
	}
	return result, nil
}

// Credit at the first rank that covers the *whole* original interval. Never
// substitute nearest-neighbour similarity for missing or ambiguous labels.
func mapRanges(source string, spec Spec, parts []chunker.Chunk) (Ranking, error) {
	chars := []rune(source)
	id := spec.Scope.Documents[0]
	rows := make(Ranking, len(parts))
	for i, part := range parts {
		if part.Start < 0 || part.End > len(chars) || part.End <= part.Start ||
			part.Content != string(chars[part.Start:part.End]) {
			return nil, ErrStale
		}
		rows[i] = []trace.Evidence{{Document: id, KB: spec.Scope.KBs[0]}}
	}
	for _, g := range spec.Expect.Evidence.All {
		for _, anchor := range g.Any {
			if anchor.Document != id {
				return nil, ErrStale
			}
			if anchor.Chunk == "" {
				continue
			}
			loc := anchor.Locator
			if loc == nil || loc.Start < 0 || loc.End > len(chars) || loc.Start >= loc.End || anchor.Revision == nil {
				return nil, ErrStale
			}
			quote := string(chars[loc.Start:loc.End])
			if quoteHash(quote) != anchor.QuoteHash ||
				strings.Index(source, quote) != strings.LastIndex(source, quote) {
				return nil, ErrStale
			}
			covered := make([]bool, loc.End-loc.Start)
			for i, part := range parts {
				for j := max(part.Start, loc.Start); j < min(part.End, loc.End); j++ {
					covered[j-loc.Start] = true
				}
				if !slices.Contains(covered, false) {
					rows[i] = append(
						rows[i],
						trace.Evidence{
							Document: id,
							KB:       spec.Scope.KBs[0],
							Chunk:    anchor.Chunk,
							Revision: *anchor.Revision,
						},
					)
					break
				}
			}
		}
	}
	return rows, nil
}
