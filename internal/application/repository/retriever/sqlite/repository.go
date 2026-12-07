package sqlite

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// sqliteEmbedding stores metadata alongside the vec0 virtual table rows
type sqliteEmbedding struct {
	ID              uint      `gorm:"primarykey;autoIncrement"`
	CreatedAt       time.Time `gorm:"column:created_at"`
	UpdatedAt       time.Time `gorm:"column:updated_at"`
	SourceID        string    `gorm:"column:source_id;not null;uniqueIndex:idx_sqlite_emb_source"`
	SourceType      int       `gorm:"column:source_type;not null;uniqueIndex:idx_sqlite_emb_source"`
	ChunkID         string    `gorm:"column:chunk_id;index"`
	KnowledgeID     string    `gorm:"column:knowledge_id;index"`
	KnowledgeBaseID string    `gorm:"column:knowledge_base_id;index"`
	TagID           string    `gorm:"column:tag_id;index"`
	Content         string    `gorm:"column:content;not null"`
	Dimension       int       `gorm:"column:dimension;not null"`
	IsEnabled       *bool     `gorm:"column:is_enabled;default:true;index"`
}

func (sqliteEmbedding) TableName() string { return "lite_embeddings" }

type sqliteRepository struct {
	db *gorm.DB
	// vecMu guards vecTables: concurrent BatchSave and retrieval goroutines
	// all consult it, and an unguarded map write is a fatal runtime error.
	vecMu     sync.RWMutex
	vecTables map[int]bool // tracks which vec0 tables have been created (keyed by dimension)
}

func NewSQLiteRetrieveEngineRepository(db *gorm.DB) interfaces.RetrieveEngineRepository {
	logger.GetLogger(context.Background()).Info("[SQLite] Initializing SQLite retriever engine repository with sqlite-vec")

	if err := db.AutoMigrate(&sqliteEmbedding{}); err != nil {
		logger.GetLogger(context.Background()).Errorf("[SQLite] Failed to auto-migrate lite_embeddings: %v", err)
	}

	initFTS5(db)
	enableImageChunkIndexes(db)

	repo := &sqliteRepository{
		db:        db,
		vecTables: make(map[int]bool),
	}

	repo.ensureExistingVecTables()

	return repo
}

// enableImageChunkIndexes repairs image OCR/caption rows that were indexed
// with is_enabled = 0 because the multimodal indexer never set IsEnabled.
// Retrieval filters on is_enabled, so those rows were never searchable.
// Only rows whose chunk is itself enabled are touched, which leaves chunks a
// user disabled alone; after the first run the statement matches nothing.
func enableImageChunkIndexes(db *gorm.DB) {
	result := db.Exec(`UPDATE lite_embeddings SET is_enabled = 1
		WHERE is_enabled = 0 AND chunk_id IN (
			SELECT id FROM chunks
			WHERE chunk_type IN (?, ?) AND is_enabled = 1
		)`, string(types.ChunkTypeImageOCR), string(types.ChunkTypeImageCaption))
	if result.Error != nil {
		logger.GetLogger(context.Background()).Warnf(
			"[SQLite] Failed to re-enable image chunk indexes: %v", result.Error)
		return
	}
	if result.RowsAffected > 0 {
		logger.GetLogger(context.Background()).Infof(
			"[SQLite] Re-enabled %d image OCR/caption index rows", result.RowsAffected)
	}
}

