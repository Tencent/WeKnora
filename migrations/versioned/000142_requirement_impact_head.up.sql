CREATE TABLE snapshot_heads (
    tenant_id BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    table_name VARCHAR(255) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    PRIMARY KEY (tenant_id, knowledge_base_id, table_name)
);
