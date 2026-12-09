package store

import (
	"context"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPostgresRecordedFileOrigins(t *testing.T) {
	dsn := os.Getenv("WEKNORA_ACL_TEST_DSN")
	if dsn == "" {
		t.Skip("run tests/integration/test_repository.sh")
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
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	err = tx.Exec(`
CREATE TEMP TABLE knowledges (id text PRIMARY KEY, tenant_id bigint NOT NULL, knowledge_base_id ` +
		`text NOT NULL, file_path text, deleted_at timestamptz);
CREATE TEMP TABLE knowledge_bases (id text PRIMARY KEY, tenant_id bigint NOT NULL, deleted_at timestamptz);
CREATE TEMP TABLE resources (id text PRIMARY KEY, handle text NOT NULL, tenant_id bigint NOT NULL, ` +
		`physical_path text NOT NULL, state text NOT NULL, deleted_at timestamptz);
CREATE TEMP TABLE resource_bindings (resource_id text NOT NULL, tenant_id bigint NOT NULL, ` +
		`owner_type text NOT NULL, owner_id text NOT NULL);
INSERT INTO knowledge_bases VALUES ('kb',1,NULL),('other-kb',2,NULL);
INSERT INTO knowledges VALUES ('a',1,'kb','resource://shared',NULL),('b',1,'kb',NULL,NULL),('raw',` +
		`1,'kb','local://1/raw.pdf',NULL),('deleted',1,'kb',NULL,now()),('foreign',2,'other-kb',NULL,NULL);
INSERT INTO knowledges VALUES ('legacy',1,'kb','/data/fixture/1/shared.png',NULL),
('mismatched-path',1,'kb','/data/fixture/2/mismatch.png',NULL);
INSERT INTO resources VALUES ('res','shared',1,'local://1/shared.png','active',NULL),('unknown',` +
		`'unknown',1,'local://1/unknown.png','active',NULL),('mixed','mixed',1,'local://1/mixed.png','active',NULL);
INSERT INTO resource_bindings VALUES ('res',1,'knowledge','a'),('res',1,'knowledge','b'),('mixed',` +
		`1,'message','m');`).Error
	if err != nil {
		t.Fatal(err)
	}
	repo := New(tx).WithLocalFileRoot("/data/fixture")
	ctx := context.Background()
	for _, path := range []string{
		"resource://shared", "local://1/shared.png", "local:/1/shared.png",
		"/data/fixture/1/shared.png", "1/shared.png", "data/fixture/1/shared.png",
	} {
		result, err := repo.RecordedFileOrigins(ctx, 1, path)
		if err != nil || result.Unresolved || len(result.Documents) != 3 || result.Documents[0].ID != "a" ||
			result.Documents[1].ID != "b" || result.Documents[2].ID != "legacy" {
			t.Fatalf("%s: %#v %v", path, result, err)
		}
	}
	result, err := repo.RecordedFileOrigins(ctx, 1, "local://1/raw.pdf")
	if err != nil || result.Unresolved || len(result.Documents) != 1 || result.Documents[0].ID != "raw" {
		t.Fatalf("raw: %#v %v", result, err)
	}
	for _, path := range []string{
		"local://1/unknown.png",
		"local://1/missing.png",
		"local://1/mixed.png",
		"/data/fixture/2/mismatch.png",
	} {
		result, err := repo.RecordedFileOrigins(ctx, 1, path)
		if err != nil || !result.Unresolved {
			t.Fatalf("%s should be unresolved: %#v %v", path, result, err)
		}
	}
	if err := tx.Exec(
		`INSERT INTO resources VALUES ('alias','alias',1,'local://1/shared.png','active',NULL)`,
	).Error; err != nil {
		t.Fatal(err)
	}
	result, err = repo.RecordedFileOrigins(ctx, 1, "resource://shared")
	if err != nil || !result.Unresolved {
		t.Fatalf("unbound alias: %#v %v", result, err)
	}
	if err := tx.Exec(
		`INSERT INTO knowledges VALUES ('orphan',1,'kb','resource://missing-handle',NULL)`,
	).Error; err != nil {
		t.Fatal(err)
	}
	result, err = repo.RecordedFileOrigins(ctx, 1, "resource://missing-handle")
	if err != nil || !result.Unresolved {
		t.Fatalf("missing catalog entry: %#v %v", result, err)
	}
	if err := tx.Exec(`DELETE FROM resources WHERE id='alias'`).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Exec(`UPDATE resources SET deleted_at=now() WHERE id='res'`).Error; err != nil {
		t.Fatal(err)
	}
	result, err = repo.RecordedFileOrigins(ctx, 1, "resource://shared")
	if err != nil || !result.Unresolved {
		t.Fatalf("deleted resource: %#v %v", result, err)
	}
	if err := tx.Exec(`UPDATE resources SET deleted_at=NULL WHERE id='res'`).Error; err != nil {
		t.Fatal(err)
	}
	for _, binding := range []string{
		"('res',1,'knowledge','missing')",
		"('res',1,'knowledge','deleted')",
		"('res',2,'knowledge','foreign')",
		"('res',1,'message','m')",
	} {
		if err := tx.Exec("INSERT INTO resource_bindings VALUES " + binding).Error; err != nil {
			t.Fatal(err)
		}
		result, err = repo.RecordedFileOrigins(ctx, 1, "resource://shared")
		if err != nil || !result.Unresolved {
			t.Fatalf("inconsistent binding %s: %#v %v", binding, result, err)
		}
		if err := tx.Exec(
			"DELETE FROM resource_bindings " +
				"WHERE resource_id='res' AND NOT (tenant_id=1 AND owner_type='knowledge' AND owner_id IN ('a','b'))",
		).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.RecordedFileOrigins(ctx, 0, "local://1/raw.pdf"); err == nil {
		t.Fatal("missing tenant accepted")
	}
}
