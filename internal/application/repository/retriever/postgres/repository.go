package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/documentacl/retrieval"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// pgRepository implements PostgreSQL-based retrieval operations
type pgRepository struct {
	db                   *gorm.DB // Database connection
	keywordScoreMu       sync.Mutex
	keywordScoreFunction string

	// autoIndex is whether ensureHNSWIndex may build indexes at all
	// (AUTO_MIGRATE != false).
	autoIndex bool
	// hnswSeen holds every embedding dimension ensureHNSWIndex has already
	// scheduled in this process, so the catalog is consulted once per
	// dimension (int -> struct{}).
	hnswSeen sync.Map
	// buildHNSWIndex is the work ensureHNSWIndex runs in the background;
	// tests swap it for a recorder.
	buildHNSWIndex func(dimension int)
}

// The index is populated before SQL publication. Exclude staging and
// retired rows before either top-K limit so they cannot displace live hits.
const liveChunkPredicate = `EXISTS (SELECT 1 FROM chunks live
	WHERE live.id = embeddings.chunk_id AND live.deleted_at IS NULL)`

// NewPostgresRetrieveEngineRepository creates a new PostgreSQL retriever repository
func NewPostgresRetrieveEngineRepository(db *gorm.DB) interfaces.RetrieveEngineRepository {
	logger.GetLogger(context.Background()).Info("[Postgres] Initializing PostgreSQL retriever engine repository")
	repo := &pgRepository{db: db, autoIndex: autoHNSWIndexEnabled()}
	repo.buildHNSWIndex = repo.buildHNSWIndexInBackground
	return repo
}

// keywordScoreFunctionSQL only selects fixed, schema-qualified function names.
// Some PolarDB pg_search builds expose pgsearch.score instead of paradedb.score.
const keywordScoreFunctionSQL = `SELECT n.nspname || '.score' AS score_function
FROM pg_catalog.pg_proc p
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname IN ('paradedb', 'pgsearch')
  AND p.proname = 'score' AND p.prokind = 'f' AND p.pronargs = 1
  AND p.proargtypes[0] = 'pg_catalog.anyelement'::regtype
  AND p.prorettype = 'pg_catalog.float4'::regtype
ORDER BY CASE n.nspname WHEN 'paradedb' THEN 0 ELSE 1 END
LIMIT 1`

// resolveKeywordScoreFunction probes lazily so vector-only stores remain usable.
// Cache successes per repository/database; transient failures can be retried.
func (g *pgRepository) resolveKeywordScoreFunction(ctx context.Context) (string, error) {
	g.keywordScoreMu.Lock()
	defer g.keywordScoreMu.Unlock()
	if g.keywordScoreFunction != "" {
		return g.keywordScoreFunction, nil
	}
	var row struct{ ScoreFunction string }
	if err := g.db.WithContext(ctx).Raw(keywordScoreFunctionSQL).Scan(&row).Error; err != nil {
		return "", fmt.Errorf("detect PostgreSQL keyword score function: %w", err)
	}
	if row.ScoreFunction != "paradedb.score" && row.ScoreFunction != "pgsearch.score" {
		return "", errors.New("PostgreSQL keyword retrieval requires paradedb.score(anyelement) or " +
			"pgsearch.score(anyelement); check pg_search extension compatibility")
	}
	g.keywordScoreFunction = row.ScoreFunction
	return g.keywordScoreFunction, nil
}

// EngineType returns the retriever engine type (PostgreSQL)
func (r *pgRepository) EngineType() types.RetrieverEngineType {
	return types.PostgresRetrieverEngineType
}

// Support returns supported retriever types (keywords and vector)
func (r *pgRepository) Support() []types.RetrieverType {
	return []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType}
}

// calculateIndexStorageSize calculates storage size for a single index entry
func (g *pgRepository) calculateIndexStorageSize(embeddingDB *pgVector) int64 {
	// 1. Text content size
	contentSizeBytes := int64(len(embeddingDB.Content))

	// 2. Vector storage size (2 bytes per dimension for half-precision float)
	var vectorSizeBytes int64 = 0
	if embeddingDB.Dimension > 0 {
		vectorSizeBytes = int64(embeddingDB.Dimension * 2)
	}

	// 3. Metadata size (fixed overhead for IDs, timestamps etc.)
	metadataSizeBytes := int64(200)

	// 4. Index overhead (HNSW index is ~2x vector size)
	indexOverheadBytes := vectorSizeBytes * 2

	// Total size in bytes
	totalSizeBytes := contentSizeBytes + vectorSizeBytes + metadataSizeBytes + indexOverheadBytes

	return totalSizeBytes
}

// EstimateStorageSize estimates total storage size for multiple indices
func (g *pgRepository) EstimateStorageSize(
	ctx context.Context, indexInfoList []*types.IndexInfo, additionalParams map[string]any,
) int64 {
	var totalStorageSize int64 = 0
	for _, indexInfo := range indexInfoList {
		embeddingDB := toDBVectorEmbedding(indexInfo, additionalParams)
		totalStorageSize += g.calculateIndexStorageSize(embeddingDB)
	}
	logger.GetLogger(ctx).Infof(
		"[Postgres] Estimated storage size for %d indices: %d bytes",
		len(indexInfoList), totalStorageSize,
	)
	return totalStorageSize
}

