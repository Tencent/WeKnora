-- Scope config_rows and snapshot_heads per knowledge (workbook).
--
-- Sheet names are not unique across workbooks: Sheet1/Sheet2/Sheet3 are shared
-- by 53/41/15 files in one directory. The old KB-wide primary key made the
-- first importer own the sheet name forever and rejected every later workbook
-- with "配置表已由其他文档管理". Logical table names stay as sheet names so
-- 回归引用 "表.字段" matching and cross-version comparison are unchanged; only
-- the storage partition moves under the owning knowledge.
--
-- Both tables already carry knowledge_id with no empty values, so this is a
-- constraint change only — no row rewrite is needed.

ALTER TABLE config_rows
    DROP CONSTRAINT IF EXISTS config_rows_pkey;
ALTER TABLE config_rows
    ADD PRIMARY KEY (tenant_id, knowledge_base_id, knowledge_id, table_name, row_id);

ALTER TABLE snapshot_heads
    DROP CONSTRAINT IF EXISTS snapshot_heads_pkey;
ALTER TABLE snapshot_heads
    ADD PRIMARY KEY (tenant_id, knowledge_base_id, knowledge_id, table_name);
