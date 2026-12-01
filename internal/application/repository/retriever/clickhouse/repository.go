package clickhouse

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// mutationsSyncSetting 附加在 DELETE/UPDATE mutation 之后：等待本副本
// mutation 完成再返回，保证"成功返回 = 后续检索不再命中旧值"。
// 本引擎使用非复制 ReplacingMergeTree，无多副本语义；=1 即充分。
const mutationsSyncSetting = " SETTINGS mutations_sync = 1"

// Save 写入单条记录；空向量与非有限值在 BatchSave 内统一拒绝。
func (r *clickhouseRepository) Save(ctx context.Context,
	info *types.IndexInfo, additionalParams map[string]any,
) error {
	return r.BatchSave(ctx, []*types.IndexInfo{info}, additionalParams)
}

// BatchSave 按维度分组写入。
//
// 语义：
//   - 每个维度组一个 PrepareBatch 列式批（clickhouse-go 原生接口），
//     Send 成功后数据立即可见（ClickHouse 单条 INSERT 原子）；
//   - 同 (source_id, source_type) 重复写入由 ReplacingMergeTree(_version)
//     去重，FINAL 读取只见最新版本，天然幂等；
//   - 空向量跳过并告警（上游 BatchIndex 已过滤，此处防御）；
//   - NaN/±Inf、空 SourceID 直接报错（行身份缺失无法保证幂等）。
//
// 跨维度多组时可能出现部分成功（与 doris 同形），由上层补偿逻辑负责。
func (r *clickhouseRepository) BatchSave(ctx context.Context,
	indexInfoList []*types.IndexInfo, additionalParams map[string]any,
) error {
	log := logger.GetLogger(ctx)
	if len(indexInfoList) == 0 {
		return nil
	}
	if err := r.checkConn(); err != nil {
		return err
	}

	groups := make(map[int][]*VectorEmbedding)
	for _, info := range indexInfoList {
		emb := toVectorEmbedding(info, additionalParams)
		if emb.SourceID == "" {
			return fmt.Errorf("clickhouse: batch save rejected: empty source_id for chunk %s", info.ChunkID)
		}
		if len(emb.Embedding) == 0 {
			log.Warnf("[ClickHouse] Skipping empty embedding for chunk %s", info.ChunkID)
			continue
		}
		if err := validateEmbedding(emb.Embedding); err != nil {
			return fmt.Errorf("invalid embedding for chunk %s: %w", info.ChunkID, err)
		}
		dim := len(emb.Embedding)
		groups[dim] = append(groups[dim], emb)
	}

	for dim, rows := range groups {
		if err := r.ensureTable(ctx, dim); err != nil {
			return err
		}
		if err := r.batchInsertRows(ctx, r.getTableName(dim), rows); err != nil {
			return fmt.Errorf("batch save dim=%d: %w", dim, err)
		}
		log.Infof("[ClickHouse] Saved %d rows to %s", len(rows), r.getTableName(dim))
	}
	return nil
}