// upsertBySource makes a re-index of an existing (source_id, source_type)
// replace the stored row. Callers such as FAQ edits re-index under the old
// source ID and rely on the new content winning; DO NOTHING kept the stale
// content and vector.
var upsertBySource = clause.OnConflict{
	Columns: []clause.Column{{Name: "source_id"}, {Name: "source_type"}},
	DoUpdates: clause.AssignmentColumns([]string{
		"chunk_id", "knowledge_id", "knowledge_base_id", "tag_id",
		"content", "dimension", "embedding", "is_enabled", "updated_at",
	}),
}

// Save stores a single index entry
func (g *pgRepository) Save(ctx context.Context, indexInfo *types.IndexInfo, additionalParams map[string]any) error {
	logger.GetLogger(ctx).Debugf("[Postgres] Saving index for source ID: %s", indexInfo.SourceID)
	embeddingDB := toDBVectorEmbedding(indexInfo, additionalParams)
	err := g.db.WithContext(ctx).Clauses(upsertBySource).Create(embeddingDB).Error
	if err != nil {
		logger.GetLogger(ctx).Errorf("[Postgres] Failed to save index: %v", err)
		return err
	}
	logger.GetLogger(ctx).Infof("[Postgres] Successfully saved index for source ID: %s", indexInfo.SourceID)
	g.ensureHNSWIndex(embeddingDB.Dimension)
	return nil
}

// BatchSave stores multiple index entries in batch
func (g *pgRepository) BatchSave(
	ctx context.Context, indexInfoList []*types.IndexInfo, additionalParams map[string]any,
) error {
	logger.GetLogger(ctx).Infof("[Postgres] Batch saving %d indices", len(indexInfoList))
	// ON CONFLICT DO UPDATE rejects a statement that touches the same row
	// twice, so a source repeated in one batch keeps only its last entry.
	type sourceKey struct {
		id  string
		typ int
	}
	positions := make(map[sourceKey]int, len(indexInfoList))
	indexInfoDBList := make([]*pgVector, 0, len(indexInfoList))
	for _, indexInfo := range indexInfoList {
		row := toDBVectorEmbedding(indexInfo, additionalParams)
		key := sourceKey{id: row.SourceID, typ: row.SourceType}
		if i, ok := positions[key]; ok {
			indexInfoDBList[i] = row
			continue
		}
		positions[key] = len(indexInfoDBList)
		indexInfoDBList = append(indexInfoDBList, row)
	}
	err := g.db.WithContext(ctx).Clauses(upsertBySource).Create(indexInfoDBList).Error
	if err != nil {
		logger.GetLogger(ctx).Errorf("[Postgres] Batch save failed: %v", err)
		return err
	}
	logger.GetLogger(ctx).Infof("[Postgres] Successfully batch saved %d indices", len(indexInfoList))
	for _, indexInfoDB := range indexInfoDBList {
		g.ensureHNSWIndex(indexInfoDB.Dimension)
	}
	return nil
}

// DeleteByChunkIDList deletes indices by chunk IDs
func (g *pgRepository) DeleteByChunkIDList(ctx context.Context, chunkIDList []string, dimension int, knowledgeType string) error {
	logger.GetLogger(ctx).Infof("[Postgres] Deleting indices by chunk IDs, count: %d", len(chunkIDList))
	result := g.db.WithContext(ctx).Where("chunk_id IN ?", chunkIDList).Delete(&pgVector{})
	if result.Error != nil {
		logger.GetLogger(ctx).Errorf("[Postgres] Failed to delete indices by chunk IDs: %v", result.Error)
		return result.Error
	}
	logger.GetLogger(ctx).Infof("[Postgres] Successfully deleted %d indices by chunk IDs", result.RowsAffected)
	return nil
}

// DeleteBySourceIDList deletes indices by source IDs
func (g *pgRepository) DeleteBySourceIDList(ctx context.Context, sourceIDList []string, dimension int, knowledgeType string) error {
	if len(sourceIDList) == 0 {
		return nil
	}
	logger.GetLogger(ctx).Infof("[Postgres] Deleting indices by source IDs, count: %d", len(sourceIDList))
	result := g.db.WithContext(ctx).Where("source_id IN ?", sourceIDList).Delete(&pgVector{})
	if result.Error != nil {
		logger.GetLogger(ctx).Errorf("[Postgres] Failed to delete indices by source IDs: %v", result.Error)
		return result.Error
	}
	logger.GetLogger(ctx).Infof("[Postgres] Successfully deleted %d indices by source IDs", result.RowsAffected)
	return nil
}

// DeleteByKnowledgeIDList deletes indices by knowledge IDs
func (g *pgRepository) DeleteByKnowledgeIDList(ctx context.Context, knowledgeIDList []string, dimension int, knowledgeType string) error {
	logger.GetLogger(ctx).Infof("[Postgres] Deleting indices by knowledge IDs, count: %d", len(knowledgeIDList))
	result := g.db.WithContext(ctx).Where("knowledge_id IN ?", knowledgeIDList).Delete(&pgVector{})
	if result.Error != nil {
		logger.GetLogger(ctx).Errorf("[Postgres] Failed to delete indices by knowledge IDs: %v", result.Error)
		return result.Error
	}
	logger.GetLogger(ctx).Infof("[Postgres] Successfully deleted %d indices by knowledge IDs", result.RowsAffected)
	return nil
}

