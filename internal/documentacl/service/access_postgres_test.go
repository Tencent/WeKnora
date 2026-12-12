package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPostgresAccessAndRevocation(t *testing.T) {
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
	if err := db.Exec(
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id,deleted_at) VALUES ('service-doc',1,'service-kb'," +
			"NULL), ('service-ordinary',1,'service-kb',NULL), ('service-deleted',1,'service-kb'," +
			"now()), ('service-other-tenant',2,'service-kb',NULL); INSERT INTO users (id) VALUES ('service-user')",
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"UPDATE knowledges SET folder_path = CASE id WHEN 'service-doc' THEN 'secret/child' ELSE 'ordinary' END",
	).Error; err != nil {
		t.Fatal(err)
	}
	repository := store.New(db)
	_, err = repository.ReplaceLocal(
		context.Background(),
		1,
		"service-doc",
		0,
		policy.Restricted,
		[]policy.Subject{{Type: policy.ExternalGroup, ID: "engineering", Namespace: "corp"}},
		"manager",
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO acl_external_identities (tenant_id,user_id,identity_namespace,external_subject_type," +
			"external_subject_id," +
			"status,verified_at) VALUES (1,'service-user','corp','group','engineering','active',now())",
	).Error; err != nil {
		t.Fatal(err)
	}
	request := Request{
		TenantID:        1,
		KnowledgeID:     "service-doc",
		KnowledgeBaseID: "service-kb",
		NativeAllowed:   true,
		Principal:       policy.Principal{TenantID: 1, Kind: policy.User, ID: "service-user"},
	}
	authorizer := New(repository, time.Now)
	allowed, err := authorizer.CheckAccess(context.Background(), request)
	if err != nil || !allowed {
		t.Fatalf("expected access: %v, %v", allowed, err)
	}
	wrongKB := request
	wrongKB.KnowledgeBaseID = "other-kb"
	if allowed, err := authorizer.CheckAccess(context.Background(), wrongKB); err == nil || allowed {
		t.Fatalf("document from wrong KB: %v, %v", allowed, err)
	}
	shared := request
	shared.Principal.TenantID = 2
	allowed, err = authorizer.CheckAccess(context.Background(), shared)
	if err != nil || !allowed {
		t.Fatalf("shared access: %v, %v", allowed, err)
	}
	shared.NativeAllowed = false
	allowed, err = authorizer.CheckAccess(context.Background(), shared)
	if err != nil || allowed {
		t.Fatalf("shared access without native grant: %v, %v", allowed, err)
	}
	if allowed, err := authorizer.FolderUnrestrictedForTransfer(
		context.Background(),
		1,
		"service-kb",
		"secret",
	); err != nil ||
		allowed {
		t.Fatalf("protected folder: %v, %v", allowed, err)
	}
	if allowed, err := authorizer.FolderUnrestrictedForTransfer(
		context.Background(),
		1,
		"service-kb",
		"ordinary",
	); err != nil ||
		!allowed {
		t.Fatalf("ordinary folder: %v, %v", allowed, err)
	}
	scopeRequest := ScopeRequest{
		TenantID:        1,
		KnowledgeBaseID: "service-kb",
		NativeAllowed:   true,
		Principal:       request.Principal,
	}
	scope, err := authorizer.BuildScope(context.Background(), scopeRequest)
	if err != nil || len(scope.KnowledgeIDs) != 2 || scope.KnowledgeIDs[0] != "service-doc" ||
		scope.KnowledgeIDs[1] != "service-ordinary" {
		t.Fatalf("initial scope: %#v, %v", scope, err)
	}
	if err := db.Exec(
		"UPDATE acl_external_identities SET status='revoked' WHERE user_id='service-user'",
	).Error; err != nil {
		t.Fatal(err)
	}
	allowed, err = authorizer.CheckAccess(context.Background(), request)
	if err != nil || allowed {
		t.Fatalf("revocation: %v, %v", allowed, err)
	}
	scope, err = authorizer.BuildScope(context.Background(), scopeRequest)
	if err != nil || len(scope.KnowledgeIDs) != 1 || scope.KnowledgeIDs[0] != "service-ordinary" {
		t.Fatalf("scope after revocation: %#v, %v", scope, err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	allowed, err = authorizer.CheckAccess(context.Background(), request)
	if err == nil || allowed {
		t.Fatalf("database unavailable: %v, %v", allowed, err)
	}
}

func TestPostgresExternalAccessLifecycle(t *testing.T) {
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
	if err := db.Exec(
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id) VALUES ('lifecycle-doc',1,'lifecycle-kb'); INSERT " +
			"INTO users (id) VALUES ('lifecycle-user'); INSERT INTO acl_external_identities (tenant_id,user_id," +
			"identity_namespace,external_subject_type,external_subject_id," +
			"status,verified_at) VALUES (1,'lifecycle-user','corp','group','engineering','active',now())",
	).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	repository := store.New(db)
	now := time.Now()
	authorizer := New(repository, func() time.Time { return now })
	request := Request{
		TenantID:        1,
		KnowledgeID:     "lifecycle-doc",
		KnowledgeBaseID: "lifecycle-kb",
		NativeAllowed:   true,
		Principal:       policy.Principal{TenantID: 1, Kind: policy.User, ID: "lifecycle-user"},
	}
	scopeRequest := ScopeRequest{
		TenantID:        1,
		KnowledgeBaseID: "lifecycle-kb",
		NativeAllowed:   true,
		Principal:       request.Principal,
	}
	check := func(stage string, want bool) {
		t.Helper()
		allowed, err := authorizer.CheckAccess(ctx, request)
		if err != nil || allowed != want {
			t.Fatalf("%s: access=%v want=%v err=%v", stage, allowed, want, err)
		}
		scope, err := authorizer.BuildScope(ctx, scopeRequest)
		if err != nil || (!want && len(scope.KnowledgeIDs) != 0) ||
			(want && (len(scope.KnowledgeIDs) != 1 || scope.KnowledgeIDs[0] != "lifecycle-doc")) {
			t.Fatalf("%s: scope=%#v want=%v err=%v", stage, scope, want, err)
		}
	}
	if err := db.Exec(`
INSERT INTO acl_document_policies
  (tenant_id,knowledge_id,mode,status,source_id,source_revision,synced_at,expires_at)
  VALUES (1,'lifecycle-doc','external','pending','source','v1',now(),now()+interval '1 hour');
INSERT INTO acl_external_bindings
  (tenant_id,knowledge_id,knowledge_base_id,source_id,external_document_id,identity_namespace)
  VALUES (1,'lifecycle-doc','lifecycle-kb','source','remote','corp');
`).Error; err != nil {
		t.Fatal(err)
	}
	check("pending", false)
	expiry := now.Add(time.Hour)
	if err := db.Exec(
		"UPDATE acl_document_policies SET status='active', expires_at=? WHERE knowledge_id='lifecycle-doc'", expiry,
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`
INSERT INTO acl_document_grants (tenant_id,knowledge_id,subject_type,subject_id,identity_namespace)
  VALUES (1,'lifecycle-doc','external_group','engineering','corp');
`).Error; err != nil {
		t.Fatal(err)
	}
	check("active", true)
	if err := db.Exec(
		"UPDATE acl_external_identities SET status='revoked' WHERE user_id='lifecycle-user'",
	).Error; err != nil {
		t.Fatal(err)
	}
	check("identity revoked", false)
	if err := db.Exec(
		"UPDATE acl_external_identities SET status='active' WHERE user_id='lifecycle-user'",
	).Error; err != nil {
		t.Fatal(err)
	}
	check("identity restored", true)
	now = expiry.Add(time.Second)
	check("expired", false)
	now = time.Now()
	if err := db.Exec(`
UPDATE acl_document_policies SET status='error', expires_at=NULL WHERE knowledge_id='lifecycle-doc';
`).Error; err != nil {
		t.Fatal(err)
	}
	check("sync failed", false)
}