func initFTS5(db *gorm.DB) {
	var sqlStr string
	db.Raw("SELECT sql FROM sqlite_master WHERE type='table' AND name='lite_embeddings_fts'").Scan(&sqlStr)
	// If the table exists but is not contentless (i.e. uses content='lite_embeddings'), recreate it
	if sqlStr != "" && strings.Contains(sqlStr, "content='lite_embeddings'") {
		logger.GetLogger(context.Background()).Infof("[SQLite] Migrating FTS5 table to contentless table with manual bigram tokenization")
		db.Exec("DROP TABLE IF EXISTS lite_embeddings_fts")
		sqlStr = "" // Trigger recreate
	}

	if sqlStr == "" {
		createSQL := `CREATE VIRTUAL TABLE IF NOT EXISTS lite_embeddings_fts USING fts5(
			content, source_id, chunk_id, knowledge_id, knowledge_base_id,
			content='',
			contentless_delete=1,
			tokenize='unicode61'
		)`
		if err := db.Exec(createSQL).Error; err != nil {
			logger.GetLogger(context.Background()).Warnf("[SQLite] Failed to create FTS5 table: %v", err)
			return
		}
		logger.GetLogger(context.Background()).Infof("[SQLite] Populating contentless FTS5 table from lite_embeddings with bigrams")

		// To populate, we need to read all rows and insert them via Go to apply bigram tokenization
		type Row struct {
			ID              uint
			Content         string
			SourceID        string
			ChunkID         string
			KnowledgeID     string
			KnowledgeBaseID string
		}
		var rows []Row
		db.Raw("SELECT id, content, source_id, chunk_id, knowledge_id, knowledge_base_id FROM lite_embeddings").Scan(&rows)
		for _, r := range rows {
			db.Exec(`INSERT INTO lite_embeddings_fts(rowid, content, source_id, chunk_id, knowledge_id, knowledge_base_id) 
				VALUES(?, ?, ?, ?, ?, ?)`,
				r.ID, tokenizeCJKBigram(r.Content), r.SourceID, r.ChunkID, r.KnowledgeID, r.KnowledgeBaseID)
		}
	}
}

func vecTableName(dim int) string {
	return fmt.Sprintf("vec_embeddings_%d", dim)
}

func (r *sqliteRepository) hasVecTable(dim int) bool {
	r.vecMu.RLock()
	defer r.vecMu.RUnlock()
	return r.vecTables[dim]
}

func (r *sqliteRepository) markVecTable(dim int) {
	r.vecMu.Lock()
	defer r.vecMu.Unlock()
	r.vecTables[dim] = true
}

func (r *sqliteRepository) ensureVecTable(dim int) {
	if dim <= 0 || r.hasVecTable(dim) {
		return
	}
	tbl := vecTableName(dim)
	createSQL := fmt.Sprintf(
		`CREATE VIRTUAL TABLE IF NOT EXISTS %s USING vec0(embedding float[%d] distance_metric=cosine)`,
		tbl, dim,
	)
	if err := r.db.Exec(createSQL).Error; err != nil {
		if strings.Contains(err.Error(), "already exists") {
			r.markVecTable(dim)
			return
		}
		logger.GetLogger(context.Background()).Errorf("[SQLite] Failed to create vec0 table for dim %d: %v", dim, err)
		return
	}
	r.markVecTable(dim)
}

func (r *sqliteRepository) ensureExistingVecTables() {
	var dims []int
	r.db.Model(&sqliteEmbedding{}).Distinct("dimension").Where("dimension > 0").Pluck("dimension", &dims)
	for _, dim := range dims {
		r.ensureVecTable(dim)
	}
}

func (r *sqliteRepository) EngineType() types.RetrieverEngineType {
	return types.SQLiteRetrieverEngineType
}

func (r *sqliteRepository) Support() []types.RetrieverType {
	return []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType}
}

func (r *sqliteRepository) Save(ctx context.Context, indexInfo *types.IndexInfo, params map[string]any) error {
	return r.BatchSave(ctx, []*types.IndexInfo{indexInfo}, params)
}

