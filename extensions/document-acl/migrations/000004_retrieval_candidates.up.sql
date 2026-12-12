BEGIN;

CREATE INDEX IF NOT EXISTS idx_acl_inherited_knowledge_scope
    ON knowledges (knowledge_base_id, tenant_id, id)
    WHERE deleted_at IS NULL AND NOT acl_protected;

COMMIT;
