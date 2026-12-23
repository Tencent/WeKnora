package native_test

import (
	"context"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPatchedRepositoryCreatesDocumentAndCreatorAtomically(t *testing.T) {
	dsn := os.Getenv("WEKNORA_ACL_TEST_DSN")
	if dsn == "" || os.Getenv("WEKNORA_ACL_PRODUCTION_HOOK_TEST") != "1" {
		t.Skip("requires production hooks and disposable PostgreSQL")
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
	if err := tx.Exec(
		"CREATE SCHEMA acl_creation_hook; SET LOCAL search_path = acl_creation_hook,public",
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.AutoMigrate(&types.Knowledge{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Exec(
		`CREATE TABLE users (id varchar(36) PRIMARY KEY); CREATE ` +
			`UNIQUE INDEX acl_test_knowledge_owner ON knowledges(tenant_id,id); CREATE TABLE acl_document_creators ` +
			`(tenant_id integer NOT NULL, knowledge_id varchar(36) NOT NULL, user_id varchar(36) NOT NULL REFERENCES ` +
			`users(id), created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(tenant_id,knowledge_id), FOREIGN ` +
			`KEY(tenant_id,knowledge_id) REFERENCES knowledges(tenant_id,id)); INSERT INTO users VALUES ('hook-user')`,
	).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "hook-user")
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "hook-user"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	repo := repository.NewKnowledgeRepository(tx)
	doc := &types.Knowledge{
		ID:              "hook-document",
		TenantID:        1,
		KnowledgeBaseID: "hook-kb",
		Type:            "file",
		Title:           "fixture",
	}
	if err := repo.CreateKnowledge(ctx, doc); err != nil {
		t.Fatal(err)
	}
	creator, err := store.New(tx).Creator(ctx, 1, doc.ID)
	if err != nil || creator != "hook-user" {
		t.Fatalf("creator: %q %v", creator, err)
	}
	if err := tx.Exec("DROP TABLE acl_document_creators").Error; err != nil {
		t.Fatal(err)
	}
	second := &types.Knowledge{
		ID:              "hook-failure",
		TenantID:        1,
		KnowledgeBaseID: "hook-kb",
		Type:            "file",
		Title:           "fixture",
	}
	if err := repo.CreateKnowledge(ctx, second); err == nil {
		t.Fatal("expected creator persistence failure")
	}
	var count int64
	if err := tx.Table("knowledges").Where("id=?", second.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("failed creator did not roll back document: %d %v", count, err)
	}
}