// Retrieve handles retrieval requests and routes to appropriate method
func (g *pgRepository) Retrieve(ctx context.Context, params types.RetrieveParams) ([]*types.RetrieveResult, error) {
	logger.GetLogger(ctx).Debugf("[Postgres] Processing retrieval request of type: %s", params.RetrieverType)
	switch params.RetrieverType {
	case types.KeywordsRetrieverType:
		return g.KeywordsRetrieve(ctx, params)
	case types.VectorRetrieverType:
		return g.VectorRetrieve(ctx, params)
	}
	err := errors.New("invalid retriever type")
	logger.GetLogger(ctx).Errorf("[Postgres] %v: %s", err, params.RetrieverType)
	return nil, err
}

// KeywordsRetrieve performs keyword-based search using PostgreSQL full-text search
func (g *pgRepository) KeywordsRetrieve(ctx context.Context,
	params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	logger.GetLogger(ctx).Infof("[Postgres] Keywords retrieval: query=%s, topK=%d", params.Query, params.TopK)
	scoreFunction, err := g.resolveKeywordScoreFunction(ctx)
	if err != nil {
		return nil, err
	}
	conds := []clause.Expression{clause.Expr{SQL: liveChunkPredicate}}

	// KnowledgeBaseIDs and KnowledgeIDs use AND logic
	// - If only KnowledgeBaseIDs: search entire knowledge bases
	// - If only KnowledgeIDs: search specific documents
	// - If both: search specific documents within the knowledge bases (AND)
	if len(params.KnowledgeBaseIDs) > 0 {
		logger.GetLogger(ctx).Debugf("[Postgres] Filtering by knowledge base IDs: %v", params.KnowledgeBaseIDs)
		conds = append(conds, clause.IN{
			Column: "knowledge_base_id",
			Values: common.ToInterfaceSlice(params.KnowledgeBaseIDs),
		})
	}
	if len(params.KnowledgeIDs) > 0 {
		logger.GetLogger(ctx).Debugf("[Postgres] Filtering by knowledge IDs: %v", params.KnowledgeIDs)
		conds = append(conds, clause.IN{
			Column: "knowledge_id",
			Values: common.ToInterfaceSlice(params.KnowledgeIDs),
		})
	}
	// Filter by tag IDs if specified
	if len(params.TagIDs) > 0 {
		logger.GetLogger(ctx).Debugf("[Postgres] Filtering by tag IDs: %v", params.TagIDs)
		conds = append(conds, clause.IN{
			Column: "tag_id",
			Values: common.ToInterfaceSlice(params.TagIDs),
		})
	}

	predicate, scoped := retrieval.PostgresPredicateFromContext(ctx)
	if scoped {
		sql, vars := predicate.SQL(0)
		conds = append(conds, clause.Expr{SQL: sql, Vars: vars})
	}

	// Use ParadeDB's ||| operator for matching any token
	conds = append(conds, clause.Expr{
		SQL:  "content ||| ?",
		Vars: []interface{}{params.Query},
	})

	// Filter by is_enabled = true or NULL (NULL means enabled for historical data)
	conds = append(conds, clause.Expr{
		SQL:  "(is_enabled IS NULL OR is_enabled = ?)",
		Vars: []interface{}{true},
	})
	if exclusion := generatedQuestionExclusionClause(params.ExcludeGeneratedQuestionKBIDs); exclusion != nil {
		conds = append(conds, exclusion)
	}
	conds = append(conds, clause.OrderBy{Columns: []clause.OrderByColumn{
		{Column: clause.Column{Name: "score"}, Desc: true},
	}})

	var embeddingDBList []pgVectorWithScore
	lookup := func(db *gorm.DB) error {
		return db.Clauses(conds...).
			Select([]string{
				scoreFunction + "(id) as score",
				"id",
				"content",
				"source_id",
				"source_type",
				"chunk_id",
				"knowledge_id",
				"knowledge_base_id",
				"tag_id",
			}).
			Limit(int(params.TopK)).
			Find(&embeddingDBList).Error
	}
	db := g.db.WithContext(ctx)
	if scoped {
		// ParadeDB does not reliably evaluate the ACL subquery in generic plans.
		err = db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SET LOCAL plan_cache_mode = force_custom_plan").Error; err != nil {
				return err
			}
			return lookup(tx)
		})
	} else {
		err = lookup(db)
	}

	if err == gorm.ErrRecordNotFound {
		logger.GetLogger(ctx).Warnf("[Postgres] No records found for keywords query: %s", params.Query)
		return nil, nil
	}
	if err != nil {
		logger.GetLogger(ctx).Errorf("[Postgres] Keywords retrieval failed: %v", err)
		return nil, err
	}

	logger.GetLogger(ctx).Infof("[Postgres] Keywords retrieval found %d results", len(embeddingDBList))
	results := make([]*types.IndexWithScore, len(embeddingDBList))
	const maxKeywordResultLog = 8
	for i := range embeddingDBList {
		results[i] = fromDBVectorEmbeddingWithScore(&embeddingDBList[i], types.MatchTypeKeywords)
		if i < maxKeywordResultLog {
			logger.GetLogger(ctx).Debugf("[Postgres] Keywords result %d: chunk=%s, score=%f",
				i, results[i].ChunkID, results[i].Score)
		}
	}
	if len(results) > maxKeywordResultLog {
		logger.GetLogger(ctx).Debugf(
			"[Postgres] Keywords result summary: total=%d logged=%d truncated=%d",
			len(results), maxKeywordResultLog, len(results)-maxKeywordResultLog,
		)
	}
	return []*types.RetrieveResult{
		{
			Results:             results,
			RetrieverEngineType: types.PostgresRetrieverEngineType,
			RetrieverType:       types.KeywordsRetrieverType,
			Error:               nil,
		},
	}, nil
}

