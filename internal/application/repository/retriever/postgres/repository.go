package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// pgRepository implements PostgreSQL-based retrieval operations
type pgRepository struct {
	db *gorm.DB // Database connection
}

// NewPostgresRetrieveEngineRepository creates a new PostgreSQL retriever repository
func NewPostgresRetrieveEngineRepository(db *gorm.DB) interfaces.RetrieveEngineRepository {
	logger.GetLogger(context.Background()).Info("[Postgres] Initializing PostgreSQL retriever engine repository")
	return &pgRepository{db: db}
}

// EngineType returns the retriever engine type (PostgreSQL)
func (g *pgRepository) EngineType() types.RetrieverEngineType {
	return types.PostgresRetrieverEngineType
}

// Support returns supported retriever types (keywords and vector)
func (g *pgRepository) Support() []types.RetrieverType {
	return []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType}
}

// calculateIndexStorageSize calculates storage size for a single index entry
func (g *pgRepository) calculateIndexStorageSize(embeddingDB *pgVector) int64 {
	return EstimateIndexStorageSize(embeddingDB.Content, embeddingDB.Dimension)
}

// EstimateIndexStorageSize is the shared accounting rule for normal indexing
// and fenced source publication. Keep both writers on the existing quota model.
func EstimateIndexStorageSize(content string, dimension int) int64 {
	// 1. Text content size
	contentSizeBytes := int64(len(content))

	// 2. Vector storage size (2 bytes per dimension for half-precision float)
	var vectorSizeBytes int64 = 0
	if dimension > 0 {
		vectorSizeBytes = int64(dimension * 2)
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

// A scoped worker must never claim a pre-existing source ID owned by another
// document. Check the conflicting row in PostgreSQL itself, under the upsert's
// row lock, rather than trusting IndexInfo or an earlier ownership query.
func exactDocumentUpsert(ctx context.Context) clause.OnConflict {
	conflict := upsertBySource
	if _, _, _, scoped := types.ExactDocumentIdentity(ctx); scoped {
		conflict.Where = clause.Where{Exprs: []clause.Expression{clause.Expr{
			SQL: "embeddings.knowledge_id=EXCLUDED.knowledge_id AND " +
				"embeddings.knowledge_base_id=EXCLUDED.knowledge_base_id",
		}}}
	}
	return conflict
}

func saveExactDocumentVectors(ctx context.Context, tx *gorm.DB, rows []*pgVector) error {
	if _, _, _, scoped := types.ExactDocumentIdentity(ctx); scoped {
		for _, row := range rows {
			row.IsEnabled = false
		}
	}
	result := tx.Clauses(exactDocumentUpsert(ctx)).Create(rows)
	if result.Error != nil {
		return result.Error
	}
	if _, _, _, scoped := types.ExactDocumentIdentity(ctx); scoped && result.RowsAffected != int64(len(rows)) {
		return types.ErrExactDocumentScope
	}
	return nil
}

// Save stores a single index entry
func (g *pgRepository) Save(ctx context.Context, indexInfo *types.IndexInfo, additionalParams map[string]any) error {
	if err := validateEmbeddingParams([]*types.IndexInfo{indexInfo}, additionalParams); err != nil {
		return err
	}
	logger.GetLogger(ctx).Debugf("[Postgres] Saving index for source ID: %s", indexInfo.SourceID)
	embeddingDB := toDBVectorEmbedding(indexInfo, additionalParams)
	tenant, _, _, _ := types.ExactDocumentIdentity(ctx)
	err := types.WithExactDocumentWrite(ctx, g.db, tenant, indexInfo.KnowledgeID, indexInfo.KnowledgeBaseID,
		func(tx *gorm.DB) error { return saveExactDocumentVectors(ctx, tx, []*pgVector{embeddingDB}) })
	if err != nil {
		logger.GetLogger(ctx).Errorf("[Postgres] Failed to save index: %v", err)
		return err
	}
	logger.GetLogger(ctx).Infof("[Postgres] Successfully saved index for source ID: %s", indexInfo.SourceID)
	return nil
}

// BatchSave stores multiple index entries in batch
func (g *pgRepository) BatchSave(
	ctx context.Context, indexInfoList []*types.IndexInfo, additionalParams map[string]any,
) error {
	if len(indexInfoList) == 0 {
		return nil
	}
	if err := validateEmbeddingParams(indexInfoList, additionalParams); err != nil {
		return err
	}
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
	write := func(tx *gorm.DB) error { return saveExactDocumentVectors(ctx, tx, indexInfoDBList) }
	var err error
	if handled, ordinaryErr := types.OrdinaryEmbeddingWrite(ctx, g.db, write); handled {
		return ordinaryErr
	}
	if tenant, knowledge, kb, scoped := types.ExactDocumentIdentity(ctx); scoped {
		// A document capability covers one identity. Validate every input,
		// including rows superseded by deduplication, before opening the tx.
		for _, info := range indexInfoList {
			if info.KnowledgeID != knowledge || info.KnowledgeBaseID != kb {
				return types.ErrExactDocumentScope
			}
		}
		// The protocol row locks remain held throughout this transaction. Two
		// checks cover the whole batch; repeating the same locked authorization
		// per index needlessly blocks the lease heartbeat for large documents.
		err = types.WithExactDocumentWrite(ctx, g.db, tenant, knowledge, kb, write)
	} else {
		err = write(g.db.WithContext(ctx))
	}
	if err != nil {
		logger.GetLogger(ctx).Errorf("[Postgres] Batch save failed: %v", err)
		return err
	}
	logger.GetLogger(ctx).Infof("[Postgres] Successfully batch saved %d indices", len(indexInfoList))
	return nil
}

// DeleteByChunkIDList deletes indices by chunk IDs
func (g *pgRepository) DeleteByChunkIDList(ctx context.Context, chunkIDList []string, dimension int, knowledgeType string) error {
	if _, _, _, scoped := types.ExactDocumentIdentity(ctx); scoped {
		return types.ErrExactDocumentScope
	}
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
	if _, _, _, scoped := types.ExactDocumentIdentity(ctx); scoped {
		return types.ErrExactDocumentScope
	}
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
	if _, _, _, scoped := types.ExactDocumentIdentity(ctx); scoped {
		return types.ErrExactDocumentScope
	}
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
	if _, err := types.CheckExactPublishedDocumentRead(ctx); err != nil {
		return nil, err
	}
	results, err := g.keywordsRetrieve(ctx, params)
	if err != nil {
		return nil, err
	}
	if _, err = types.CheckExactPublishedDocumentRead(ctx); err != nil {
		return nil, err
	}
	return results, nil
}

func (g *pgRepository) keywordsRetrieve(
	ctx context.Context, params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	var guardErr error
	params, guardErr = access.GuardDocumentRetrieval(ctx, types.PostgresRetrieverEngineType, params)
	if guardErr != nil {
		return nil, guardErr
	}
	logger.GetLogger(ctx).Infof("[Postgres] Keywords retrieval: query=%s, topK=%d", params.Query, params.TopK)
	conds := make([]clause.Expression, 0)
	if predicate := types.EvaluationCorpusSQL(g.db, "embeddings.knowledge_base_id", "?", "?"); predicate != "" {
		tenant, kb := types.EvaluationCorpusAccess(ctx)
		conds = append(conds, clause.Expr{SQL: predicate, Vars: []any{kb, tenant}})
	}
	if types.PrivateKBGuardsEnabled(g.db) {
		conds = append(conds, clause.Expr{
			SQL: privateSourceCandidatePredicate("?"), Vars: []any{types.PrivateKBReadUser(ctx)},
		})
	}
	if types.LegacyReadGuardsEnabled(g.db) {
		conds = append(conds, clause.Expr{SQL: legacySourceCandidatePredicate(ctx)})
	}
	if tenant, protected := access.PortalRetrievalTenant(ctx); protected {
		conds = append(conds, clause.Expr{SQL: portalCanonicalPredicate("?", access.PortalRetrievalPublic(ctx), access.PortalRetrievalPublishedDefaults(ctx)), Vars: []interface{}{tenant, types.ChunkSourceType}})
	}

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

	// Keep complex authorization predicates outside ParadeDB's custom scan.
	// Its OR pushdown can drop correlated predicates in 0.22.2. A MATERIALIZED
	// lexical relation below keeps native PostgreSQL authorization BEFORE LIMIT.
	guarded := types.LegacyReadGuardsEnabled(g.db) || types.PrivateKBGuardsEnabled(g.db)
	guarded = guarded || types.EvaluationCorpusGuardsEnabled(g.db)
	_, portalProtected := access.PortalRetrievalTenant(ctx)
	guarded = guarded || portalProtected
	if !guarded {
		conds = append(conds, clause.Expr{SQL: "content ||| ?", Vars: []interface{}{params.Query}})
	}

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
	contentProjection := "content"
	if _, protected := access.PortalRetrievalTenant(ctx); protected {
		contentProjection = portalCanonicalTextProjection() + " AS content"
	}
	query := g.db.WithContext(ctx)
	columns := []string{"paradedb.score(id) as score", "id", contentProjection, "source_id", "source_type", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id"}
	var err error
	bm25Done := perftrace.Measure(ctx, perftrace.BM25SQL)
	if portalProtected && bulkPortalVector(ctx) {
		sql, vars, buildErr := g.portalOrderedKeywordSQL(ctx, params, conds, columns)
		if buildErr != nil {
			bm25Done()
			return nil, buildErr
		}
		err = portalKeywordQuerySession(query, func(tx *gorm.DB) error {
			return tx.Raw("?", clause.Expr{SQL: sql, Vars: vars}).Scan(&embeddingDBList).Error
		})
	} else if guarded {
		columns[0] = "score"
		outer := query.Session(&gorm.Session{DryRun: true}).Table("lexical AS embeddings").Clauses(conds...).Select(columns).Limit(int(params.TopK)).Find(&embeddingDBList).Statement
		vars := append([]interface{}{}, outer.Vars...)
		vars = append(vars, params.Query)
		lexicalWhere := fmt.Sprintf("content ||| $%d", len(vars))
		// A coarse optimization only: the authoritative KB/ID/tenant/state checks
		// remain outside the materialization as well. No pre-authorization LIMIT.
		lexicalWhere, vars, err = g.lexicalSearchScope(ctx, lexicalWhere, vars, params)
		if err != nil {
			bm25Done()
			return nil, err
		}
		sql := "WITH lexical AS MATERIALIZED (SELECT embeddings.*,paradedb.score(id) AS score FROM embeddings WHERE " + lexicalWhere + ") " + outer.SQL.String()
		// Force positional expression handling: Raw otherwise interprets the
		// native @@@ operator as named-argument syntax and drops dollar bindings.
		err = query.Raw("?", clause.Expr{SQL: sql, Vars: vars}).Scan(&embeddingDBList).Error
	} else {
		err = query.Clauses(conds...).Select(columns).Limit(int(params.TopK)).Find(&embeddingDBList).Error
	}

	bm25Done()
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
		types.RecordLegacyCandidateRead(ctx, results[i].KnowledgeBaseID)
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
	if _, err := types.CheckExactPublishedDocumentRead(ctx); err != nil {
		return nil, err
	}
	results, err := g.vectorRetrieve(ctx, params)
	if err != nil {
		return nil, err
	}
	if _, err = types.CheckExactPublishedDocumentRead(ctx); err != nil {
		return nil, err
	}
	return results, nil
}

func (g *pgRepository) vectorRetrieve(
	ctx context.Context, params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	var guardErr error
	params, guardErr = access.GuardDocumentRetrieval(ctx, types.PostgresRetrieverEngineType, params)
	if guardErr != nil {
		return nil, guardErr
	}
	if _, protected := access.PortalRetrievalTenant(ctx); protected && (len(params.Embedding) == 0 || len(params.Embedding) > 4096) {
		return nil, access.ErrDocumentFilterDenied
	}
	logger.GetLogger(ctx).Infof("[Postgres] Vector retrieval: dim=%d, topK=%d, threshold=%.4f",
		len(params.Embedding), params.TopK, params.Threshold)

	dimension := len(params.Embedding)
	queryVector := pgvector.NewHalfVector(params.Embedding)
	if tenant, protected := access.PortalRetrievalTenant(ctx); protected {
		// Do not silently report a successful empty/partial vector search when
		// the certified KB contains only a historical, incompatible dimension.
		// These probes see the same canonical authorized relation as candidates;
		// it cannot inspect another tenant/KB or cause a model fallback.
		var shape struct {
			Incompatible bool
			Matching     bool
		}
		relation := func() *gorm.DB {
			q := g.db.WithContext(ctx).Table("embeddings").Select("1").
				Where(portalDimensionCanonicalPredicate("?", access.PortalRetrievalPublic(ctx),
					access.PortalRetrievalPublishedDefaults(ctx)), tenant, types.ChunkSourceType).
				Where("knowledge_base_id IN ?", params.KnowledgeBaseIDs).
				Where("is_enabled IS NULL OR is_enabled = true")
			if len(params.KnowledgeIDs) > 0 {
				q = q.Where("knowledge_id IN ?", params.KnowledgeIDs)
			}
			return q
		}
		// NULL dimensions were included in COUNT(*) but not COUNT FILTER.
		// IS DISTINCT FROM preserves their incompatible (fail-closed) result.
		incompatible := relation().Where("dimension IS DISTINCT FROM ?", dimension)
		matching := relation().Where("dimension = ?", dimension)
		dimensionDone := perftrace.Measure(ctx, perftrace.DimensionSQL)
		if access.PortalRetrievalGrouped(ctx) {
			err := g.portalGroupedVectorDimensions(ctx, params, dimension, relation)
			dimensionDone()
			if err != nil {
				return nil, err
			}
		} else {
			err := portalDimensionQuerySession(g.db.WithContext(ctx), func(tx *gorm.DB) error {
				return tx.Raw("SELECT EXISTS (?) AS incompatible, EXISTS (?) AS matching",
					incompatible, matching).Scan(&shape).Error
			})
			dimensionDone()
			if err != nil {
				return nil, err
			}
			if shape.Incompatible || !shape.Matching && access.PortalRetrievalHasDocuments(ctx) {
				return nil, fmt.Errorf("personal MCP vector index dimension does not match the bound model")
			}
		}
	}

	// Build WHERE conditions for filtering
	whereParts := make([]string, 0)
	bulkPortal := bulkPortalVector(ctx)
	var portalTenantPlaceholder string
	var portalChunkScopes []string
	allVars := make([]interface{}, 0)

	// Add query vector first (used in ORDER BY for HNSW index)
	allVars = append(allVars, queryVector)

	// Dimension filter (required for HNSW index WHERE clause)
	whereParts = append(whereParts, fmt.Sprintf("dimension = $%d", len(allVars)+1))
	allVars = append(allVars, dimension)
	if tenant, protected := access.PortalRetrievalTenant(ctx); protected {
		portalTenantPlaceholder = fmt.Sprintf("$%d", len(allVars)+1)
		if !bulkPortal {
			whereParts = append(whereParts, portalCanonicalPredicate(portalTenantPlaceholder,
				access.PortalRetrievalPublic(ctx), access.PortalRetrievalPublishedDefaults(ctx)))
		}
		allVars = append(allVars, tenant, types.ChunkSourceType)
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
		portalChunkScopes = append(portalChunkScopes, fmt.Sprintf("acl_c.knowledge_base_id IN (%s)",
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
		portalChunkScopes = append(portalChunkScopes, fmt.Sprintf("acl_c.knowledge_id IN (%s)",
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

	if types.LegacyReadGuardsEnabled(g.db) {
		if bulkPortal {
			whereParts = append(whereParts, portalBulkSourcePredicate(ctx))
		} else {
			whereParts = append(whereParts, legacySourceCandidatePredicate(ctx))
		}
	}
	if types.PrivateKBGuardsEnabled(g.db) {
		placeholder := fmt.Sprintf("$%d", len(allVars)+1)
		if bulkPortal {
			whereParts = append(whereParts, portalExcludedSet("embeddings.knowledge_base_id",
				"SELECT kb_id FROM feishu_private_kbs WHERE kb_id IS NOT NULL AND owner_id <> "+placeholder))
		} else {
			whereParts = append(whereParts, privateSourceCandidatePredicate(placeholder))
		}
		allVars = append(allVars, types.PrivateKBReadUser(ctx))
	}

	if types.EvaluationCorpusGuardsEnabled(g.db) {
		tenant, kb := types.EvaluationCorpusAccess(ctx)
		predicate := types.EvaluationCorpusSQL(g.db, "embeddings.knowledge_base_id",
			fmt.Sprintf("$%d", len(allVars)+1), fmt.Sprintf("$%d", len(allVars)+2))
		whereParts = append(whereParts, predicate)
		allVars = append(allVars, kb, tenant)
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
			"NOT (embeddings.knowledge_base_id IN (%s) AND %s)",
			strings.Join(placeholders, ", "),
			types.GeneratedQuestionRowPredicate("embeddings"),
		))
	}

	// Build WHERE clause string
	whereClause := ""
	if len(whereParts) > 0 {
		whereClause = "WHERE " + strings.Join(whereParts, " AND ")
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
	`, dimension, whereClause, subqueryLimitParam, thresholdParam, finalLimitParam)

	if _, protected := access.PortalRetrievalTenant(ctx); protected {
		if bulkPortal {
			// Qualify scalar scope columns because the canonical chunk relation
			// carries the same names. Predicates already qualify other columns.
			qualified := strings.ReplaceAll(whereClause, "WHERE dimension =", "WHERE embeddings.dimension =")
			for _, column := range []string{"knowledge_base_id", "knowledge_id", "tag_id"} {
				qualified = strings.ReplaceAll(qualified, " AND "+column+" IN (", " AND embeddings."+column+" IN (")
			}
			if access.PortalRetrievalGrouped(ctx) {
				qualified += " AND embeddings.knowledge_base_id=scopes.kb"
			}
			querySQL = portalVectorSQL(dimension, portalTenantPlaceholder, strings.Join(portalChunkScopes, " AND "),
				qualified, access.PortalRetrievalPublic(ctx), access.PortalRetrievalPublishedDefaults(ctx),
				subqueryLimitParam, thresholdParam, finalLimitParam)
		} else {
			querySQL = fmt.Sprintf(`WITH authorized AS MATERIALIZED (
		 SELECT id,%s AS content,source_id,source_type,chunk_id,knowledge_id,knowledge_base_id,tag_id,embedding
		 FROM embeddings %s
		) SELECT id,content,source_id,source_type,chunk_id,knowledge_id,knowledge_base_id,tag_id,
		 (1-(embedding::halfvec(%d) <=> $1::halfvec(%d))) AS score
		 FROM authorized WHERE $%d::int > 0 AND (embedding::halfvec(%d) <=> $1::halfvec(%d)) <= $%d
		 ORDER BY (embedding::halfvec(%d) <=> $1::halfvec(%d)),id LIMIT $%d`,
				portalCanonicalTextProjection(), whereClause, dimension, dimension, subqueryLimitParam,
				dimension, dimension, thresholdParam, dimension, dimension, finalLimitParam)
		}
	}

	allVars = append(allVars, expandedTopK)       // LIMIT in subquery
	allVars = append(allVars, 1-params.Threshold) // Distance threshold
	allVars = append(allVars, params.TopK)        // Final LIMIT
	groupedPortal := bulkPortal && access.PortalRetrievalGrouped(ctx)
	if groupedPortal {
		querySQL, allVars = portalGroupedVectorSQL(querySQL, params.KnowledgeBaseIDs, allVars)
	}

	vectorDone := perftrace.Measure(ctx, perftrace.VectorSQL)
	defer vectorDone()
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

	var embeddingDBList []pgVectorWithScore

	vectorQuery := func(tx *gorm.DB) error {
		if err := tx.Exec(fmt.Sprintf("SET LOCAL hnsw.ef_search = %d", efSearch)).Error; err != nil {
			// Treat as non-fatal: pgvector should always expose this GUC, but if
			// for any reason it does not we still want the query to run (just
			// with default recall). We must rollback first because a failed
			// statement aborts the transaction in PostgreSQL.
			logger.GetLogger(ctx).Warnf("[Postgres] Failed to set hnsw.ef_search=%d: %v", efSearch, err)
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
			// abort transaction and let the fallback path below handle it.
			return err
		}
		return tx.Raw(querySQL, allVars...).Scan(&embeddingDBList).Error
	}
	var err error
	if _, protected := access.PortalRetrievalTenant(ctx); protected {
		err = portalVectorQuerySession(g.db.WithContext(ctx), vectorQuery)
	} else {
		err = g.db.WithContext(ctx).Transaction(vectorQuery)
	}

	// Fallback: if the transaction failed because of an unsupported GUC (e.g.
	// older pgvector that doesn't have hnsw.ef_search or hnsw.iterative_scan),
	// retry the query without the SETs so we still return results.
	if err != nil && len(embeddingDBList) == 0 &&
		(strings.Contains(err.Error(), "hnsw.ef_search") ||
			strings.Contains(err.Error(), "hnsw.iterative_scan")) {
		logger.GetLogger(ctx).Warnf("[Postgres] Retrying vector query without HNSW GUC overrides: %v", err)
		if _, protected := access.PortalRetrievalTenant(ctx); protected {
			err = portalVectorQuerySession(g.db.WithContext(ctx), func(tx *gorm.DB) error {
				return tx.Raw(querySQL, allVars...).Scan(&embeddingDBList).Error
			})
		} else {
			err = g.db.WithContext(ctx).Raw(querySQL, allVars...).Scan(&embeddingDBList).Error
		}
	}

	if err == gorm.ErrRecordNotFound {
		logger.GetLogger(ctx).Warnf("[Postgres] No vector matches found that meet threshold %.4f", params.Threshold)
		return nil, nil
	}
	if err != nil {
		logger.GetLogger(ctx).Errorf("[Postgres] Vector retrieval failed: %v", err)
		return nil, err
	}

	// A grouped query already limits each KB independently. A global slice
	// would erase later KBs and change their RRF candidate sets.
	if !groupedPortal && len(embeddingDBList) > int(params.TopK) {
		embeddingDBList = embeddingDBList[:params.TopK]
	}

	logger.GetLogger(ctx).Infof("[Postgres] Vector retrieval found %d results", len(embeddingDBList))
	results := make([]*types.IndexWithScore, len(embeddingDBList))
	const maxVectorResultLog = 8
	for i := range embeddingDBList {
		results[i] = fromDBVectorEmbeddingWithScore(&embeddingDBList[i], types.MatchTypeEmbedding)
		types.RecordLegacyCandidateRead(ctx, results[i].KnowledgeBaseID)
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
	if _, _, _, scoped := types.ExactDocumentIdentity(ctx); scoped {
		return types.ErrExactDocumentScope
	}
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
	if _, _, _, scoped := types.ExactDocumentIdentity(ctx); scoped {
		return types.ErrExactDocumentScope
	}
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
	return clause.Expr{
		SQL: fmt.Sprintf(
			"NOT (embeddings.knowledge_base_id IN (%s) AND %s)",
			strings.Join(placeholders, ", "),
			types.GeneratedQuestionRowPredicate("embeddings"),
		),
		Vars: vars,
	}
}