// batchInsertRows 对一个维度表发一个列式批。Append 失败即 Abort，
// 全部行 Append 成功后 Send（单次 INSERT，服务端原子提交）。
func (r *clickhouseRepository) batchInsertRows(ctx context.Context,
	table string, rows []*VectorEmbedding,
) error {
	if len(rows) == 0 {
		return nil
	}
	batch, err := r.conn.PrepareBatch(ctx, fmt.Sprintf("INSERT INTO %s (%s)",
		quoteIdent(table), strings.Join(insertColumns, ", ")))
	if err != nil {
		return fmt.Errorf("prepare batch insert %s: %w", table, err)
	}
	for _, e := range rows {
		if err := batch.Append(
			e.SourceID, e.SourceType, e.ChunkID, e.KnowledgeID,
			e.KnowledgeBaseID, e.TagID, boolToUInt8(e.IsEnabled), e.Content, e.Embedding,
		); err != nil {
			_ = batch.Abort()
			return fmt.Errorf("append batch insert %s: %w", table, err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("send batch insert %s: %w", table, err)
	}
	return nil
}

// EstimateStorageSize 估算给定 IndexInfo 列表的存储字节数。
// 算法镜像 doris/qdrant：payload 字符串 + 向量 dim*4 + HNSW 邻居 + 元数据。
func (r *clickhouseRepository) EstimateStorageSize(_ context.Context,
	indexInfoList []*types.IndexInfo, params map[string]any,
) int64 {
	var total int64
	for _, info := range indexInfoList {
		total += calculateStorageSize(toVectorEmbedding(info, params))
	}
	return total
}

// Retrieve 按 RetrieverType 分发；PR1 只实现向量检索，
// 其余类型显式报错而非静默空结果。
func (r *clickhouseRepository) Retrieve(ctx context.Context,
	params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	switch params.RetrieverType {
	case types.VectorRetrieverType:
		return r.VectorRetrieve(ctx, params)
	default:
		return nil, fmt.Errorf("clickhouse retriever does not support retriever type %v in PR1 "+
			"(keywords/hybrid land in follow-up PRs, see #5722)", params.RetrieverType)
	}
}

// VectorRetrieve 对查询向量做 cosine ANN 检索。
//
// SQL 形态（冻结于设计文档）：
//   - FINAL：业务键去重，保证同 (source_id, source_type) 只返回最新版本一行；
//   - SETTINGS vector_search_filter_strategy='prefilter'：默认 post-filter 的
//     ANN 在元数据过滤下会静默少返（实测 2% 选择性返回 0/10），prefilter
//     与精确扫描逐行一致；
//   - HAVING score >= ? 在 LIMIT 之前按相似度阈值过滤；
//   - 查询向量、阈值、TopK、过滤值全部参数绑定，无字面量拼接。
//
// 表不存在时返回空结果（与 doris 行为一致，尚未写入过的新库不算错误）。
func (r *clickhouseRepository) VectorRetrieve(ctx context.Context,
	params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	log := logger.GetLogger(ctx)
	if err := r.checkConn(); err != nil {
		return nil, err
	}
	if err := validateEmbedding(params.Embedding); err != nil {
		return nil, fmt.Errorf("invalid query embedding: %w", err)
	}
	if len(params.Embedding) == 0 {
		return nil, errors.New("clickhouse: vector retrieve requires non-empty query embedding")
	}

	dim := len(params.Embedding)
	table := r.getTableName(dim)

	exists, err := r.tableExists(ctx, table)
	if err != nil {
		return nil, fmt.Errorf("check table %s: %w", table, err)
	}
	if !exists {
		log.Warnf("[ClickHouse] Table %s does not exist, returning empty results", table)
		return buildRetrieveResult(nil, types.VectorRetrieverType), nil
	}

	whereClause, whereArgs := buildBaseFilter(params).build()

	const tpl = "SELECT %s, 1 - cosineDistance(embedding, ?) AS score\n" +
		"FROM %s FINAL\n" +
		"WHERE %s\n" +
		"HAVING score >= ?\n" +
		"ORDER BY cosineDistance(embedding, ?) ASC\n" +
		"LIMIT ?\n" +
		"SETTINGS vector_search_filter_strategy = 'prefilter'"
	stmt := fmt.Sprintf(tpl, strings.Join(selectColumns, ", "), quoteIdent(table), whereClause)

	args := make([]any, 0, len(whereArgs)+4)
	args = append(args, params.Embedding) // score 表达式
	args = append(args, whereArgs...)     // WHERE 过滤值
	args = append(args, params.Threshold) // HAVING
	args = append(args, params.Embedding) // ORDER BY 距离
	args = append(args, params.TopK)      // LIMIT

	rows, err := r.conn.Query(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("vector retrieve %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()

	results, err := scanRetrieveRows(rows)
	if err != nil {
		return nil, err
	}
	log.Infof("[ClickHouse] Vector retrieval found %d results in %s", len(results), table)
	return buildRetrieveResult(results, types.VectorRetrieverType), nil
}

// DeleteByChunkIDList 按 chunk_id 删除（同步 mutation，成功返回后检索不可见）。
func (r *clickhouseRepository) DeleteByChunkIDList(ctx context.Context,
	chunkIDList []string, dimension int, _ string,
) error {
	return r.deleteByField(ctx, fieldChunkID, chunkIDList, dimension)
}

// DeleteByKnowledgeIDList 按 knowledge_id 删除。
func (r *clickhouseRepository) DeleteByKnowledgeIDList(ctx context.Context,
	knowledgeIDList []string, dimension int, _ string,
) error {
	return r.deleteByField(ctx, fieldKnowledgeID, knowledgeIDList, dimension)
}

// DeleteBySourceIDList 按 source_id 删除。
func (r *clickhouseRepository) DeleteBySourceIDList(ctx context.Context,
	sourceIDList []string, dimension int, _ string,
) error {
	return r.deleteByField(ctx, fieldSourceID, sourceIDList, dimension)
}

// deleteByField 统一删除实现：ALTER TABLE ... DELETE WHERE col IN (...)
// 加同步等待。ClickHouse 不支持 DELETE FROM 语法，删除只能走 mutation。
//
// 竞态语义：mutation 只作用于提交时已存在的 parts，删除返回后新写入的同键
// 行不会被误删（实验 E6c 实证）；"删除后重写"的可见性由版本列 + FINAL 决定。
func (r *clickhouseRepository) deleteByField(ctx context.Context,
	field string, ids []string, dimension int,
) error {
	log := logger.GetLogger(ctx)
	if len(ids) == 0 {
		return nil
	}
	if err := r.checkConn(); err != nil {
		return err
	}

	table := r.getTableName(dimension)
	exists, err := r.tableExists(ctx, table)
	if err != nil {
		return fmt.Errorf("check table %s: %w", table, err)
	}
	if !exists {
		// 表不存在视为已删（no-op），与检索路径的宽容语义一致。
		log.Warnf("[ClickHouse] Table %s does not exist, skip delete by %s", table, field)
		return nil
	}

	clause, args := inClause(field, ids)
	stmt := fmt.Sprintf("ALTER TABLE %s DELETE WHERE %s%s", quoteIdent(table), clause, mutationsSyncSetting)
	if err := r.conn.Exec(ctx, stmt, args...); err != nil {
		log.Errorf("[ClickHouse] Delete by %s failed: %v", field, err)
		return fmt.Errorf("delete by %s: %w", field, err)
	}
	log.Infof("[ClickHouse] Deleted rows from %s by %s (count=%d, sync)", table, field, len(ids))
	return nil
}

// BatchUpdateChunkEnabledStatus 批量更新 chunk 启用状态（同步 mutation）。
func (r *clickhouseRepository) BatchUpdateChunkEnabledStatus(ctx context.Context,
	chunkStatusMap map[string]bool,
) error {
	if len(chunkStatusMap) == 0 {
		return nil
	}
	if err := r.checkConn(); err != nil {
		return err
	}
	byValue := map[uint8][]string{}
	for chunkID, enabled := range chunkStatusMap {
		byValue[boolToUInt8(enabled)] = append(byValue[boolToUInt8(enabled)], chunkID)
	}
	return batchUpdateByChunkID(ctx, r, byValue, fieldIsEnabled)
}

// BatchUpdateChunkTagID 批量更新 chunk 标签（同步 mutation；空串表示无标签）。
func (r *clickhouseRepository) BatchUpdateChunkTagID(ctx context.Context,
	chunkTagMap map[string]string,
) error {
	if len(chunkTagMap) == 0 {
		return nil
	}
	if err := r.checkConn(); err != nil {
		return err
	}
	byValue := map[string][]string{}
	for chunkID, tagID := range chunkTagMap {
		byValue[tagID] = append(byValue[tagID], chunkID)
	}
	return batchUpdateByChunkID(ctx, r, byValue, fieldTagID)
}

// batchUpdateByChunkID 遍历全部维度表，对每个目标值分组发一条
// ALTER TABLE ... UPDATE col = ? WHERE chunk_id IN (...)（同步等待）。
// chunk 可能分布于多个维度表，因此逐表执行；未命中的表 mutation 为空操作。
func batchUpdateByChunkID[V comparable](ctx context.Context, r *clickhouseRepository,
	byValue map[V][]string, column string,
) error {
	tables, err := r.listEmbeddingTables(ctx)
	if err != nil {
		return fmt.Errorf("list tables: %w", err)
	}
	for _, table := range tables {
		for value, chunkIDs := range byValue {
			if err := r.alterUpdate(ctx, table, column, value, chunkIDs); err != nil {
				return err
			}
		}
	}
	return nil
}

// alterUpdate 发一条参数绑定的 ALTER TABLE ... UPDATE col = ? WHERE
// chunk_id IN (...)（同步等待）。column 仅接受列名常量，杜绝拼接注入。
func (r *clickhouseRepository) alterUpdate(ctx context.Context,
	table, column string, value any, chunkIDs []string,
) error {
	if len(chunkIDs) == 0 {
		return nil
	}
	switch column {
	case fieldIsEnabled, fieldTagID:
	default:
		return fmt.Errorf("clickhouse: refusing to update unlisted column %q", column)
	}

	clause, args := inClause(fieldChunkID, chunkIDs)
	stmt := fmt.Sprintf("ALTER TABLE %s UPDATE %s = ? WHERE %s%s",
		quoteIdent(table), column, clause, mutationsSyncSetting)
	full := append([]any{value}, args...)
	return r.conn.Exec(ctx, stmt, full...)
}

// copyPageSize 是 CopyIndices 的 keyset 分页大小（对齐 postgres 的 500，
// 大于 doris 的 64：ClickHouse OFFSET 深翻页代价更高，keyset 稳定）。
const copyPageSize = 500

// CopyIndices 把源知识库的 chunk 向量复制到目标知识库，避免重新 embedding。
//
// 与 doris/qdrant 的语义镜像（分页扫描 + chunk/knowledge/sourceID 三键翻译），
// 两点差异是有意为之：
//   - keyset 分页（ORDER BY source_id + 游标）替代 OFFSET：
//     复制写入的目标行与源行同表，OFFSET 在并发写入下会跳行/重行；
//   - 目标行键 = translateSourceID(...) 确定性推导，不生成新 UUID：
//     重复执行 CopyIndices 命中同一 (source_id, source_type) 键，由
//     ReplacingMergeTree 去重，幂等。
func (r *clickhouseRepository) CopyIndices(ctx context.Context,
	sourceKnowledgeBaseID string,
	sourceToTargetKBIDMap map[string]string,
	sourceToTargetChunkIDMap map[string]string,
	targetKnowledgeBaseID string,
	dimension int,
	_ string,
) error {
	log := logger.GetLogger(ctx)
	if len(sourceToTargetChunkIDMap) == 0 {
		return nil
	}
	if err := r.checkConn(); err != nil {
		return err
	}
	if err := r.ensureTable(ctx, dimension); err != nil {
		return err
	}

	table := r.getTableName(dimension)
	totalCopied := 0
	lastSourceID := ""
	firstPage := true

	for {
		rows, err := r.scanCopyPage(ctx, table, sourceKnowledgeBaseID, lastSourceID, firstPage)
		if err != nil {
			return fmt.Errorf("copy indices scan: %w", err)
		}
		batch, err := collectCopyRows(rows)
		closeErr := rows.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return fmt.Errorf("copy indices close: %w", closeErr)
		}
		if len(batch) == 0 {
			break
		}
		firstPage = false
		lastSourceID = batch[len(batch)-1].SourceID

		var targets []*VectorEmbedding
		for _, src := range batch {
			targetChunkID, ok := sourceToTargetChunkIDMap[src.ChunkID]
			if !ok {
				log.Warnf("[ClickHouse] Source chunk %s not in target mapping", src.ChunkID)
				continue
			}
			targetKnowledgeID, ok := sourceToTargetKBIDMap[src.KnowledgeID]
			if !ok {
				log.Warnf("[ClickHouse] Source knowledge %s not in target mapping", src.KnowledgeID)
				continue
			}
			dst := *src
			dst.SourceID = translateSourceID(src.SourceID, src.ChunkID, targetChunkID)
			dst.ChunkID = targetChunkID
			dst.KnowledgeID = targetKnowledgeID
			dst.KnowledgeBaseID = targetKnowledgeBaseID
			targets = append(targets, &dst)
		}

		if len(targets) > 0 {
			if err := r.batchInsertRows(ctx, table, targets); err != nil {
				return fmt.Errorf("copy indices insert: %w", err)
			}
			totalCopied += len(targets)
		}

		if len(batch) < copyPageSize {
			break
		}
	}
	log.Infof("[ClickHouse] CopyIndices done, dim=%d, copied=%d", dimension, totalCopied)
	return nil
}

// scanCopyPage 读取一页源行（keyset：source_id > 游标）。
// SourceID 全局唯一（chunk id 或 chunk-question id），单列游标即可稳定翻页；
// 排序键仍写全 (source_id, source_type) 与表 ORDER BY 对齐。
func (r *clickhouseRepository) scanCopyPage(ctx context.Context,
	table, sourceKnowledgeBaseID, lastSourceID string, firstPage bool,
) (chRows, error) {
	cols := strings.Join(copyColumns, ", ")
	if firstPage {
		stmt := fmt.Sprintf("SELECT %s FROM %s FINAL WHERE %s = ? ORDER BY %s, %s LIMIT ?",
			cols, quoteIdent(table), fieldKnowledgeBaseID, fieldSourceID, fieldSourceType)
		return r.conn.Query(ctx, stmt, sourceKnowledgeBaseID, copyPageSize)
	}
	stmt := fmt.Sprintf("SELECT %s FROM %s FINAL WHERE %s = ? AND %s > ? ORDER BY %s, %s LIMIT ?",
		cols, quoteIdent(table), fieldKnowledgeBaseID, fieldSourceID, fieldSourceID, fieldSourceType)
	return r.conn.Query(ctx, stmt, sourceKnowledgeBaseID, lastSourceID, copyPageSize)
}

// translateSourceID 把源 SourceID 翻译到目标 SourceID（规则镜像 doris）：
//   - 普通 chunk：SourceID == ChunkID -> targetChunkID
//   - 生成型问题：SourceID == "<chunkID>-<questionID>" -> "<targetChunkID>-<questionID>"
//   - 其他：原样保留（复制语义下不制造新身份）
func translateSourceID(originalSourceID, sourceChunkID, targetChunkID string) string {
	switch {
	case originalSourceID == sourceChunkID:
		return targetChunkID
	case strings.HasPrefix(originalSourceID, sourceChunkID+"-"):
		questionID := strings.TrimPrefix(originalSourceID, sourceChunkID+"-")
		return fmt.Sprintf("%s-%s", targetChunkID, questionID)
	default:
		return originalSourceID
	}
}

// toVectorEmbedding 把 IndexInfo + embedding 映射转换为行模型。
// 向量经 additionalParams["embedding"].(map[string][]float32) 按 SourceID 取出，
// 与 qdrant/milvus/doris 的上层约定一致。
func toVectorEmbedding(info *types.IndexInfo, additionalParams map[string]any) *VectorEmbedding {
	emb := &VectorEmbedding{
		Content:         info.Content,
		SourceID:        info.SourceID,
		SourceType:      int(info.SourceType),
		ChunkID:         info.ChunkID,
		KnowledgeID:     info.KnowledgeID,
		KnowledgeBaseID: info.KnowledgeBaseID,
		TagID:           info.TagID,
		IsEnabled:       info.IsEnabled,
	}
	if additionalParams != nil {
		if v, ok := additionalParams[fieldEmbedding]; ok {
			if m, ok := v.(map[string][]float32); ok {
				emb.Embedding = append([]float32(nil), m[info.SourceID]...)
			}
		}
	}
	return emb
}

// scanRetrieveRows 把检索结果行反序列化为 IndexWithScore 列表。
// 列序 = selectColumns + score；ID 字段回填业务键 source_id。
func scanRetrieveRows(rows chRows) ([]*types.IndexWithScore, error) {
	var out []*types.IndexWithScore
	for rows.Next() {
		var (
			sourceID, chunkID, knowledgeID, knowledgeBaseID, tagID, content string
			sourceType                                                      int32
			isEnabled                                                       uint8
			score                                                           float64
		)
		if err := rows.Scan(&sourceID, &sourceType, &chunkID, &knowledgeID,
			&knowledgeBaseID, &tagID, &isEnabled, &content, &score); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}
		out = append(out, &types.IndexWithScore{
			ID:              sourceID,
			Content:         content,
			SourceID:        sourceID,
			SourceType:      types.SourceType(sourceType),
			ChunkID:         chunkID,
			KnowledgeID:     knowledgeID,
			KnowledgeBaseID: knowledgeBaseID,
			TagID:           tagID,
			Score:           score,
			MatchType:       types.MatchTypeEmbedding,
			IsEnabled:       isEnabled == 1,
		})
	}
	return out, rows.Err()
}

// collectCopyRows 读取复制扫描页；embedding 以 []float32 绑定读回。
func collectCopyRows(rows chRows) ([]*VectorEmbedding, error) {
	var out []*VectorEmbedding
	for rows.Next() {
		var (
			sourceID, chunkID, knowledgeID, knowledgeBaseID, tagID, content string
			sourceType                                                      int32
			isEnabled                                                       uint8
			embedding                                                       []float32
		)
		if err := rows.Scan(&sourceID, &sourceType, &chunkID, &knowledgeID,
			&knowledgeBaseID, &tagID, &isEnabled, &content, &embedding); err != nil {
			return nil, fmt.Errorf("scan copy row: %w", err)
		}
		out = append(out, &VectorEmbedding{
			SourceID:        sourceID,
			SourceType:      int(sourceType),
			ChunkID:         chunkID,
			KnowledgeID:     knowledgeID,
			KnowledgeBaseID: knowledgeBaseID,
			TagID:           tagID,
			IsEnabled:       isEnabled == 1,
			Content:         content,
			Embedding:       embedding,
		})
	}
	return out, rows.Err()
}

// buildRetrieveResult 把结果列表包装成 RetrieveResult。
func buildRetrieveResult(results []*types.IndexWithScore,
	retrieverType types.RetrieverType,
) []*types.RetrieveResult {
	return []*types.RetrieveResult{{
		Results:             results,
		RetrieverEngineType: types.ClickhouseRetrieverEngineType,
		RetrieverType:       retrieverType,
		Error:               nil,
	}}
}

// calculateStorageSize 估算单行存储成本（payload + 向量 + HNSW 邻居 + 元数据），
// 与 doris/qdrant 算法一致，仅用于配额估算。
func calculateStorageSize(emb *VectorEmbedding) int64 {
	var payload int64
	payload += int64(len(emb.Content))
	payload += int64(len(emb.SourceID))
	payload += int64(len(emb.ChunkID))
	payload += int64(len(emb.KnowledgeID))
	payload += int64(len(emb.KnowledgeBaseID))
	payload += int64(len(emb.TagID))
	payload += 8 // source_type int

	var vec, hnsw int64
	if len(emb.Embedding) > 0 {
		vec = int64(len(emb.Embedding)) * 4
		const hnswM = 16 // clickhouse 25.8 vector_similarity 默认 M
		hnsw = hnswM * 2 * 8
	}
	const metaBytes int64 = 24
	return payload + vec + hnsw + metaBytes
}
