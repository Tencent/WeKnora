package clickhouse

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/logger"
)

// getTableName 返回某维度对应的物理表名：<base>_<dim>。
//
// 不同 embedding 模型（不同维度）的数据互不冲突；注意去重键 ORDER BY
// (source_id, source_type) 只在单表内成立，禁止引入 PARTITION BY 改变
// 去重范围。
func (r *clickhouseRepository) getTableName(dimension int) string {
	return fmt.Sprintf("%s_%d", r.tableBaseName, dimension)
}

// ensureTable 保证目标维度的表存在；结果缓存在 initializedTables，
// 同一进程内同一维度只真正打一次 system.tables + DDL。
//
// vector_similarity(HNSW) 索引在建表后由 ClickHouse 后台异步构建；
// 索引未就绪期间检索退化为精确扫描（结果正确、速度较慢），不阻塞写入。
func (r *clickhouseRepository) ensureTable(ctx context.Context, dimension int) error {
	if _, ok := r.initializedTables.Load(dimension); ok {
		return nil
	}

	log := logger.GetLogger(ctx)
	tableName := r.getTableName(dimension)

	exists, err := r.tableExists(ctx, tableName)
	if err != nil {
		log.Errorf("[ClickHouse] Failed to check table existence: %v", err)
		return fmt.Errorf("check table existence: %w", err)
	}

	if !exists {
		log.Infof("[ClickHouse] Creating table %s with dimension %d", tableName, dimension)
		if err := r.createTable(ctx, tableName, dimension); err != nil {
			log.Errorf("[ClickHouse] Failed to create table: %v", err)
			return fmt.Errorf("create table: %w", err)
		}
	}

	r.initializedTables.Store(dimension, true)
	return nil
}

// tableExists 通过 system.tables 判断表是否存在。
func (r *clickhouseRepository) tableExists(ctx context.Context, tableName string) (bool, error) {
	const q = `SELECT count() FROM system.tables WHERE database = ? AND name = ?`
	var n uint64
	if err := r.conn.QueryRow(ctx, q, r.database, tableName).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// createTable 发出建表 DDL；返回成功即代表表可写（ANN 索引后台构建）。
func (r *clickhouseRepository) createTable(ctx context.Context, tableName string, dimension int) error {
	return r.conn.Exec(ctx, buildCreateTableDDL(tableName, dimension))
}

// buildCreateTableDDL 生成维度表建表语句。
//
// 关键点：
//   - ENGINE = ReplacingMergeTree(_version)：显式版本列（服务端写入时刻，微秒）。
//     不带版本列的 ReplacingMergeTree 按"物理最后写入"胜出，与业务最新版本无关
//     （实验 E5 实测乱序版本仍保留后插入行）；带 _version 后 merge 与 FINAL
//     均保留最大版本行。
//   - ORDER BY (source_id, source_type)：行身份 = 业务键，与 postgres 引擎的
//     upsert 键一致；重复写入同键即替换语义，BatchSave 无需先删后插。
//   - vector_similarity('hnsw','cosineDistance',dim)：原生 HNSW，25.8 起 GA，
//     必须带维度参数；量化/M/ef_construction 用服务端默认值。
//   - 不指定 PARTITION BY / SAMPLE BY：分区会把去重限制在分区内，破坏业务键
//     全局唯一语义。
//
// dimension 为受控 int，表名来自配置前缀 + 维度拼接，无注入面。
func buildCreateTableDDL(tableName string, dimension int) string {
	const tpl = "CREATE TABLE IF NOT EXISTS `%s` (\n" +
		"    source_id         String,\n" +
		"    source_type       Int32,\n" +
		"    chunk_id          String,\n" +
		"    knowledge_id      String,\n" +
		"    knowledge_base_id String,\n" +
		"    tag_id            String,\n" +
		"    is_enabled        UInt8,\n" +
		"    content           String,\n" +
		"    embedding         Array(Float32),\n" +
		"    _version          UInt64 DEFAULT toUnixTimestamp64Micro(now64(6)),\n" +
		"    INDEX idx_emb embedding TYPE vector_similarity('hnsw', 'cosineDistance', %d)\n" +
		") ENGINE = ReplacingMergeTree(_version)\n" +
		"ORDER BY (source_id, source_type);"
	return fmt.Sprintf(tpl, tableName, dimension)
}

// listEmbeddingTables 返回当前 database 下所有 <base>_<dim> 表名，
// 用于跨维度 BatchUpdate。LIKE 中的下划线需转义，避免误匹配。
func (r *clickhouseRepository) listEmbeddingTables(ctx context.Context) ([]string, error) {
	const q = `SELECT name FROM system.tables WHERE database = ? AND name LIKE ?`
	rows, err := r.conn.Query(ctx, q, r.database, r.tableBaseName+"\\_%")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		names = append(names, n)
	}
	return names, rows.Err()
}