// BatchSave upserts by (source_id, source_type): rows already indexed for a
// source are replaced together with their FTS and vec0 entries. Callers
// re-index an edited FAQ entry under its old source ID and expect the new
// content to win; ON CONFLICT DO NOTHING kept the stale row instead, and the
// skipped rows also shifted the RETURNING ids GORM assigns back to the slice,
// attaching vectors and FTS entries to the wrong rows.
func (r *sqliteRepository) BatchSave(ctx context.Context, indexInfoList []*types.IndexInfo, params map[string]any) error {
	if len(indexInfoList) == 0 {
		return nil
	}
	type sourceKey struct {
		id  string
		typ int
	}
	positions := make(map[sourceKey]int, len(indexInfoList))
	rows := make([]*sqliteEmbedding, 0, len(indexInfoList))
	embs := make([][]float32, 0, len(indexInfoList))
	for _, info := range indexInfoList {
		row := toSQLiteEmbedding(info)
		emb := extractEmbedding(params, info.SourceID)
		if len(emb) > 0 {
			row.Dimension = len(emb)
		}
		// A source repeated inside one batch keeps its last entry, as an
		// upsert would.
		key := sourceKey{id: row.SourceID, typ: row.SourceType}
		if i, ok := positions[key]; ok {
			rows[i], embs[i] = row, emb
			continue
		}
		positions[key] = len(rows)
		rows = append(rows, row)
		embs = append(embs, emb)
	}

	sourceIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		sourceIDs = append(sourceIDs, row.SourceID)
		// vec0 tables are created outside the transaction below: production
		// SQLite runs on one connection, which the transaction holds.
		r.ensureVecTable(row.Dimension)
	}
	// Replacing a source is one transaction, so a failed insert cannot
	// leave the source with its old rows deleted and no new ones.
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var candidates []sqliteEmbedding
		if err := tx.Where("source_id IN ?", sourceIDs).Find(&candidates).Error; err != nil {
			return err
		}
		existing := make([]sqliteEmbedding, 0, len(candidates))
		existingIDs := make([]uint, 0, len(candidates))
		for _, c := range candidates {
			if _, ok := positions[sourceKey{id: c.SourceID, typ: c.SourceType}]; ok {
				existing = append(existing, c)
				existingIDs = append(existingIDs, c.ID)
			}
		}
		if len(existing) > 0 {
			r.deleteRowsAndVecs(tx, existing)
			if err := tx.Where("id IN ?", existingIDs).Delete(&sqliteEmbedding{}).Error; err != nil {
				return err
			}
		}

		if err := tx.Create(rows).Error; err != nil {
			return err
		}
		for i, row := range rows {
			r.syncFTS5Insert(tx, row)
			if len(embs[i]) > 0 && row.ID > 0 {
				r.insertVec(tx, row.ID, row.Dimension, embs[i])
			}
		}
		return nil
	})
}

func (r *sqliteRepository) EstimateStorageSize(_ context.Context, indexInfoList []*types.IndexInfo, _ map[string]any) int64 {
	var total int64
	for _, info := range indexInfoList {
		total += int64(len(info.Content)) + 200
	}
	return total
}

func (r *sqliteRepository) DeleteByChunkIDList(ctx context.Context, chunkIDList []string, _ int, _ string) error {
	var rows []sqliteEmbedding
	r.db.WithContext(ctx).Where("chunk_id IN ?", chunkIDList).Find(&rows)
	r.deleteRowsAndVecs(r.db.WithContext(ctx), rows)
	return r.db.WithContext(ctx).Where("chunk_id IN ?", chunkIDList).Delete(&sqliteEmbedding{}).Error
}

func (r *sqliteRepository) DeleteBySourceIDList(ctx context.Context, sourceIDList []string, _ int, _ string) error {
	var rows []sqliteEmbedding
	r.db.WithContext(ctx).Where("source_id IN ?", sourceIDList).Find(&rows)
	r.deleteRowsAndVecs(r.db.WithContext(ctx), rows)
	return r.db.WithContext(ctx).Where("source_id IN ?", sourceIDList).Delete(&sqliteEmbedding{}).Error
}

func (r *sqliteRepository) DeleteByKnowledgeIDList(ctx context.Context, knowledgeIDList []string, _ int, _ string) error {
	var rows []sqliteEmbedding
	r.db.WithContext(ctx).Where("knowledge_id IN ?", knowledgeIDList).Find(&rows)
	r.deleteRowsAndVecs(r.db.WithContext(ctx), rows)
	return r.db.WithContext(ctx).Where("knowledge_id IN ?", knowledgeIDList).Delete(&sqliteEmbedding{}).Error
}

