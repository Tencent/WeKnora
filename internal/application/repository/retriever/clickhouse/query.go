package clickhouse

import (
	"math"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// 列名常量：ClickHouse 是 SQL 库，列名在 DDL/INSERT/SELECT/WHERE 多处复用。
const (
	fieldContent         = "content"
	fieldSourceID        = "source_id"
	fieldSourceType      = "source_type"
	fieldChunkID         = "chunk_id"
	fieldKnowledgeID     = "knowledge_id"
	fieldKnowledgeBaseID = "knowledge_base_id"
	fieldTagID           = "tag_id"
	fieldIsEnabled       = "is_enabled"
	fieldEmbedding       = "embedding"
)

// insertColumns 是 BatchSave 写入的列序（_version 走服务端 DEFAULT，不显式写）。
var insertColumns = []string{
	fieldSourceID, fieldSourceType, fieldChunkID, fieldKnowledgeID,
	fieldKnowledgeBaseID, fieldTagID, fieldIsEnabled, fieldContent, fieldEmbedding,
}

// selectColumns 是检索返回列（不含 embedding，省带宽）。
var selectColumns = []string{
	fieldSourceID, fieldSourceType, fieldChunkID, fieldKnowledgeID,
	fieldKnowledgeBaseID, fieldTagID, fieldIsEnabled, fieldContent,
}

// copyColumns 是 CopyIndices 分页扫描列（含 embedding，需搬运向量本身）。
var copyColumns = []string{
	fieldSourceID, fieldSourceType, fieldChunkID, fieldKnowledgeID,
	fieldKnowledgeBaseID, fieldTagID, fieldIsEnabled, fieldContent, fieldEmbedding,
}

// VectorEmbedding 是落到维度表里的一行的领域模型。
//
// 字段顺序与 insertColumns 一致，调整时需同步 batchInsertRows。
// 行身份是 (SourceID, SourceType) 复合键；不设独立自增/UUID 主键，
// 以保证重复写入与 CopyIndices 重放的幂等性（ReplacingMergeTree 去重）。
type VectorEmbedding struct {
	Content         string
	SourceID        string
	SourceType      int
	ChunkID         string
	KnowledgeID     string
	KnowledgeBaseID string
	TagID           string
	IsEnabled       bool
	Embedding       []float32
}

// whereCond 表示一个 WHERE 子条件：clause 为参数化 SQL 片段（带 ? 占位），
// args 为按序参数值。用户输入一律经 args 绑定，严禁拼入 clause。
type whereCond struct {
	clause string
	args   []any
}

// whereBuilder 把 RetrieveParams 的过滤条件翻译成 SQL WHERE 子句。
type whereBuilder struct {
	conds []whereCond
}

// addEqual 追加 field = ? 条件。
func (w *whereBuilder) addEqual(field string, value any) {
	w.conds = append(w.conds, whereCond{clause: field + " = ?", args: []any{value}})
}

// addIn 追加 field IN (?, ...) 条件；values 为空时不追加。
func (w *whereBuilder) addIn(field string, values []string) {
	if len(values) == 0 {
		return
	}
	clause, args := inClause(field, values)
	w.conds = append(w.conds, whereCond{clause: clause, args: args})
}

// addNotIn 追加 field NOT IN (?, ...) 条件；values 为空时不追加。
func (w *whereBuilder) addNotIn(field string, values []string) {
	if len(values) == 0 {
		return
	}
	clause, args := inClause(field, values)
	w.conds = append(w.conds, whereCond{clause: strings.Replace(clause, " IN (", " NOT IN (", 1), args: args})
}

// inClause 生成 "field IN (?, ?, ...)" 与参数数组。
func inClause(field string, values []string) (string, []any) {
	placeholders := make([]string, len(values))
	args := make([]any, len(values))
	for i, v := range values {
		placeholders[i] = "?"
		args[i] = v
	}
	return field + " IN (" + strings.Join(placeholders, ", ") + ")", args
}

// build 返回 WHERE 子句（不含 "WHERE " 前缀）与参数；无条件时返回恒真式。
func (w *whereBuilder) build() (string, []any) {
	if len(w.conds) == 0 {
		return "1 = 1", nil
	}
	parts := make([]string, len(w.conds))
	var args []any
	for i, c := range w.conds {
		parts[i] = c.clause
		args = append(args, c.args...)
	}
	return strings.Join(parts, " AND "), args
}

// buildBaseFilter 将 RetrieveParams 的过滤条件翻译为 whereBuilder。
// 默认追加 is_enabled = 1（禁用 chunk 不参与检索，与 Qdrant/Milvus/Doris 一致）。
func buildBaseFilter(params types.RetrieveParams) *whereBuilder {
	w := &whereBuilder{}
	w.addEqual(fieldIsEnabled, 1)
	w.addIn(fieldKnowledgeBaseID, params.KnowledgeBaseIDs)
	w.addIn(fieldKnowledgeID, params.KnowledgeIDs)
	w.addIn(fieldTagID, params.TagIDs)
	w.addNotIn(fieldKnowledgeID, params.ExcludeKnowledgeIDs)
	w.addNotIn(fieldChunkID, params.ExcludeChunkIDs)
	return w
}

// validateEmbedding 校验向量元素均为有限值。
//
// NaN/±Inf 会污染 cosineDistance 结果并使索引行为未定义；上游模型异常
// （GPU OOM、测试桩）可能产出非有限值，写前 fail-fast 比落脏数据安全。
func validateEmbedding(vec []float32) error {
	for i, v := range vec {
		if f := float64(v); math.IsNaN(f) || math.IsInf(f, 0) {
			return errInvalidEmbedding{index: i, value: v}
		}
	}
	return nil
}

// errInvalidEmbedding 记录非有限值下标，便于上层日志定位。
type errInvalidEmbedding struct {
	index int
	value float32
}

func (e errInvalidEmbedding) Error() string {
	return "clickhouse: embedding[" + strconv.Itoa(e.index) +
		"] is not finite: " + strconv.FormatFloat(float64(e.value), 'g', -1, 32)
}

// boolToUInt8 把 Go bool 转成 ClickHouse UInt8 列值。
func boolToUInt8(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// quoteIdent 用反引号包裹标识符；表名来自受控前缀 + int 维度。
func quoteIdent(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }
