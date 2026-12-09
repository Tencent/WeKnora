-- Guidance exposure log (Lite). Mirrors versioned 000145.

CREATE TABLE IF NOT EXISTS memory_guide_exposures (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    subject_id        VARCHAR(512) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    session_id        VARCHAR(36),
    trigger_slug      VARCHAR(255),
    candidate_slug    VARCHAR(255),
    strategy          VARCHAR(32),
    rank              INTEGER,
    shown_at          DATETIME,
    clicked_at        DATETIME,
    qualified_view_at DATETIME
);

CREATE INDEX IF NOT EXISTS idx_mastery_exposure_scope
    ON memory_guide_exposures (tenant_id, subject_id, shown_at);

CREATE INDEX IF NOT EXISTS idx_mastery_exposure_candidate
    ON memory_guide_exposures (tenant_id, subject_id, knowledge_base_id, candidate_slug);