func (r *sqliteRepository) CopyIndices(ctx context.Context,
	_ string,
	sourceToTargetKBIDMap map[string]string,
	sourceToTargetChunkIDMap map[string]string,
	targetKnowledgeBaseID string,
	_ int, _ string,
) error {
	sourceChunkIDs := make([]string, 0, len(sourceToTargetChunkIDMap))
	for sourceChunkID := range sourceToTargetChunkIDMap {
		sourceChunkIDs = append(sourceChunkIDs, sourceChunkID)
	}
	const batchSize = 500
	for start := 0; start < len(sourceChunkIDs); start += batchSize {
		end := min(start+batchSize, len(sourceChunkIDs))
		// Every row of a chunk is copied: besides the chunk itself, generated
		// questions are indexed as extra rows under the same chunk_id.
		var sources []sqliteEmbedding
		if err := r.db.WithContext(ctx).
			Where("chunk_id IN ?", sourceChunkIDs[start:end]).
			Order("id").
			Find(&sources).Error; err != nil {
			return err
		}
		for _, src := range sources {
			targetChunkID := sourceToTargetChunkIDMap[src.ChunkID]
			newRow := sqliteEmbedding{
				SourceID:        copiedSourceID(src.SourceID, src.ChunkID, targetChunkID),
				SourceType:      src.SourceType,
				ChunkID:         targetChunkID,
				KnowledgeID:     sourceToTargetKBIDMap[src.KnowledgeID],
				KnowledgeBaseID: targetKnowledgeBaseID,
				TagID:           src.TagID,
				Content:         src.Content,
				Dimension:       src.Dimension,
				IsEnabled:       src.IsEnabled,
			}
			if err := r.db.WithContext(ctx).Create(&newRow).Error; err != nil {
				logger.GetLogger(ctx).Warnf("[SQLite] CopyIndices: failed to copy source %s: %v", src.SourceID, err)
				continue
			}
			r.syncFTS5Insert(r.db.WithContext(ctx), &newRow)
			if src.Dimension > 0 && newRow.ID > 0 {
				r.copyVec(ctx, src.ID, newRow.ID, src.Dimension)
			}
		}
	}
	return nil
}

// copiedSourceID maps a source row's SourceID onto the target chunk the way
// the Postgres engine does, so the copy can later be deleted or re-indexed by
// source ID: a chunk row uses the chunk ID and a generated question keeps its
// "{chunkID}-{questionID}" suffix.
func copiedSourceID(sourceID, sourceChunkID, targetChunkID string) string {
	if sourceID == sourceChunkID {
		return targetChunkID
	}
	if questionID, ok := strings.CutPrefix(sourceID, sourceChunkID+"-"); ok {
		return targetChunkID + "-" + questionID
	}
	return uuid.New().String()
}

func (r *sqliteRepository) BatchUpdateChunkEnabledStatus(ctx context.Context, chunkStatusMap map[string]bool) error {
	for chunkID, enabled := range chunkStatusMap {
		r.db.WithContext(ctx).Model(&sqliteEmbedding{}).Where("chunk_id = ?", chunkID).Update("is_enabled", enabled)
	}
	return nil
}

func (r *sqliteRepository) BatchUpdateChunkTagID(ctx context.Context, chunkTagMap map[string]string) error {
	for chunkID, tagID := range chunkTagMap {
		r.db.WithContext(ctx).Model(&sqliteEmbedding{}).Where("chunk_id = ?", chunkID).Update("tag_id", tagID)
	}
	return nil
}

// --- Retrieve ---

func (r *sqliteRepository) Retrieve(ctx context.Context, params types.RetrieveParams) ([]*types.RetrieveResult, error) {
	var err error
	params, err = access.GuardDocumentRetrieval(ctx, types.SQLiteRetrieverEngineType, params)
	if err != nil {
		return nil, err
	}
	var results []*types.RetrieveResult

	if params.RetrieverType == types.KeywordsRetrieverType || params.RetrieverType == "" {
		res, err := r.keywordsRetrieve(ctx, params)
		if err != nil {
			return nil, err
		}
		results = append(results, res...)
	}

	if params.RetrieverType == types.VectorRetrieverType || params.RetrieverType == "" {
		res, err := r.vectorRetrieve(ctx, params)
		if err != nil {
			return nil, err
		}
		results = append(results, res...)
	}

	return results, nil
}

