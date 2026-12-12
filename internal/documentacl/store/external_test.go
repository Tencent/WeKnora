package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestExternalBindingCorruptionFailsClosed(t *testing.T) {
	dsn := os.Getenv("WEKNORA_ACL_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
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
	if err = db.Exec(
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id) VALUES ('external-corrupt',1,'external-corrupt-kb')",
	).Error; err != nil {
		t.Fatal(err)
	}
	s := New(db)
	ctx := context.Background()
	if err := db.Exec(`
INSERT INTO acl_document_policies
  (tenant_id,knowledge_id,mode,status,source_id,source_revision,synced_at,expires_at)
  VALUES (1,'external-corrupt','external','active','source','v1',now(),now()+interval '1 hour');
INSERT INTO acl_external_bindings
  (tenant_id,knowledge_id,knowledge_base_id,source_id,external_document_id,identity_namespace)
  VALUES (1,'external-corrupt','external-corrupt-kb','source','remote','domain');
INSERT INTO acl_document_grants (tenant_id,knowledge_id,subject_type,subject_id,identity_namespace)
  VALUES (1,'external-corrupt','external_group','g','domain');
`).Error; err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"UPDATE acl_external_bindings SET identity_namespace='wrong' WHERE knowledge_id='external-corrupt'",
		"DELETE FROM acl_external_bindings WHERE knowledge_id='external-corrupt'",
	} {
		if err = db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
		if _, err = s.Lookup(ctx, 1, "external-corrupt"); !errors.Is(err, ErrPolicyInconsistent) {
			t.Fatalf("lookup allowed broken binding: %v", err)
		}
		if _, err = s.ListForKnowledgeBase(ctx, 1, "external-corrupt-kb"); !errors.Is(err, ErrPolicyInconsistent) {
			t.Fatalf("scope allowed broken binding: %v", err)
		}
	}
}