// VectorRetrieve performs vector similarity search using pgvector
// Optimized to use HNSW index efficiently and avoid recalculating vector distance
func (g *pgRepository) VectorRetrieve(ctx context.Context,
	params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	logger.GetLogger(ctx).Infof("[Postgres] Vector retrieval: dim=%d, topK=%d, threshold=%.4f",
		len(params.Embedding), params.TopK, params.Threshold)

	dimension := len(params.Embedding)
	g.ensureHNSWIndex(dimension)
	queryVector := pgvector.NewHalfVector(params.Embedding)

	// Build WHERE conditions for filtering
	whereParts := []string{liveChunkPredicate}
	allVars := make([]interface{}, 0)

	// Add query vector first (used in ORDER BY for HNSW index)
	allVars = append(allVars, queryVector)

	predicate, protected := retrieval.PostgresPredicateFromContext(ctx)
	if protected {
		// Let generic plans for ACL queries match the HNSW partial index.
		whereParts = append(whereParts, fmt.Sprintf("dimension = %d", dimension))
	} else {
		// Dimension filter (required for HNSW index WHERE clause)
		whereParts = append(whereParts, fmt.Sprintf("dimension = $%d", len(allVars)+1))
		allVars = append(allVars, dimension)
	}

	// KnowledgeBaseIDs and KnowledgeIDs use AND logic
	// - If only KnowledgeBaseIDs: search entire knowledge bases
	// - If only KnowledgeIDs: search specific documents
	// - If both: search specific documents within the knowledge bases (AND)
	if len(params.KnowledgeBaseIDs) > 0 {
		logger.GetLogger(ctx).Debugf(
			"[Postgres] Filtering vector search by knowledge base IDs: %v",
			params.KnowledgeBaseIDs,
		)
		placeholders := make([]string, len(params.KnowledgeBaseIDs))
		paramStart := len(allVars) + 1
		for i := range params.KnowledgeBaseIDs {
			placeholders[i] = fmt.Sprintf("$%d", paramStart+i)
			allVars = append(allVars, params.KnowledgeBaseIDs[i])
		}
		whereParts = append(whereParts, fmt.Sprintf("knowledge_base_id IN (%s)",
			strings.Join(placeholders, ", ")))
	}
	if len(params.KnowledgeIDs) > 0 {
		logger.GetLogger(ctx).Debugf(
			"[Postgres] Filtering vector search by knowledge IDs: %v",
			params.KnowledgeIDs,
		)
		placeholders := make([]string, len(params.KnowledgeIDs))
		paramStart := len(allVars) + 1
		for i := range params.KnowledgeIDs {
			placeholders[i] = fmt.Sprintf("$%d", paramStart+i)
			allVars = append(allVars, params.KnowledgeIDs[i])
		}
		whereParts = append(whereParts, fmt.Sprintf("knowledge_id IN (%s)",
			strings.Join(placeholders, ", ")))
	}
	// Filter by tag IDs if specified
	if len(params.TagIDs) > 0 {
		logger.GetLogger(ctx).Debugf(
			"[Postgres] Filtering vector search by tag IDs: %v",
			params.TagIDs,
		)
		placeholders := make([]string, len(params.TagIDs))
		paramStart := len(allVars) + 1
		for i := range params.TagIDs {
			placeholders[i] = fmt.Sprintf("$%d", paramStart+i)
			allVars = append(allVars, params.TagIDs[i])
		}
		whereParts = append(whereParts, fmt.Sprintf("tag_id IN (%s)",
			strings.Join(placeholders, ", ")))
	}

	// is_enabled filter
	whereParts = append(whereParts, fmt.Sprintf("(is_enabled IS NULL OR is_enabled = $%d)", len(allVars)+1))
	allVars = append(allVars, true)
	if len(params.ExcludeGeneratedQuestionKBIDs) > 0 {
		placeholders := make([]string, len(params.ExcludeGeneratedQuestionKBIDs))
		paramStart := len(allVars) + 1
		for i, id := range params.ExcludeGeneratedQuestionKBIDs {
			placeholders[i] = fmt.Sprintf("$%d", paramStart+i)
			allVars = append(allVars, id)
		}
		whereParts = append(whereParts, fmt.Sprintf(
			"NOT (knowledge_base_id IN (%s) AND %s)",
			strings.Join(placeholders, ", "),
			types.GeneratedQuestionRowPredicate(""),
		))
	}

	// An ordered vector scan can check the ACL by document as it visits
	// candidates. Exact ranking can still use the set-oriented predicate.
	nativeWhereClause := "WHERE " + strings.Join(whereParts, " AND ")
	whereClause := nativeWhereClause
	orderedWhereClause := nativeWhereClause
	firstACLParameter := len(allVars) + 1
	if protected {
		exactFilter, vars := predicate.SQL(firstACLParameter)
		orderedFilter, _ := predicate.OrderedVectorSQL(firstACLParameter)
		whereClause += " AND " + exactFilter
		orderedWhereClause += " AND " + orderedFilter
		allVars = append(allVars, vars...)
	}

	// Expand TopK to get more candidates before threshold filtering.
	//
	// HNSW requires `ef_search >= LIMIT`, and a very large LIMIT (e.g. 1000)
	// forces HNSW to walk a near-exhaustive portion of the graph, often making
	// it slower than a sequential scan and pushing the planner to pick Seq Scan
	// even when an index exists. 200 is a good sweet spot: it gives enough
	// headroom for threshold/filter post-processing without ballooning ef_search.
	expandedTopK := params.TopK * 2
	if expandedTopK < 100 {
		expandedTopK = 100 // Minimum 100 candidates
	}
	if expandedTopK > 200 {
		expandedTopK = 200 // Maximum 200 candidates (keeps HNSW efficient)
	}
	if expandedTopK < params.TopK {
		expandedTopK = params.TopK // Ensure subquery limit is at least final limit
	}

	// Optimized query: Use subquery to calculate distance once.
	//
	// IMPORTANT: The HNSW index in this project is built on the EXPRESSION
	//   (embedding::halfvec(<dim>)) halfvec_cosine_ops
	// because the `embedding` column itself is `halfvec` without a fixed dimension
	// (so the table can store multiple embedding sizes such as 798 / 3584 / ...).
	//
	// pgvector requires the ORDER BY expression to match the indexed expression
	// EXACTLY, otherwise the planner falls back to a sequential scan. The
	// `embedding::halfvec(%d)` cast on both sides of `<=>` is therefore NOT
	// redundant — it is the only way to make the HNSW index get used at all.
	// See: pgvector issues #702, #835 and ParadeDB "indexing-expressions" docs.
	subqueryLimitParam := len(allVars) + 1
	thresholdParam := len(allVars) + 2
	finalLimitParam := len(allVars) + 3

	querySQL := fmt.Sprintf(`
		SELECT 
			id, content, source_id, source_type, chunk_id, knowledge_id, knowledge_base_id, tag_id,
			(1 - distance) as score
		FROM (
			SELECT 
				id, content, source_id, source_type, chunk_id, knowledge_id, knowledge_base_id, tag_id,
				embedding::halfvec(%[1]d) <=> $1::halfvec(%[1]d) as distance
			FROM embeddings
			%[2]s
			ORDER BY embedding::halfvec(%[1]d) <=> $1::halfvec(%[1]d)
			LIMIT $%[3]d
		) AS candidates
		WHERE distance <= $%[4]d
		ORDER BY distance ASC
		LIMIT $%[5]d
	`, dimension, orderedWhereClause, subqueryLimitParam, thresholdParam, finalLimitParam)

	allVars = append(allVars, expandedTopK)       // LIMIT in subquery
	allVars = append(allVars, 1-params.Threshold) // Distance threshold
	allVars = append(allVars, params.TopK)        // Final LIMIT

	var embeddingDBList []pgVectorWithScore
	exactQuery := func(source string) string {
		// Materialize scores before sorting to preserve exact ranking without
		// keeping a full embedding for every authorized row.
		return fmt.Sprintf(`
			WITH authorized AS MATERIALIZED (
				SELECT id, embedding::halfvec(%[1]d) <=> $1::halfvec(%[1]d) AS distance
				FROM (%[2]s) AS eligible
			), nearest AS (
				SELECT id, distance
				FROM authorized
				ORDER BY distance ASC, id ASC
				LIMIT $%[3]d
			)
			SELECT e.id, e.content, e.source_id, e.source_type, e.chunk_id, e.knowledge_id,
			       e.knowledge_base_id, e.tag_id, nearest.distance, (1 - nearest.distance) AS score
			FROM nearest JOIN embeddings e ON e.id = nearest.id
			WHERE nearest.distance <= $%[4]d
			ORDER BY nearest.distance ASC, nearest.id ASC
			LIMIT $%[5]d
		`, dimension, source, subqueryLimitParam, thresholdParam, finalLimitParam)
	}

	var usedSparsePlan bool
	if protected && len(params.KnowledgeIDs) == 0 {
		source := fmt.Sprintf(`
			SELECT matched.id, matched.embedding
			FROM sparse_document_ids candidates
			CROSS JOIN LATERAL (
				SELECT id, embedding FROM embeddings %s
				  AND embeddings.knowledge_id = candidates.knowledge_id
				OFFSET 0
			) matched
		`, whereClause)
		sparseSQL, sparseArgs := predicate.SparseRankingSQL(len(allVars)+1, exactQuery(source))
		var rows []struct {
			Vector   pgVectorWithScore `gorm:"embedded"`
			IsSparse bool
			HasHit   bool
		}
		if err := g.db.WithContext(ctx).Raw(sparseSQL, append(allVars, sparseArgs...)...).
			Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			usedSparsePlan = row.IsSparse
			if row.HasHit {
				embeddingDBList = append(embeddingDBList, row.Vector)
			}
		}
	}

	if !usedSparsePlan {
		// HNSW's `ef_search` defaults to 40, which is much smaller than our
		// `expandedTopK` budget (up to 1000). Without raising it, HNSW would only
		// return ~40 candidates per scan and our outer threshold/filter step would
		// silently lose recall. `SET LOCAL` requires a transaction so we wrap the
		// query in one. We never write inside this transaction, so the cost is
		// negligible.
		efSearch := expandedTopK
		if efSearch < 40 {
			efSearch = 40
		}

		var retryWithoutHNSWSettings bool

		err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec(fmt.Sprintf("SET LOCAL hnsw.ef_search = %d", efSearch)).Error; err != nil {
				// Treat as non-fatal: pgvector should always expose this GUC, but if
				// for any reason it does not we still want the query to run (just
				// with default recall). We must rollback first because a failed
				// statement aborts the transaction in PostgreSQL.
				logger.GetLogger(ctx).Warnf("[Postgres] Failed to set hnsw.ef_search=%d: %v", efSearch, err)
				retryWithoutHNSWSettings = strings.Contains(err.Error(), "hnsw.ef_search")
				return err
			}
			// pgvector >= 0.8 supports iterative scan, which keeps pulling more
			// candidates from HNSW until the post-filter (knowledge_base_id /
			// knowledge_id / tag_id / is_enabled) yields enough rows. Without it,
			// HNSW returns at most ef_search candidates and the outer filter may
			// silently lose recall when the filter is selective.
			// Best-effort: ignore failure on older pgvector versions.
			if err := tx.Exec("SET LOCAL hnsw.iterative_scan = strict_order").Error; err != nil {
				logger.GetLogger(ctx).Debugf("[Postgres] hnsw.iterative_scan not available: %v", err)
				retryWithoutHNSWSettings = strings.Contains(err.Error(), "hnsw.iterative_scan")
				// abort transaction and let the fallback path below handle it.
				return err
			}
			return tx.Raw(querySQL, allVars...).Scan(&embeddingDBList).Error
		})

		// Fallback: if the transaction failed because of an unsupported GUC (e.g.
		// older pgvector that doesn't have hnsw.ef_search or hnsw.iterative_scan),
		// retry the query without the SETs after Transaction has rolled back.
		// Begin, query, and commit failures must not select this compatibility
		// fallback, even when their diagnostics mention an HNSW setting.
		if err != nil && len(embeddingDBList) == 0 && retryWithoutHNSWSettings {
			logger.GetLogger(ctx).Warnf("[Postgres] Retrying vector query without HNSW GUC overrides: %v", err)
			err = g.db.WithContext(ctx).Raw(querySQL, allVars...).Scan(&embeddingDBList).Error
		}

		if err == gorm.ErrRecordNotFound {
			logger.GetLogger(ctx).Warnf("[Postgres] No vector matches found that meet threshold %.4f", params.Threshold)
			return nil, nil
		}
		if err != nil {
			logger.GetLogger(ctx).Errorf("[Postgres] Vector retrieval failed: %v", err)
			return nil, err
		}

		// Iterative scans may stop before finding enough authorized rows.
		if protected && len(embeddingDBList) < int(params.TopK) {
			logger.GetLogger(ctx).Debugf("[Postgres] Completing ACL vector retrieval with exact ranking")
			source := "SELECT id, embedding FROM embeddings " + whereClause
			if len(params.KnowledgeIDs) == 0 && len(params.TagIDs) == 0 {
				// Evaluate document ACLs once per document, even when multiple
				// chunks have embeddings. Bind the resulting set to both IDs.
				source = fmt.Sprintf(`
					WITH acl_documents(document_id, base_id) AS MATERIALIZED (%s)
					SELECT embeddings.id, embeddings.embedding
					FROM embeddings
					%s
					AND ((embeddings.knowledge_id, embeddings.knowledge_base_id) IN (
						SELECT document_id, base_id FROM acl_documents
					)) IS TRUE
				`, predicate.AuthorizedDocumentsSQL(firstACLParameter), nativeWhereClause)
			}
			var exact []pgVectorWithScore
			if err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				// Compilation can dominate exact ACL recovery for generic plans.
				// Limit the setting to this fallback and its connection.
				if err := tx.Exec("SET LOCAL jit = off").Error; err != nil {
					return err
				}
				return tx.Raw(exactQuery(source), allVars...).Scan(&exact).Error
			}); err != nil {
				return nil, err
			}
			embeddingDBList = exact
		}
	}

	// Apply final TopK limit (in case we got more results than needed)
	if len(embeddingDBList) > int(params.TopK) {
		embeddingDBList = embeddingDBList[:params.TopK]
	}

	logger.GetLogger(ctx).Infof("[Postgres] Vector retrieval found %d results", len(embeddingDBList))
	results := make([]*types.IndexWithScore, len(embeddingDBList))
	const maxVectorResultLog = 8
	for i := range embeddingDBList {
		results[i] = fromDBVectorEmbeddingWithScore(&embeddingDBList[i], types.MatchTypeEmbedding)
		if i < maxVectorResultLog {
			logger.GetLogger(ctx).Debugf("[Postgres] Vector search result %d: chunk_id %s, score %.4f",
				i, results[i].ChunkID, results[i].Score)
		}
	}
	if len(results) > maxVectorResultLog {
		logger.GetLogger(ctx).Debugf(
			"[Postgres] Vector search result summary: total=%d logged=%d truncated=%d",
			len(results), maxVectorResultLog, len(results)-maxVectorResultLog,
		)
	}
	return []*types.RetrieveResult{
		{
			Results:             results,
			RetrieverEngineType: types.PostgresRetrieverEngineType,
			RetrieverType:       types.VectorRetrieverType,
			Error:               nil,
		},
	}, nil
}

