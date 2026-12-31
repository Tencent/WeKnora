package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
)

// legacySQLiteV07BaselineTablesDDL creates tables that were added in-place to
// migrations/sqlite/000000_init.up.sql between v0.7.0 and v0.8.0. All
// statements use IF NOT EXISTS so fresh and v0.8.0+ databases are untouched.
const legacySQLiteV07BaselineTablesDDL = `
CREATE TABLE IF NOT EXISTS wiki_pages (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    slug              VARCHAR(255) NOT NULL,
    title             VARCHAR(512) NOT NULL DEFAULT '',
    page_type         VARCHAR(32) NOT NULL DEFAULT 'summary',
    status            VARCHAR(32) NOT NULL DEFAULT 'published',
    content           TEXT NOT NULL DEFAULT '',
    summary           TEXT NOT NULL DEFAULT '',
    parent_slug       VARCHAR(255) NOT NULL DEFAULT '',
    folder_id         VARCHAR(36) NOT NULL DEFAULT '',
    category_path     TEXT DEFAULT '[]',
    wiki_path         VARCHAR(1024) NOT NULL DEFAULT '',
    depth             INTEGER NOT NULL DEFAULT 0,
    sort_order        INTEGER NOT NULL DEFAULT 0,
    source_refs       TEXT DEFAULT '[]',
    chunk_refs        TEXT DEFAULT '[]',
    in_links          TEXT DEFAULT '[]',
    out_links         TEXT DEFAULT '[]',
    page_metadata     TEXT DEFAULT '{}',
    aliases           TEXT DEFAULT '[]',
    version           INTEGER NOT NULL DEFAULT 1,
    last_edit_source  VARCHAR(16) NOT NULL DEFAULT '',
    last_editor_id    VARCHAR(64) NOT NULL DEFAULT '',
    created_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at        DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_wiki_pages_kb_slug
    ON wiki_pages (knowledge_base_id, slug) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_wiki_pages_kb_id ON wiki_pages (knowledge_base_id);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_page_type ON wiki_pages (knowledge_base_id, page_type);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_parent_slug ON wiki_pages (knowledge_base_id, parent_slug);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_tree
    ON wiki_pages (knowledge_base_id, page_type, wiki_path, sort_order, title);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_folder ON wiki_pages (knowledge_base_id, folder_id);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_tenant_id ON wiki_pages (tenant_id);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_deleted_at ON wiki_pages (deleted_at);

CREATE TABLE IF NOT EXISTS wiki_folders (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL DEFAULT 0,
    knowledge_base_id VARCHAR(36) NOT NULL,
    parent_id         VARCHAR(36) NOT NULL DEFAULT '',
    name              VARCHAR(255) NOT NULL,
    path              VARCHAR(1024) NOT NULL DEFAULT '',
    depth             INTEGER NOT NULL DEFAULT 0,
    sort_order        INTEGER NOT NULL DEFAULT 0,
    created_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at        DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_wiki_folders_parent_name
    ON wiki_folders (knowledge_base_id, parent_id, name) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_wiki_folders_parent ON wiki_folders (knowledge_base_id, parent_id);
CREATE INDEX IF NOT EXISTS idx_wiki_folders_deleted_at ON wiki_folders (deleted_at);

CREATE TABLE IF NOT EXISTS wiki_page_issues (
    id                      VARCHAR(36) PRIMARY KEY,
    tenant_id               INTEGER NOT NULL,
    knowledge_base_id       VARCHAR(36) NOT NULL,
    slug                    VARCHAR(255) NOT NULL,
    issue_type              VARCHAR(50) NOT NULL,
    description             TEXT NOT NULL,
    suspected_knowledge_ids TEXT,
    status                  VARCHAR(20) NOT NULL DEFAULT 'pending',
    reported_by             VARCHAR(100) NOT NULL,
    created_at              DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at              DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at              DATETIME
);
CREATE INDEX IF NOT EXISTS idx_wiki_page_issues_tenant_id ON wiki_page_issues(tenant_id);
CREATE INDEX IF NOT EXISTS idx_wiki_page_issues_knowledge_base_id ON wiki_page_issues(knowledge_base_id);
CREATE INDEX IF NOT EXISTS idx_wiki_page_issues_slug ON wiki_page_issues(slug);
CREATE INDEX IF NOT EXISTS idx_wiki_page_issues_status ON wiki_page_issues(status);

CREATE TABLE IF NOT EXISTS wiki_page_revisions (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    page_id           VARCHAR(36) NOT NULL,
    slug              VARCHAR(255) NOT NULL,
    version           INTEGER NOT NULL,
    title             VARCHAR(512) NOT NULL DEFAULT '',
    page_type         VARCHAR(32) NOT NULL DEFAULT 'summary',
    status            VARCHAR(32) NOT NULL DEFAULT 'published',
    content           TEXT NOT NULL DEFAULT '',
    summary           TEXT NOT NULL DEFAULT '',
    aliases           TEXT DEFAULT '[]',
    edit_source       VARCHAR(16) NOT NULL DEFAULT '',
    editor_id         VARCHAR(64) NOT NULL DEFAULT '',
    edited_at         DATETIME DEFAULT CURRENT_TIMESTAMP,
    created_at        DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_wiki_page_revisions_page_version
    ON wiki_page_revisions (page_id, version);
CREATE INDEX IF NOT EXISTS idx_wiki_page_revisions_kb_slug
    ON wiki_page_revisions (knowledge_base_id, slug);

CREATE TABLE IF NOT EXISTS chunk_revisions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    chunk_id VARCHAR(36) NOT NULL,
    revision INTEGER NOT NULL,
    content TEXT NOT NULL DEFAULT '',
    is_enabled BOOLEAN NOT NULL DEFAULT 1,
    editor_id VARCHAR(64) NOT NULL DEFAULT '',
    edit_source VARCHAR(16) NOT NULL DEFAULT 'user',
    edited_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(chunk_id, revision)
);
CREATE INDEX IF NOT EXISTS idx_chunk_revisions_tenant_chunk ON chunk_revisions(tenant_id, chunk_id);

CREATE TABLE IF NOT EXISTS tenant_sandbox_configs (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    name VARCHAR(255) NOT NULL,
    description TEXT,
    sandbox_type VARCHAR(32) NOT NULL,
    config TEXT NOT NULL DEFAULT '{}',
    cordoned_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_tenant_sandbox_configs_tenant_id ON tenant_sandbox_configs(tenant_id);
CREATE INDEX IF NOT EXISTS idx_tenant_sandbox_configs_deleted_at ON tenant_sandbox_configs(deleted_at);
CREATE UNIQUE INDEX IF NOT EXISTS uq_tenant_sandbox_configs_tenant_name
    ON tenant_sandbox_configs(tenant_id, name) WHERE deleted_at IS NULL;
`

