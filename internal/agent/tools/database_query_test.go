package tools

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDatabaseQueryInjectsEnabledChunkFilter(t *testing.T) {
	tool := NewDatabaseQueryTool(nil, types.SearchTargets{{
		Type:            types.SearchTargetTypeKnowledgeBase,
		KnowledgeBaseID: "kb-1",
	}})

	securedSQL, err := tool.validateAndSecureSQL(
		context.Background(), "SELECT c.id, c.content FROM chunks c WHERE c.chunk_type = 'faq'",
		1,
	)
	if err != nil {
		t.Fatalf("validateAndSecureSQL() error = %v", err)
	}
	if !strings.Contains(securedSQL, "c.is_enabled = true") {
		t.Fatalf("Agent SQL must exclude disabled chunks:\n%s", securedSQL)
	}
}

// Execute the secured SQL against synthetic rows so the test checks access,
// rather than just the spelling of an injected predicate.
func TestDatabaseQuerySharedTenantScope(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
 CREATE TABLE chunks (id TEXT, tenant_id INTEGER, knowledge_base_id TEXT,
 knowledge_id TEXT, is_enabled BOOLEAN, deleted_at TEXT);
 INSERT INTO chunks VALUES
 ('shared', 2, 'shared-kb', 'shared-doc', true, NULL),
 ('own', 1, 'own-kb', 'own-doc', true, NULL),
 ('unshared', 2, 'private-kb', 'private-doc', true, NULL),
 ('wrong-owner', 3, 'shared-kb', 'shared-doc', true, NULL),
 ('swapped-owner', 2, 'own-kb', 'own-doc', true, NULL),
 ('disabled', 2, 'shared-kb', 'shared-doc', false, NULL),
 ('deleted', 2, 'shared-kb', 'shared-doc', true, '2026-01-01');`)
	if err != nil {
		t.Fatal(err)
	}
	tool := NewDatabaseQueryTool(nil, types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "shared-kb", TenantID: 2},
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "own-kb", TenantID: 1},
	})
	const sampled = "SELECT 1 FROM chunks TABLESAMPLE SYSTEM (5)"
	if secured, err := tool.validateAndSecureSQL(context.Background(), sampled, 1); err == nil || secured != "" {
		t.Fatalf("sampled table produced SQL %q, error %v", secured, err)
	}
	// TABLESAMPLE inside a quoted identifier is an ordinary table alias.
	secured, err := tool.validateAndSecureSQL(
		context.Background(), `SELECT "TABLESAMPLE".id FROM chunks AS "TABLESAMPLE" ORDER BY "TABLESAMPLE".id`, 1,
	)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(secured)
	if err != nil {
		t.Fatalf("query %s: %v", secured, err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		got = append(got, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "own,shared" {
		t.Fatalf("authorized own and shared rows = %v, want [own shared]; SQL: %s", got, secured)
	}
}

func TestDatabaseQueryRejectsEmptyScope(t *testing.T) {
	for name, targets := range map[string]types.SearchTargets{
		"nil":                  nil,
		"empty":                {},
		"nil target":           {nil},
		"empty KB":             {{Type: types.SearchTargetTypeKnowledgeBase, TenantID: 2}},
		"empty document scope": {{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "shared-kb", TenantID: 2}},
	} {
		t.Run(name, func(t *testing.T) {
			tool := NewDatabaseQueryTool(nil, targets)
			secured, err := tool.validateAndSecureSQL(context.Background(), "SELECT id FROM chunks", 1)
			if err == nil || secured != "" {
				t.Fatalf("empty scope produced executable SQL %q, error %v", secured, err)
			}
		})
	}
}

// A scope whose rows live in a dedicated store must not query chunks on the
// primary DB, where they would be silently missing. This holds for the
// caller's own workspace and for a shared KB whose source workspace owns a
// dedicated store; a scope made only of primary-DB workspaces keeps chunks.
func TestDatabaseQueryDropsChunksForDedicatedStoreScopes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE tenants (id INTEGER PRIMARY KEY, data_store_mode TEXT, deleted_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO tenants (id, data_store_mode) VALUES
	 (1, 'primary'), (2, 'dedicated'), (3, 'primary'), (4, NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	const query = "SELECT c.id FROM chunks c"

	cases := map[string]struct {
		caller  uint64
		targets types.SearchTargets
		blocked bool
	}{
		"primary caller and sources": {1, types.SearchTargets{
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1},
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-3", TenantID: 3},
		}, false},
		"undecided source": {4, types.SearchTargets{
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-4"},
		}, false},
		"dedicated caller": {2, types.SearchTargets{
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-2"},
		}, true},
		"shared KB from dedicated source": {1, types.SearchTargets{
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1},
			{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-2", TenantID: 2},
		}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tool := NewDatabaseQueryTool(db, tc.targets)
			_, err := tool.validateAndSecureSQL(context.Background(), query, tc.caller)
			if gotBlocked := err != nil; gotBlocked != tc.blocked {
				t.Fatalf("chunks query blocked = %v, want %v (error: %v)", gotBlocked, tc.blocked, err)
			}
			// Metadata tables stay queryable for every scope.
			if _, err := tool.validateAndSecureSQL(context.Background(),
				"SELECT k.title FROM knowledges k", tc.caller); err != nil {
				t.Fatalf("metadata query rejected: %v", err)
			}
		})
	}
}
