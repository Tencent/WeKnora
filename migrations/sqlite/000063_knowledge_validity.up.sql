ALTER TABLE knowledges ADD COLUMN valid_from DATETIME;
ALTER TABLE knowledges ADD COLUMN valid_until DATETIME;

CREATE INDEX idx_knowledges_valid_from
    ON knowledges (tenant_id, knowledge_base_id, valid_from)
    WHERE deleted_at IS NULL AND valid_from IS NOT NULL;
CREATE INDEX idx_knowledges_valid_until
    ON knowledges (tenant_id, knowledge_base_id, valid_until)
    WHERE deleted_at IS NULL AND valid_until IS NOT NULL;
