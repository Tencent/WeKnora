-- Persisted configuration snapshots, regression references and reports for
-- the requirement-impact flow (docs/reference/requirement-config-v1).
-- Rows are keyed by business ID within (tenant, KB, logical table); only
-- changed rows are rewritten on incremental ingest.

CREATE TABLE IF NOT EXISTS config_rows (
    tenant_id         BIGINT       NOT NULL,
    knowledge_base_id VARCHAR(36)  NOT NULL,
    table_name        VARCHAR(255) NOT NULL,
    row_id            VARCHAR(255) NOT NULL,
    values_json       TEXT         NOT NULL,
    knowledge_id      VARCHAR(36)  NOT NULL DEFAULT '',
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    PRIMARY KEY (tenant_id, knowledge_base_id, table_name, row_id)
);

CREATE TABLE IF NOT EXISTS "references" (
    id                BIGSERIAL PRIMARY KEY,
    tenant_id         BIGINT        NOT NULL,
    knowledge_base_id VARCHAR(36)   NOT NULL,
    knowledge_id      VARCHAR(36)   NOT NULL,
    rule_id           VARCHAR(255)  NOT NULL,
    field             VARCHAR(512)  NOT NULL,
    row_id            VARCHAR(255),
    feature           VARCHAR(512)  NOT NULL,
    tests_json        TEXT          NOT NULL DEFAULT '[]',
    source            VARCHAR(1024) NOT NULL,
    updated_at        TIMESTAMPTZ   NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_req_refs_scope ON "references" (tenant_id, knowledge_base_id, knowledge_id);
CREATE INDEX IF NOT EXISTS idx_references_field ON "references" (field);

CREATE TABLE IF NOT EXISTS report_rows (
    id                  BIGSERIAL PRIMARY KEY,
    tenant_id           BIGINT       NOT NULL,
    knowledge_base_id   VARCHAR(36)  NOT NULL,
    table_name          VARCHAR(255) NOT NULL,
    before_knowledge_id VARCHAR(36)  NOT NULL,
    after_knowledge_id  VARCHAR(36)  NOT NULL,
    mode                VARCHAR(16)  NOT NULL DEFAULT 'incremental',
    status              VARCHAR(32)  NOT NULL,
    report_json         TEXT         NOT NULL,
    created_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_req_reports_pair
    ON report_rows (tenant_id, knowledge_base_id, table_name, before_knowledge_id, after_knowledge_id);
