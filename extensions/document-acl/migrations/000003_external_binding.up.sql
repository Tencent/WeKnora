BEGIN;

CREATE TABLE IF NOT EXISTS acl_external_bindings (
    tenant_id INTEGER NOT NULL CONSTRAINT ck_acl_binding_tenant CHECK (tenant_id > 0),
    knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    source_id TEXT NOT NULL CONSTRAINT ck_acl_binding_source CHECK (length(btrim(source_id)) > 0),
    external_document_id TEXT NOT NULL CONSTRAINT ck_acl_binding_document CHECK (length(btrim(external_document_id)) > 0),
    identity_namespace TEXT NOT NULL CONSTRAINT ck_acl_binding_namespace CHECK (length(btrim(identity_namespace)) > 0),
    CONSTRAINT pk_acl_external_bindings PRIMARY KEY (tenant_id, knowledge_id),
    CONSTRAINT uq_acl_external_binding UNIQUE (tenant_id, knowledge_base_id, source_id, external_document_id),
    CONSTRAINT fk_acl_binding_knowledge FOREIGN KEY (tenant_id, knowledge_id)
        REFERENCES knowledges (tenant_id, id) ON DELETE CASCADE
);

COMMIT;