// CopyIndices copies index data
func (g *pgRepository) CopyIndices(ctx context.Context,
	sourceKnowledgeBaseID string,
	sourceToTargetKBIDMap map[string]string,
	sourceToTargetChunkIDMap map[string]string,
	targetKnowledgeBaseID string,
	dimension int,
	knowledgeType string,
) error {
	logger.GetLogger(ctx).Infof(
		"[Postgres] Copying indices, source knowledge base: %s, target knowledge base: %s, mapping count: %d",
		sourceKnowledgeBaseID, targetKnowledgeBaseID, len(sourceToTargetChunkIDMap),
	)

	if len(sourceToTargetChunkIDMap) == 0 {
		logger.GetLogger(ctx).Warnf("[Postgres] Mapping is empty, no need to copy")
		return nil
	}

	// Only the mapped knowledge is copied (callers clone one document at a
	// time), so filter on it instead of paging the whole source knowledge
	// base. Keyset pagination on id keeps pages stable; OFFSET without an
	// ORDER BY could skip or repeat rows.
	sourceKnowledgeIDs := make([]string, 0, len(sourceToTargetKBIDMap))
	for sourceKnowledgeID := range sourceToTargetKBIDMap {
		sourceKnowledgeIDs = append(sourceKnowledgeIDs, sourceKnowledgeID)
	}

	// Batch processing parameters
	batchSize := 500 // Number of records to process per batch
	var lastID uint  // Keyset cursor
	totalCopied := 0 // Total number of copied records

	for {
		// Paginated query for source data
		var sourceVectors []*pgVector
		if err := g.db.WithContext(ctx).
			Where("knowledge_base_id = ? AND knowledge_id IN ? AND id > ?",
				sourceKnowledgeBaseID, sourceKnowledgeIDs, lastID).
			Order("id").
			Limit(batchSize).
			Find(&sourceVectors).Error; err != nil {
			logger.GetLogger(ctx).Errorf("[Postgres] Failed to query source index data: %v", err)
			return err
		}

		// If no more data, exit the loop
		if len(sourceVectors) == 0 {
			if lastID == 0 {
				logger.GetLogger(ctx).Warnf("[Postgres] No source index data found")
			}
			break
		}

		batchCount := len(sourceVectors)
		logger.GetLogger(ctx).Infof(
			"[Postgres] Found %d source index data, batch start after id: %d",
			batchCount, lastID,
		)

		// Create target vector index
		targetVectors := make([]*pgVector, 0, batchCount)
		for _, sourceVector := range sourceVectors {
			// Get the mapped target chunk ID
			targetChunkID, ok := sourceToTargetChunkIDMap[sourceVector.ChunkID]
			if !ok {
				logger.GetLogger(ctx).Warnf(
					"[Postgres] Source chunk %s not found in target chunk mapping, skipping",
					sourceVector.ChunkID,
				)
				continue
			}

			// Get the mapped target knowledge ID
			targetKnowledgeID, ok := sourceToTargetKBIDMap[sourceVector.KnowledgeID]
			if !ok {
				logger.GetLogger(ctx).Warnf(
					"[Postgres] Source knowledge %s not found in target knowledge mapping, skipping",
					sourceVector.KnowledgeID,
				)
				continue
			}

			// Handle SourceID transformation for generated questions
			// Generated questions have SourceID format: {chunkID}-{questionID}
			// Regular chunks have SourceID == ChunkID
			var targetSourceID string
			if sourceVector.SourceID == sourceVector.ChunkID {
				// Regular chunk, use targetChunkID as SourceID
				targetSourceID = targetChunkID
			} else if strings.HasPrefix(sourceVector.SourceID, sourceVector.ChunkID+"-") {
				// This is a generated question, preserve the questionID part
				questionID := strings.TrimPrefix(sourceVector.SourceID, sourceVector.ChunkID+"-")
				targetSourceID = fmt.Sprintf("%s-%s", targetChunkID, questionID)
			} else {
				// For other complex scenarios, generate new unique SourceID
				targetSourceID = uuid.New().String()
			}

			// Create new vector index, copy the content and vector of the source index
			targetVector := &pgVector{
				Content:         sourceVector.Content,
				SourceID:        targetSourceID, // Handle SourceID transformation properly
				SourceType:      sourceVector.SourceType,
				ChunkID:         targetChunkID,         // Update to target chunk ID
				KnowledgeID:     targetKnowledgeID,     // Update to target knowledge ID
				KnowledgeBaseID: targetKnowledgeBaseID, // Update to target knowledge base ID
				Dimension:       sourceVector.Dimension,
				Embedding:       sourceVector.Embedding, // Copy the vector embedding directly, avoid recalculation
				IsEnabled:       sourceVector.IsEnabled,
			}

			targetVectors = append(targetVectors, targetVector)
		}

		// Batch insert target vector index
		if len(targetVectors) > 0 {
			if err := g.db.WithContext(ctx).
				Clauses(clause.OnConflict{DoNothing: true}).Create(targetVectors).Error; err != nil {
				logger.GetLogger(ctx).Errorf("[Postgres] Failed to batch create target index: %v", err)
				return err
			}

			totalCopied += len(targetVectors)
			logger.GetLogger(ctx).Infof(
				"[Postgres] Successfully copied batch data, batch size: %d, total copied: %d",
				len(targetVectors),
				totalCopied,
			)
		}

		// Move to the next batch
		lastID = sourceVectors[batchCount-1].ID

		// If the number of returned records is less than the requested size, it means the last page has been reached
		if batchCount < batchSize {
			break
		}
	}

	logger.GetLogger(ctx).Infof("[Postgres] Index copying completed, total copied: %d", totalCopied)
	return nil
}

