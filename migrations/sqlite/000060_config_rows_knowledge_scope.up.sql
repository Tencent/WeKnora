-- SQLite cannot drop a PRIMARY KEY in place; rebuild both tables.
CREATE TABLE IF NOT EXISTS config_rows_new (
    tenant_id         BIGINT       NOT NULL,
    knowledge_base_id VARCHAR(36)  NOT NULL,
    knowledge_id      VARCHAR(36)  NOT NULL DEFAULT '',
    table_name        VARCHAR(255) NOT NULL,
    row_id            VARCHAR(255) NOT NULL,
    values_json       TEXT         NOT NULL,
    updated_at        DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (tenant_id, knowledge_base_id, knowledge_id, table_name, row_id)
);
INSERT INTO config_rows_new (tenant_id, knowledge_base_id, knowledge_id, table_name, row_id, values_json, updated_at)
    SELECT tenant_id, knowledge_base_id, knowledge_id, table_name, row_id, values_json, updated_at FROM config_rows;
DROP TABLE config_rows;
ALTER TABLE config_rows_new RENAME TO config_rows;

CREATE TABLE IF NOT EXISTS snapshot_heads_new (
    tenant_id         BIGINT       NOT NULL,
    knowledge_base_id VARCHAR(36)  NOT NULL,
    knowledge_id      VARCHAR(36)  NOT NULL DEFAULT '',
    table_name        VARCHAR(255) NOT NULL,
    PRIMARY KEY (tenant_id, knowledge_base_id, knowledge_id, table_name)
);
INSERT INTO snapshot_heads_new (tenant_id, knowledge_base_id, knowledge_id, table_name)
    SELECT tenant_id, knowledge_base_id, knowledge_id, table_name FROM snapshot_heads;
DROP TABLE snapshot_heads;
ALTER TABLE snapshot_heads_new RENAME TO snapshot_heads;