// --- Keywords retrieval via FTS5 ---
func (r *sqliteRepository) keywordsRetrieve(ctx context.Context, params types.RetrieveParams) ([]*types.RetrieveResult, error) {
	if params.Query == "" {
		return nil, nil
	}

	ftsQuery := sanitizeFTS5Query(params.Query)
	if ftsQuery == "" {
		return nil, nil
	}

	sql := `
		SELECT e.id, e.source_id, e.source_type, e.chunk_id,
			e.knowledge_id, e.knowledge_base_id, e.tag_id,
			e.content,
			(bm25(lite_embeddings_fts) * -1000000.0) AS score
		FROM lite_embeddings_fts
		JOIN lite_embeddings e ON e.id = lite_embeddings_fts.rowid
		WHERE lite_embeddings_fts MATCH ?
		AND (e.is_enabled IS NULL OR e.is_enabled = 1)
	`

	args := []interface{}{ftsQuery}
	if predicate := types.EvaluationCorpusSQL(r.db, "e.knowledge_base_id", "?", "?"); predicate != "" {
		tenant, kb := types.EvaluationCorpusAccess(ctx)
		sql += " AND " + predicate
		args = append(args, kb, tenant)
	}

	for _, wp := range documentFilterWhere(ctx, params, "e") {
		sql += " AND " + wp.clause
		args = append(args, wp.args...)
	}

	sql += " ORDER BY score DESC LIMIT ?"
	args = append(args, params.TopK)

	type ftsResult struct {
		ID              uint
		SourceID        string
		SourceType      int
		ChunkID         string
		KnowledgeID     string
		KnowledgeBaseID string
		TagID           string
		Content         string
		Score           float64
	}

	var rows []ftsResult
	if err := r.db.WithContext(ctx).Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("FTS5 query failed: %w", err)
	}

	logger.GetLogger(ctx).Infof("[SQLite] keywordsRetrieve: query=%q, ftsQuery=%q, matched=%d rows", params.Query, ftsQuery, len(rows))

	items := make([]*types.IndexWithScore, len(rows))
	for i, row := range rows {

		// bm25 is originally negative and very small, we multiplied it by -1000000.0 in SQL
		// to make it positive and human-readable.
		score := row.Score

		logger.GetLogger(ctx).Infof("[SQLite] keywordsRetrieve: #%d chunk_id=%s, score=%.4f, content_preview=%.60s",
			i+1, row.ChunkID, score, row.Content)

		items[i] = &types.IndexWithScore{
			ID:              fmt.Sprintf("%d", row.ID),
			SourceID:        row.SourceID,
			SourceType:      types.SourceType(row.SourceType),
			ChunkID:         row.ChunkID,
			KnowledgeID:     row.KnowledgeID,
			KnowledgeBaseID: row.KnowledgeBaseID,
			TagID:           row.TagID,
			Content:         row.Content,
			Score:           score,
			MatchType:       types.MatchTypeKeywords,
		}
	}

	return []*types.RetrieveResult{{
		Results:             items,
		RetrieverEngineType: types.SQLiteRetrieverEngineType,
		RetrieverType:       types.KeywordsRetrieverType,
	}}, nil
}

