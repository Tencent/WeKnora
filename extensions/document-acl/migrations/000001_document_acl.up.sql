BEGIN;

-- Document ACL extension schema. This migration targets PostgreSQL.
-- The marker survives policy loss so a formerly restricted document is not
-- interpreted as an ordinary inherited document when its policy is missing.
ALTER TABLE knowledges
    ADD COLUMN IF NOT EXISTS acl_protected BOOLEAN NOT NULL DEFAULT FALSE;

-- IF NOT EXISTS must not silently accept an incompatible pre-existing marker.
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema() AND table_name = 'knowledges'
          AND column_name = 'acl_protected' AND data_type = 'boolean'
          AND is_nullable = 'NO' AND column_default IN ('false', 'false::boolean')
    ) THEN
        RAISE EXCEPTION 'incompatible knowledges.acl_protected column';
    END IF;
END $$;

-- PostgreSQL needs a unique key matching both columns for the composite FK.
-- The native id remains the primary key and the native data model is retained.
CREATE UNIQUE INDEX IF NOT EXISTS idx_acl_knowledges_tenant_id
    ON knowledges (tenant_id, id);

CREATE TABLE IF NOT EXISTS acl_document_policies (
    tenant_id INTEGER NOT NULL CONSTRAINT ck_acl_policy_tenant CHECK (tenant_id > 0),
    knowledge_id VARCHAR(36) NOT NULL,
    mode VARCHAR(16) NOT NULL DEFAULT 'inherit'
        CONSTRAINT ck_acl_policy_mode CHECK (mode IN ('inherit', 'restricted', 'external')),
    status VARCHAR(16) NOT NULL DEFAULT 'active'
        CONSTRAINT ck_acl_policy_status CHECK (status IN ('active', 'pending', 'error', 'expired')),
    source_id TEXT,
    source_revision TEXT,
    version BIGINT NOT NULL DEFAULT 1 CONSTRAINT ck_acl_policy_version CHECK (version > 0),
    synced_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT pk_acl_document_policies PRIMARY KEY (tenant_id, knowledge_id),
    CONSTRAINT fk_acl_policy_knowledge FOREIGN KEY (tenant_id, knowledge_id)
        REFERENCES knowledges (tenant_id, id) ON DELETE CASCADE
);

-- Restrictive policies set the marker in the same transaction. Switching
-- back to inherit must clear it explicitly after the application has
-- completed its transition checks.
CREATE OR REPLACE FUNCTION acl_mark_document_protected()
RETURNS TRIGGER AS $$
BEGIN
    IF NEW.mode IN ('restricted', 'external') THEN
        EXECUTE format(
            'UPDATE %I.knowledges SET acl_protected = TRUE WHERE tenant_id = $1 AND id = $2',
            TG_TABLE_SCHEMA
        ) USING NEW.tenant_id, NEW.knowledge_id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_acl_mark_document_protected ON acl_document_policies;
CREATE TRIGGER trg_acl_mark_document_protected
    AFTER INSERT OR UPDATE OF mode ON acl_document_policies
    FOR EACH ROW EXECUTE FUNCTION acl_mark_document_protected();

