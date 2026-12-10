-- Migration 000145: guidance exposure log.
--
-- One row per (candidate shown, trigger page). knowledge_base_id scopes
-- de-duplication to a KB so the same slug in two knowledge bases cannot
-- collide, and the candidate index serves the two hot updates that every
-- effective page view and click performs.

CREATE TABLE IF NOT EXISTS memory_guide_exposures (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    subject_id        VARCHAR(512) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    session_id        VARCHAR(36),
    trigger_slug      VARCHAR(255),
    candidate_slug    VARCHAR(255),
    strategy          VARCHAR(32),
    rank              INTEGER,
    shown_at          TIMESTAMP WITH TIME ZONE,
    clicked_at        TIMESTAMP WITH TIME ZONE,
    qualified_view_at TIMESTAMP WITH TIME ZONE
);

CREATE INDEX IF NOT EXISTS idx_mastery_exposure_scope
    ON memory_guide_exposures (tenant_id, subject_id, shown_at);

CREATE INDEX IF NOT EXISTS idx_mastery_exposure_candidate
    ON memory_guide_exposures (tenant_id, subject_id, knowledge_base_id, candidate_slug);