func (r *sqliteRepository) vectorRetrieve(ctx context.Context, params types.RetrieveParams) ([]*types.RetrieveResult, error) {
	if len(params.Embedding) == 0 {
		return nil, nil
	}

	dim := len(params.Embedding)
	r.ensureVecTable(dim)

	queryBlob, err := sqlite_vec.SerializeFloat32(params.Embedding)
	if err != nil {
		return nil, fmt.Errorf("serialize query vector failed: %w", err)
	}

	tbl := vecTableName(dim)

	// ⚠️ sqlite-vec 要求必须有 k = ?
	// Isolate KNN from the JOIN so SQLite cannot defer the allow-set until
	// after TopK. The materialized candidate set contains only current rows.
	candidates := "SELECT filtered.id FROM lite_embeddings filtered WHERE (filtered.is_enabled IS NULL OR filtered.is_enabled = 1)"
	args := []interface{}{}
	if predicate := types.EvaluationCorpusSQL(r.db, "filtered.knowledge_base_id", "?", "?"); predicate != "" {
		tenant, kb := types.EvaluationCorpusAccess(ctx)
		candidates += " AND " + predicate
		args = append(args, kb, tenant)
	}
	for _, wp := range documentFilterWhere(ctx, params, "filtered") {
		candidates += " AND " + wp.clause
		args = append(args, wp.args...)
	}
	vecSQL := fmt.Sprintf(
		`WITH allowed_candidates AS MATERIALIZED (%s),
		nearest AS MATERIALIZED (
		 SELECT rowid, distance FROM %s
		 WHERE embedding MATCH ? AND k = ?
		 AND rowid IN (SELECT id FROM allowed_candidates)
		)
		SELECT nearest.rowid, nearest.distance, e.source_id, e.source_type,
		 e.chunk_id, e.knowledge_id, e.knowledge_base_id, e.tag_id, e.content
		FROM nearest JOIN lite_embeddings e ON e.id=nearest.rowid
		ORDER BY nearest.distance ASC`, candidates, tbl)
	args = append(args, queryBlob, params.TopK)
	if _, protected := access.ProtectedDocumentTenant(ctx); protected || types.EvaluationCorpusGuardsEnabled(r.db) {
		// Runtime SQLite version alone is insufficient: sqlite-vec compiled
		// against headers older than 3.38 omits IN filtering entirely. Require
		// the actual planner's VEC0_IDXSTR_KIND_KNN_ROWID_IN ([___) contract.
		// Unknown/changed extension plans are HOLD, never final-result fallback.
		var plan []struct{ Detail string }
		if err := r.db.WithContext(ctx).Raw("EXPLAIN QUERY PLAN "+vecSQL, args...).Scan(&plan).Error; err != nil {
			return nil, err
		}
		preFiltered := false
		for _, step := range plan {
			if strings.Contains(step.Detail, "VIRTUAL TABLE INDEX") && strings.Contains(step.Detail, "[___") {
				preFiltered = true
			}
		}
		if !preFiltered {
			return nil, fmt.Errorf("SQLite vector allow-set planner capability unavailable: HOLD")
		}
	}

	type row struct {
		Rowid           uint
		Distance        float64
		SourceID        string
		SourceType      int
		ChunkID         string
		KnowledgeID     string
		KnowledgeBaseID string
		TagID           string
		Content         string
	}

	var rows []row
	if err := r.db.WithContext(ctx).
		Raw(vecSQL, args...).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("sqlite-vec query failed: %w", err)
	}

	logger.GetLogger(ctx).Infof("[SQLite] vectorRetrieve: query_dim=%d, threshold=%.4f, matched=%d rows", dim, params.Threshold, len(rows))

	items := make([]*types.IndexWithScore, 0, len(rows))

	for i, v := range rows {
		// cosine distance = 1 - cosine_similarity
		score := 1 - v.Distance
		if params.Threshold > 0 && score < params.Threshold {
			continue
		}

		logger.GetLogger(ctx).Infof("[SQLite] vectorRetrieve: #%d chunk_id=%s, distance=%.4f, score=%.4f, content_preview=%.60s",
			i+1, v.ChunkID, v.Distance, score, v.Content)

		items = append(items, &types.IndexWithScore{
			ID:              fmt.Sprintf("%d", v.Rowid),
			SourceID:        v.SourceID,
			SourceType:      types.SourceType(v.SourceType),
			ChunkID:         v.ChunkID,
			KnowledgeID:     v.KnowledgeID,
			KnowledgeBaseID: v.KnowledgeBaseID,
			TagID:           v.TagID,
			Content:         v.Content,
			Score:           score,
			MatchType:       types.MatchTypeEmbedding,
		})
	}

	return []*types.RetrieveResult{{
		Results:             items,
		RetrieverEngineType: types.SQLiteRetrieverEngineType,
		RetrieverType:       types.VectorRetrieverType,
	}}, nil
}

// --- Internal helpers ---

func toSQLiteEmbedding(info *types.IndexInfo) *sqliteEmbedding {
	enabled := info.IsEnabled
	return &sqliteEmbedding{
		SourceID:        info.SourceID,
		SourceType:      int(info.SourceType),
		ChunkID:         info.ChunkID,
		KnowledgeID:     info.KnowledgeID,
		KnowledgeBaseID: info.KnowledgeBaseID,
		TagID:           info.TagID,
		Content:         common.CleanInvalidUTF8(info.Content),
		Dimension:       0,
		IsEnabled:       &enabled,
	}
}

func extractEmbedding(params map[string]any, sourceID string) []float32 {
	if params == nil {
		return nil
	}
	embMap, ok := params["embedding"].(map[string][]float32)
	if !ok {
		return nil
	}
	return embMap[sourceID]
}