// BatchUpdateChunkEnabledStatus updates the enabled status of chunks in batch
func (g *pgRepository) BatchUpdateChunkEnabledStatus(ctx context.Context, chunkStatusMap map[string]bool) error {
	if len(chunkStatusMap) == 0 {
		logger.GetLogger(ctx).Warnf("[Postgres] Chunk status map is empty, skipping update")
		return nil
	}

	logger.GetLogger(ctx).Infof("[Postgres] Batch updating chunk enabled status, count: %d", len(chunkStatusMap))

	// Group chunks by enabled status for batch updates
	enabledChunkIDs := make([]string, 0)
	disabledChunkIDs := make([]string, 0)

	for chunkID, enabled := range chunkStatusMap {
		if enabled {
			enabledChunkIDs = append(enabledChunkIDs, chunkID)
		} else {
			disabledChunkIDs = append(disabledChunkIDs, chunkID)
		}
	}

	// Batch update enabled chunks
	if len(enabledChunkIDs) > 0 {
		result := g.db.WithContext(ctx).Model(&pgVector{}).
			Where("chunk_id IN ?", enabledChunkIDs).
			Update("is_enabled", true)
		if result.Error != nil {
			logger.GetLogger(ctx).Errorf("[Postgres] Failed to update enabled chunks: %v", result.Error)
			return result.Error
		}
		logger.GetLogger(ctx).
			Infof("[Postgres] Updated %d chunks to enabled, rows affected: %d", len(enabledChunkIDs), result.RowsAffected)
	}

	// Batch update disabled chunks
	if len(disabledChunkIDs) > 0 {
		result := g.db.WithContext(ctx).Model(&pgVector{}).
			Where("chunk_id IN ?", disabledChunkIDs).
			Update("is_enabled", false)
		if result.Error != nil {
			logger.GetLogger(ctx).Errorf("[Postgres] Failed to update disabled chunks: %v", result.Error)
			return result.Error
		}
		logger.GetLogger(ctx).
			Infof("[Postgres] Updated %d chunks to disabled, rows affected: %d", len(disabledChunkIDs), result.RowsAffected)
	}

	logger.GetLogger(ctx).Infof("[Postgres] Successfully batch updated chunk enabled status")
	return nil
}