type legacySQLiteColumnSpec struct {
	table string
	col   string
	defn  string
}

var legacySQLiteV07BaselineColumns = []legacySQLiteColumnSpec{
	{"knowledge_bases", "wiki_config", "TEXT"},
	{
		"knowledge_bases",
		"indexing_strategy",
		`TEXT DEFAULT '{"vector_enabled":true,"keyword_enabled":true,"wiki_enabled":false,"graph_enabled":false}'`,
	},
	{"knowledges", "custom_metadata", "TEXT NOT NULL DEFAULT '{}'"},
	{"sessions", "sandbox_config_id", "VARCHAR(36)"},
	{"messages", "artifacts", "TEXT DEFAULT '[]'"},
	{"chunks", "source_content", "TEXT NOT NULL DEFAULT ''"},
	{"chunks", "content_revision", "INTEGER NOT NULL DEFAULT 0"},
	{"chunks", "index_status", "VARCHAR(16) NOT NULL DEFAULT 'ready'"},
	{"chunks", "last_editor_id", "VARCHAR(64) NOT NULL DEFAULT ''"},
	{"chunks", "context_header", "TEXT NOT NULL DEFAULT ''"},
	{"audit_logs", "scope_type", "VARCHAR(32) NOT NULL DEFAULT ''"},
	{"audit_logs", "scope_id", "VARCHAR(64) NOT NULL DEFAULT ''"},
	{"mcp_oauth_tokens", "refresh_lease_id", "VARCHAR(36)"},
	{"mcp_oauth_tokens", "refresh_lease_until", "DATETIME"},
	{"tenant_api_keys", "scope_type", "TEXT NOT NULL DEFAULT 'tenant'"},
}

