package migration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPostgresMigrations(t *testing.T) {
	dsn, source := os.Getenv("WEKNORA_ACL_TEST_DSN"), os.Getenv("WEKNORA_ACL_MIGRATION_DIR")
	if dsn == "" || source == "" {
		t.Skip("run tests/integration/test_migration_runner.sh")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := Verify(context.Background(), db, os.DirFS(source)); err == nil {
		t.Fatal("unmigrated database unexpectedly verified")
	}
	sql, err := os.ReadFile(filepath.Join(source, "000001_document_acl.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	broken := t.TempDir()
	badSQL := strings.Replace(string(sql), "COMMIT;", "SELECT no_such_acl_function();\nCOMMIT;", 1)
	if badSQL == string(sql) {
		t.Fatal("missing migration terminator")
	}
	if err := os.WriteFile(filepath.Join(broken, "000001_document_acl.up.sql"), []byte(badSQL), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(filepath.Join(source, "000002_document_creator.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "000002_document_creator.up.sql"), second, 0o600); err != nil {
		t.Fatal(err)
	}
	third, err := os.ReadFile(filepath.Join(source, "000003_external_binding.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "000003_external_binding.up.sql"), third, 0o600); err != nil {
		t.Fatal(err)
	}
	fourth, err := os.ReadFile(filepath.Join(source, "000004_retrieval_candidates.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "000004_retrieval_candidates.up.sql"), fourth, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Apply(context.Background(), db, os.DirFS(broken)); err == nil {
		t.Fatal("invalid migration unexpectedly succeeded")
	}
	var markerCount int64
	if err := db.Raw(
		"SELECT count(*) FROM information_schema.columns " +
			"WHERE table_schema=current_schema() AND table_name='knowledges' AND column_name='acl_protected'",
	).Scan(&markerCount).Error; err != nil ||
		markerCount != 0 {
		t.Fatalf("failed migration was not rolled back: %d %v", markerCount, err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- Apply(context.Background(), db, os.DirFS(source)) }()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent apply: %v", err)
		}
	}
	if err := Apply(context.Background(), db, os.DirFS(source)); err != nil {
		t.Fatalf("repeat apply: %v", err)
	}
	if err := Verify(context.Background(), db, os.DirFS(source)); err != nil {
		t.Fatalf("verify applied migrations: %v", err)
	}
	if err := db.Exec(
		"ALTER TABLE acl_document_policies DISABLE TRIGGER trg_acl_mark_document_protected",
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := Verify(context.Background(), db, os.DirFS(source)); err == nil {
		t.Fatal("disabled protection trigger unexpectedly verified")
	}
	if err := db.Exec(
		"ALTER TABLE acl_document_policies ENABLE TRIGGER trg_acl_mark_document_protected",
	).Error; err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Raw("SELECT count(*) FROM acl_schema_migrations WHERE version IN (1, 2, 3, 4)").
		Scan(&count).Error; err != nil ||
		count != 4 {
		t.Fatalf("migration tracking: %d %v", count, err)
	}
	var creatorTable string
	if err := db.Raw("SELECT COALESCE(to_regclass('acl_document_creators')::text, '')").
		Scan(&creatorTable).Error; err != nil ||
		creatorTable == "" {
		t.Fatalf("creator table missing: %q %v", creatorTable, err)
	}
	// Simulate an installation that recorded the original v1 migration only.
	if err := db.Exec(
		"DROP INDEX idx_acl_inherited_knowledge_scope; DROP TABLE acl_external_bindings; " +
			"DROP TABLE acl_document_creators; DELETE FROM acl_schema_migrations WHERE version IN (2,3,4)",
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := Verify(context.Background(), db, os.DirFS(source)); err == nil {
		t.Fatal("pending migration unexpectedly verified")
	}
	if err := Apply(context.Background(), db, os.DirFS(source)); err != nil {
		t.Fatalf("upgrade from v1: %v", err)
	}
	if err := db.Raw("SELECT count(*) FROM acl_schema_migrations WHERE version IN (1, 2, 3, 4)").
		Scan(&count).Error; err != nil ||
		count != 4 {
		t.Fatalf("upgrade tracking: %d %v", count, err)
	}
	if err := Apply(context.Background(), db, os.DirFS(broken)); err == nil ||
		!strings.Contains(err.Error(), "checksum") {
		t.Fatalf("modified migration accepted: %v", err)
	}
	if err := db.Exec(
		"INSERT INTO acl_schema_migrations (version,checksum) VALUES (5, ?)",
		strings.Repeat("0", 64),
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := Apply(context.Background(), db, os.DirFS(source)); err == nil ||
		!strings.Contains(err.Error(), "unknown") {
		t.Fatalf("unknown later migration accepted: %v", err)
	}
	if err := Verify(context.Background(), db, os.DirFS(source)); err == nil {
		t.Fatal("unknown newer migration unexpectedly verified")
	}
}