// insertVec writes a row's vector through db. The vec0 table for dim must
// already exist (ensureVecTable), since db may be a transaction.
func (r *sqliteRepository) insertVec(db *gorm.DB, rowID uint, dim int, emb []float32) {
	blob, err := sqlite_vec.SerializeFloat32(emb)
	if err != nil {
		return
	}
	sql := fmt.Sprintf("INSERT INTO %s(rowid, embedding) VALUES (?, ?)", vecTableName(dim))
	db.Exec(sql, rowID, blob)
}

func (r *sqliteRepository) deleteRowsAndVecs(db *gorm.DB, rows []sqliteEmbedding) {
	dimIDs := make(map[int][]uint)
	for _, row := range rows {
		if row.Dimension > 0 {
			dimIDs[row.Dimension] = append(dimIDs[row.Dimension], row.ID)
		}
	}
	for dim, ids := range dimIDs {
		if !r.hasVecTable(dim) {
			continue
		}
		tbl := vecTableName(dim)
		for _, id := range ids {
			db.Exec(fmt.Sprintf("DELETE FROM %s WHERE rowid = ?", tbl), id)
		}
	}
	for _, row := range rows {
		db.Exec("DELETE FROM lite_embeddings_fts WHERE rowid = ?", row.ID)
	}
}

func (r *sqliteRepository) copyVec(_ context.Context, srcID, dstID uint, dim int) {
	if !r.hasVecTable(dim) {
		return
	}
	tbl := vecTableName(dim)
	r.db.Exec(fmt.Sprintf(
		"INSERT INTO %s(rowid, embedding) SELECT ?, embedding FROM %s WHERE rowid = ?",
		tbl, tbl,
	), dstID, srcID)
}

func (r *sqliteRepository) syncFTS5Insert(db *gorm.DB, row *sqliteEmbedding) {
	if row.ID == 0 {
		return
	}
	tokenizedContent := tokenizeCJKBigram(row.Content)
	sql := `INSERT INTO lite_embeddings_fts(rowid, content, source_id, chunk_id, knowledge_id, knowledge_base_id) VALUES(?, ?, ?, ?, ?, ?)`
	db.Exec(sql, row.ID, tokenizedContent, row.SourceID, row.ChunkID, row.KnowledgeID, row.KnowledgeBaseID)
}

type whereClause struct {
	clause string
	args   []interface{}
}

// The scoped path joins the authoritative owning tenant and canonical current
// text before FTS/vector TopK. Stale index bodies, disabled/deleted chunks and
// generated question/summary rows cannot cross this boundary.
func documentFilterWhere(ctx context.Context, params types.RetrieveParams, alias string) []whereClause {
	parts := buildFilterWhere(params, alias)
	if tenant, protected := access.ProtectedDocumentTenant(ctx); protected {
		parts = append(parts, whereClause{clause: `EXISTS (SELECT 1 FROM chunks acl_c JOIN knowledges acl_k ON acl_k.id=acl_c.knowledge_id WHERE acl_c.id=` + alias + `.chunk_id AND acl_c.knowledge_id=` + alias + `.knowledge_id AND acl_k.knowledge_base_id=` + alias + `.knowledge_base_id AND acl_c.knowledge_base_id=acl_k.knowledge_base_id AND acl_k.tenant_id=? AND acl_c.tenant_id=acl_k.tenant_id AND acl_k.deleted_at IS NULL AND acl_c.deleted_at IS NULL AND acl_k.enable_status='enabled' AND acl_k.parse_status='completed' AND acl_c.is_enabled=1 AND acl_c.chunk_type='text' AND acl_c.content=` + alias + `.content AND ` + alias + `.source_type=?)`, args: []interface{}{tenant, types.ChunkSourceType}})
	}
	if len(params.ExcludeKnowledgeIDs) > 0 {
		parts = append(parts, whereClause{clause: alias + ".knowledge_id NOT IN (" + placeholders(len(params.ExcludeKnowledgeIDs)) + ")", args: toInterfaceSlice(params.ExcludeKnowledgeIDs)})
	}
	if len(params.ExcludeChunkIDs) > 0 {
		parts = append(parts, whereClause{clause: alias + ".chunk_id NOT IN (" + placeholders(len(params.ExcludeChunkIDs)) + ")", args: toInterfaceSlice(params.ExcludeChunkIDs)})
	}
	return parts
}