// BatchUpdateChunkTagID updates the tag ID of chunks in batch
func (g *pgRepository) BatchUpdateChunkTagID(ctx context.Context, chunkTagMap map[string]string) error {
	if len(chunkTagMap) == 0 {
		logger.GetLogger(ctx).Warnf("[Postgres] Chunk tag map is empty, skipping update")
		return nil
	}

	logger.GetLogger(ctx).Infof("[Postgres] Batch updating chunk tag ID, count: %d", len(chunkTagMap))

	// Group chunks by tag ID for batch updates
	tagGroups := make(map[string][]string)
	for chunkID, tagID := range chunkTagMap {
		tagGroups[tagID] = append(tagGroups[tagID], chunkID)
	}

	// Batch update chunks for each tag ID
	for tagID, chunkIDs := range tagGroups {
		result := g.db.WithContext(ctx).Model(&pgVector{}).
			Where("chunk_id IN ?", chunkIDs).
			Update("tag_id", tagID)
		if result.Error != nil {
			logger.GetLogger(ctx).Errorf("[Postgres] Failed to update chunks with tag_id %s: %v", tagID, result.Error)
			return result.Error
		}
		logger.GetLogger(ctx).
			Infof("[Postgres] Updated %d chunks to tag_id=%s, rows affected: %d", len(chunkIDs), tagID, result.RowsAffected)
	}

	logger.GetLogger(ctx).Infof("[Postgres] Successfully batch updated chunk tag ID")
	return nil
}

func generatedQuestionExclusionClause(kbIDs []string) clause.Expression {
	if len(kbIDs) == 0 {
		return nil
	}
	placeholders := make([]string, len(kbIDs))
	vars := make([]interface{}, len(kbIDs))
	for i, id := range kbIDs {
		placeholders[i] = "?"
		vars[i] = id
	}
	// ParadeDB can reject score-ordered BM25 queries with column comparisons
	// in the filter. Use a prefix test for generated-question source IDs.
	//
	// The prefix is built with concat(), not the || operator: inside a BM25
	// query ParadeDB parses || as its own "match any" operator, so
	// `chunk_id || '-'` produced "Unsupported query shape (SQLSTATE XX000)"
	// and took the whole keyword channel down with it.
	return clause.Expr{
		SQL: fmt.Sprintf(
			"NOT (knowledge_base_id IN (%s) AND source_type = %d AND chunk_id <> '' "+
				"AND starts_with(source_id, concat(chunk_id, '-')))",
			strings.Join(placeholders, ", "),
			types.ChunkSourceType,
		),
		Vars: vars,
	}
}
