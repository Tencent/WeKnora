CREATE TABLE IF NOT EXISTS config_rows_old (
    tenant_id         BIGINT       NOT NULL,
    knowledge_base_id VARCHAR(36)  NOT NULL,
    table_name        VARCHAR(255) NOT NULL,
    row_id            VARCHAR(255) NOT NULL,
    values_json       TEXT         NOT NULL,
    knowledge_id      VARCHAR(36)  NOT NULL DEFAULT '',
    updated_at        DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (tenant_id, knowledge_base_id, table_name, row_id)
);
INSERT INTO config_rows_old (tenant_id, knowledge_base_id, table_name, row_id, values_json, knowledge_id, updated_at)
    SELECT tenant_id, knowledge_base_id, table_name, row_id, values_json, knowledge_id, updated_at FROM config_rows;
DROP TABLE config_rows;
ALTER TABLE config_rows_old RENAME TO config_rows;

CREATE TABLE IF NOT EXISTS snapshot_heads_old (
    tenant_id         BIGINT       NOT NULL,
    knowledge_base_id VARCHAR(36)  NOT NULL,
    table_name        VARCHAR(255) NOT NULL,
    knowledge_id      VARCHAR(36)  NOT NULL,
    PRIMARY KEY (tenant_id, knowledge_base_id, table_name)
);
INSERT INTO snapshot_heads_old (tenant_id, knowledge_base_id, table_name, knowledge_id)
    SELECT tenant_id, knowledge_base_id, table_name, knowledge_id FROM snapshot_heads;
DROP TABLE snapshot_heads;
ALTER TABLE snapshot_heads_old RENAME TO snapshot_heads;