func buildFilterWhere(params types.RetrieveParams, tableAlias string) []whereClause {
	var parts []whereClause
	if len(params.KnowledgeBaseIDs) > 0 {
		parts = append(parts, whereClause{
			clause: tableAlias + ".knowledge_base_id IN (" + placeholders(len(params.KnowledgeBaseIDs)) + ")",
			args:   toInterfaceSlice(params.KnowledgeBaseIDs),
		})
	}
	if len(params.KnowledgeIDs) > 0 {
		parts = append(parts, whereClause{
			clause: tableAlias + ".knowledge_id IN (" + placeholders(len(params.KnowledgeIDs)) + ")",
			args:   toInterfaceSlice(params.KnowledgeIDs),
		})
	}
	if len(params.TagIDs) > 0 {
		parts = append(parts, whereClause{
			clause: tableAlias + ".tag_id IN (" + placeholders(len(params.TagIDs)) + ")",
			args:   toInterfaceSlice(params.TagIDs),
		})
	}
	if len(params.ExcludeGeneratedQuestionKBIDs) > 0 {
		parts = append(parts, whereClause{
			clause: fmt.Sprintf(
				"NOT (%s.knowledge_base_id IN (%s) AND %s)",
				tableAlias,
				placeholders(len(params.ExcludeGeneratedQuestionKBIDs)),
				types.GeneratedQuestionRowPredicate(tableAlias),
			),
			args: toInterfaceSlice(params.ExcludeGeneratedQuestionKBIDs),
		})
	}
	return parts
}

func placeholders(n int) string {
	p := make([]string, n)
	for i := range p {
		p[i] = "?"
	}
	return strings.Join(p, ",")
}

func toInterfaceSlice(ss []string) []interface{} {
	out := make([]interface{}, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// tokenizeCJKBigram splits continuous CJK character sequences into overlapping bigrams.
// Non-CJK words are kept intact. This approach maximizes recall for CJK search.
func tokenizeCJKBigram(text string) string {
	var parts []string
	var currentCJK []rune
	var currentNonCJK strings.Builder

	flushCJK := func() {
		if len(currentCJK) == 0 {
			return
		}
		if len(currentCJK) == 1 {
			parts = append(parts, string(currentCJK[0]))
		} else {
			for i := 0; i < len(currentCJK)-1; i++ {
				parts = append(parts, string(currentCJK[i])+string(currentCJK[i+1]))
			}
		}
		currentCJK = currentCJK[:0]
	}

	flushNonCJK := func() {
		if currentNonCJK.Len() > 0 {
			parts = append(parts, currentNonCJK.String())
			currentNonCJK.Reset()
		}
	}

	for _, r := range text {
		// unicode.Han covers Chinese characters
		if unicode.Is(unicode.Han, r) {
			flushNonCJK()
			currentCJK = append(currentCJK, r)
		} else if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			// Delimiters
			flushCJK()
			flushNonCJK()
		} else {
			// Alphanumeric or other languages
			flushCJK()
			currentNonCJK.WriteRune(r)
		}
	}
	flushCJK()
	flushNonCJK()

	return strings.Join(parts, " ")
}

// sanitizeFTS5Query builds an FTS5 query from user input by applying bigram tokenization.
func sanitizeFTS5Query(q string) string {
	q = strings.TrimSpace(q)
	if q == "" {
		return q
	}

	// Tokenize input query with bigrams (same as during indexing)
	tokenized := tokenizeCJKBigram(q)
	fields := strings.Fields(tokenized)

	var parts []string
	for _, f := range fields {
		if f == "" {
			continue
		}
		term := `"` + strings.ReplaceAll(f, `"`, `""`) + `"`
		// The index holds CJK text as bigrams, so a lone Han character
		// (the 股 of "A股") was never a token; match bigrams starting with it.
		if runes := []rune(f); len(runes) == 1 && unicode.Is(unicode.Han, runes[0]) {
			term += "*"
		}
		parts = append(parts, term)
	}

	if len(parts) == 0 {
		return ""
	}

	// Use OR because we want fuzzy match across multiple bigrams/words.
	// Only the content column is searched: the FTS table also indexes
	// source, chunk, knowledge and KB IDs, so a query for "2023" could match
	// a UUID fragment.
	return "content : (" + strings.Join(parts, " OR ") + ")"
}
