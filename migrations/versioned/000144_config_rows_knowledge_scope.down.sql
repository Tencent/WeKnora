-- Revert to KB-wide sheet ownership. Rows that would collide under the old
-- primary key must be removed first; the caller is responsible for deciding
-- which knowledge keeps each sheet.
ALTER TABLE config_rows
    DROP CONSTRAINT IF EXISTS config_rows_pkey;
ALTER TABLE config_rows
    ADD PRIMARY KEY (tenant_id, knowledge_base_id, table_name, row_id);

ALTER TABLE snapshot_heads
    DROP CONSTRAINT IF EXISTS snapshot_heads_pkey;
ALTER TABLE snapshot_heads
    ADD PRIMARY KEY (tenant_id, knowledge_base_id, table_name);