func legacySQLiteColumnExists(db *sql.DB, table, column string) (tableExists bool, colExists bool, err error) {
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info("%s")`, table))
	if err != nil {
		return false, false, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notnull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
			return false, false, err
		}
		tableExists = true
		if strings.EqualFold(name, column) {
			colExists = true
		}
	}
	return tableExists, colExists, rows.Err()
}

// repairLegacySQLiteV07Baseline bridges released v0.7.0–v0.7.2 Lite databases
// whose 000000_init.up.sql predated baseline objects later relied on by
// migrations 000001 (wiki_pages) and 000023 (messages.artifacts). It also
// reports whether migration 000009 (embed_channels.allow_memory) was already
// applied by v0.7.0's initial schema so the runner can mark v9 applied without
// failing on duplicate column or dropping user data.
func repairLegacySQLiteV07Baseline(ctx context.Context, db *sql.DB, currentVersion uint) (skipV9 bool, err error) {
	if db == nil || currentVersion >= 23 {
		return false, nil
	}

	if _, err := db.ExecContext(ctx, legacySQLiteV07BaselineTablesDDL); err != nil {
		return false, fmt.Errorf("repair legacy SQLite baseline tables: %w", err)
	}

	repairedCols := 0
	for _, spec := range legacySQLiteV07BaselineColumns {
		tableExists, colExists, err := legacySQLiteColumnExists(db, spec.table, spec.col)
		if err != nil {
			return false, fmt.Errorf("inspect %s.%s: %w", spec.table, spec.col, err)
		}
		if !tableExists || colExists {
			continue
		}
		ddl := fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN "%s" %s`, spec.table, spec.col, spec.defn)
		if _, err := db.ExecContext(ctx, ddl); err != nil {
			return false, fmt.Errorf("repair legacy SQLite column %s.%s: %w", spec.table, spec.col, err)
		}
		repairedCols++
	}

	indexDDLs := []struct {
		table string
		sql   string
	}{
		{
			"audit_logs",
			`CREATE INDEX IF NOT EXISTS idx_audit_logs_tenant_scope_desc ` +
				`ON audit_logs(tenant_id, scope_type, scope_id, id DESC)`,
		},
		{
			"tenant_api_keys",
			`CREATE INDEX IF NOT EXISTS idx_tenant_api_keys_scope_type ON tenant_api_keys(scope_type)`,
		},
	}
	for _, idx := range indexDDLs {
		tableExists, _, err := legacySQLiteColumnExists(db, idx.table, "id")
		if err != nil {
			return false, err
		}
		if tableExists {
			if _, err := db.ExecContext(ctx, idx.sql); err != nil {
				return false, fmt.Errorf("repair legacy SQLite index on %s: %w", idx.table, err)
			}
		}
	}

	if currentVersion < 9 {
		_, hasAllowMemory, err := legacySQLiteColumnExists(db, "embed_channels", "allow_memory")
		if err != nil {
			return false, fmt.Errorf("inspect embed_channels.allow_memory: %w", err)
		}
		skipV9 = hasAllowMemory
	}

	if repairedCols > 0 || skipV9 {
		logger.Infof(
			ctx,
			"Repaired legacy v0.7.x SQLite baseline before migration (version=%d, cols_added=%d, skip_v9=%v)",
			currentVersion,
			repairedCols,
			skipV9,
		)
	}
	return skipV9, nil
}
