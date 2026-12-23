BEGIN;

-- The upstream Knowledge model has no document creator field. Only server-
-- verified creation flows may insert this mapping; legacy documents remain
-- without a creator rather than deriving authority from editable metadata.
CREATE TABLE IF NOT EXISTS acl_document_creators (
    tenant_id INTEGER NOT NULL CONSTRAINT ck_acl_creator_tenant CHECK (tenant_id > 0),
    knowledge_id VARCHAR(36) NOT NULL,
    user_id VARCHAR(36) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT pk_acl_document_creators PRIMARY KEY (tenant_id, knowledge_id),
    CONSTRAINT fk_acl_creator_knowledge FOREIGN KEY (tenant_id, knowledge_id)
        REFERENCES knowledges (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_acl_creator_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);

DO $$
DECLARE expected RECORD;
BEGIN
    FOR expected IN SELECT * FROM (VALUES
        ('pk_acl_document_creators', 'p'),
        ('ck_acl_creator_tenant', 'c'),
        ('fk_acl_creator_knowledge', 'f'),
        ('fk_acl_creator_user', 'f')
    ) AS required(constraint_name, constraint_type)
    LOOP
        IF NOT EXISTS (
            SELECT 1 FROM pg_constraint c
            WHERE c.conrelid = to_regclass(format('%I.%I', current_schema(), 'acl_document_creators'))
              AND c.conname = expected.constraint_name
              AND c.contype = expected.constraint_type::"char" AND c.convalidated
        ) THEN
            RAISE EXCEPTION 'incompatible ACL schema: missing constraint acl_document_creators.%', expected.constraint_name;
        END IF;
    END LOOP;
END $$;

COMMIT;
