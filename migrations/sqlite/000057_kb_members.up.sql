-- Migration: 000057_kb_members
-- SQLite counterpart of the PostgreSQL 000143 migration. SQLite 3.46 (the
-- version bundled in the CI driver, mattn/go-sqlite3 v1.14.24) supports both
-- partial unique indexes and ADD COLUMN ... CHECK, so the schema matches
-- PostgreSQL exactly.

ALTER TABLE knowledge_bases
    ADD COLUMN visibility VARCHAR(16) NOT NULL DEFAULT 'tenant'
    CHECK (visibility IN ('tenant', 'members'));

CREATE TABLE IF NOT EXISTS kb_members (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    tenant_id    INTEGER NOT NULL,
    kb_id        VARCHAR(36) NOT NULL,
    subject_type VARCHAR(16) NOT NULL DEFAULT 'user',
    subject_id   VARCHAR(36) NOT NULL,
    role         VARCHAR(16) NOT NULL,
    created_by   VARCHAR(36) NOT NULL DEFAULT '',
    created_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at   DATETIME
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_kb_members_subject_unique
    ON kb_members(kb_id, subject_type, subject_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_kb_members_tenant_subject
    ON kb_members(tenant_id, subject_type, subject_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_kb_members_kb_role
    ON kb_members(kb_id, role) WHERE deleted_at IS NULL;