CREATE TABLE IF NOT EXISTS acl_document_grants (
    id UUID CONSTRAINT pk_acl_document_grants PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id INTEGER NOT NULL CONSTRAINT ck_acl_grant_tenant CHECK (tenant_id > 0),
    knowledge_id VARCHAR(36) NOT NULL,
    subject_type VARCHAR(32) NOT NULL CONSTRAINT ck_acl_grant_type CHECK (subject_type IN (
        'user', 'external_user', 'external_group', 'external_org', 'api_key', 'mcp_endpoint'
    )),
    subject_id TEXT NOT NULL CONSTRAINT ck_acl_grant_subject CHECK (length(btrim(subject_id)) > 0),
    identity_namespace TEXT NOT NULL DEFAULT '',
    created_by TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT ck_acl_grant_external_namespace CHECK (
        subject_type NOT IN ('external_user', 'external_group', 'external_org')
        OR length(btrim(identity_namespace)) > 0
    ),
    CONSTRAINT uq_acl_document_grant UNIQUE (
        tenant_id, knowledge_id, subject_type, subject_id, identity_namespace
    ),
    CONSTRAINT fk_acl_grant_policy FOREIGN KEY (tenant_id, knowledge_id)
        REFERENCES acl_document_policies (tenant_id, knowledge_id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS acl_external_identities (
    id UUID CONSTRAINT pk_acl_external_identities PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id INTEGER NOT NULL CONSTRAINT ck_acl_identity_tenant CHECK (tenant_id > 0),
    user_id VARCHAR(36) NOT NULL CONSTRAINT fk_acl_identity_user REFERENCES users (id) ON DELETE CASCADE,
    identity_namespace TEXT NOT NULL CONSTRAINT ck_acl_identity_namespace CHECK (length(btrim(identity_namespace)) > 0),
    external_subject_type VARCHAR(16) NOT NULL
        CONSTRAINT ck_acl_identity_type CHECK (external_subject_type IN ('user', 'group', 'org')),
    external_subject_id TEXT NOT NULL CONSTRAINT ck_acl_identity_subject CHECK (length(btrim(external_subject_id)) > 0),
    status VARCHAR(16) NOT NULL DEFAULT 'active' CONSTRAINT ck_acl_identity_status CHECK (status IN ('active', 'revoked')),
    verified_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_acl_external_identity UNIQUE (
        tenant_id, user_id, identity_namespace, external_subject_type, external_subject_id
    )
);

-- Reject partially present tables instead of accepting IF NOT EXISTS as proof
-- that the primary keys, policy checks and foreign keys are present.
DO $$
DECLARE
    expected RECORD;
BEGIN
    FOR expected IN SELECT * FROM (VALUES
        ('acl_document_policies', 'pk_acl_document_policies', 'p'),
        ('acl_document_policies', 'ck_acl_policy_tenant', 'c'),
        ('acl_document_policies', 'ck_acl_policy_mode', 'c'),
        ('acl_document_policies', 'ck_acl_policy_status', 'c'),
        ('acl_document_policies', 'ck_acl_policy_version', 'c'),
        ('acl_document_policies', 'fk_acl_policy_knowledge', 'f'),
        ('acl_document_grants', 'pk_acl_document_grants', 'p'),
        ('acl_document_grants', 'ck_acl_grant_tenant', 'c'),
        ('acl_document_grants', 'ck_acl_grant_type', 'c'),
        ('acl_document_grants', 'ck_acl_grant_subject', 'c'),
        ('acl_document_grants', 'ck_acl_grant_external_namespace', 'c'),
        ('acl_document_grants', 'uq_acl_document_grant', 'u'),
        ('acl_document_grants', 'fk_acl_grant_policy', 'f'),
        ('acl_external_identities', 'pk_acl_external_identities', 'p'),
        ('acl_external_identities', 'ck_acl_identity_tenant', 'c'),
        ('acl_external_identities', 'ck_acl_identity_namespace', 'c'),
        ('acl_external_identities', 'ck_acl_identity_type', 'c'),
        ('acl_external_identities', 'ck_acl_identity_subject', 'c'),
        ('acl_external_identities', 'ck_acl_identity_status', 'c'),
        ('acl_external_identities', 'uq_acl_external_identity', 'u'),
        ('acl_external_identities', 'fk_acl_identity_user', 'f')
    ) AS required(table_name, constraint_name, constraint_type)
    LOOP
        IF NOT EXISTS (
            SELECT 1 FROM pg_constraint c
            WHERE c.conrelid = to_regclass(format('%I.%I', current_schema(), expected.table_name))
              AND c.conname = expected.constraint_name
              AND c.contype = expected.constraint_type::"char" AND c.convalidated
        ) THEN
            RAISE EXCEPTION 'incompatible ACL schema: missing constraint %.%',
                expected.table_name, expected.constraint_name;
        END IF;
    END LOOP;
END $$;

-- Repair any restrictive policy whose marker was lost before this migration.
-- Never clear a marker automatically when a policy is absent or inherits.
UPDATE knowledges AS k
SET acl_protected = TRUE
FROM acl_document_policies AS p
WHERE k.tenant_id = p.tenant_id AND k.id = p.knowledge_id
  AND p.mode IN ('restricted', 'external') AND k.acl_protected = FALSE;

CREATE INDEX IF NOT EXISTS idx_acl_grants_subject
    ON acl_document_grants (tenant_id, subject_type, identity_namespace, subject_id);
CREATE INDEX IF NOT EXISTS idx_acl_external_identities_user
    ON acl_external_identities (tenant_id, user_id, status);

COMMIT;
