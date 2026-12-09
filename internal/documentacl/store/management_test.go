package store

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestAuditedPolicyTransitionIsAtomic(t *testing.T) {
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
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id) " +
			"VALUES ('manage-doc',1,'manage-kb'); CREATE TABLE acl_test_audit (mode text, version bigint)",
	).Error; err != nil {
		t.Fatal(err)
	}
	s := New(db)
	ctx := context.Background()
	audit := func(tx *gorm.DB, change Change) error {
		return tx.Exec("INSERT INTO acl_test_audit (mode,version) VALUES (?,?)", change.Mode, change.Version).Error
	}
	grants := []policy.Subject{{Type: policy.User, ID: "alice"}}
	if _, err := s.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		1,
		"manage-doc",
		"wrong-kb",
		0,
		policy.Restricted,
		grants,
		"manager",
		audit,
	); !errors.Is(
		err,
		ErrNotFound,
	) {
		t.Fatalf("wrong KB accepted: %v", err)
	}
	if _, err := s.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		1,
		"manage-doc",
		"manage-kb",
		0,
		policy.Restricted,
		grants,
		"manager",
		audit,
	); err != nil {
		t.Fatal(err)
	}
	failAudit := func(*gorm.DB, Change) error { return errors.New("audit unavailable") }
	if _, err := s.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		1,
		"manage-doc",
		"manage-kb",
		1,
		policy.Inherit,
		nil,
		"manager",
		failAudit,
	); err == nil {
		t.Fatal("failed audit committed transition")
	}
	state, err := s.Lookup(ctx, 1, "manage-doc")
	if err != nil || !state.Protected || state.Version != 1 || state.Policy.Mode != policy.Restricted ||
		len(state.Policy.Grants) != 1 {
		t.Fatalf("failed transition: %#v %v", state, err)
	}
	if _, err := s.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		1,
		"manage-doc",
		"manage-kb",
		1,
		policy.Inherit,
		nil,
		"manager",
		audit,
	); err != nil {
		t.Fatal(err)
	}
	state, err = s.Lookup(ctx, 1, "manage-doc")
	if err != nil || state.Protected || state.Version != 2 || state.Policy.Mode != policy.Inherit ||
		len(state.Policy.Grants) != 0 {
		t.Fatalf("inherit transition: %#v %v", state, err)
	}
	var count int64
	if err := db.Table("acl_test_audit").Count(&count).Error; err != nil || count != 2 {
		t.Fatalf("audit rows=%d err=%v", count, err)
	}
	if _, err := s.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		1,
		"manage-doc",
		"manage-kb",
		2,
		policy.Restricted,
		grants,
		"manager",
		nil,
	); !errors.Is(
		err,
		ErrInvalid,
	) {
		t.Fatalf("missing audit: %v", err)
	}
	if err := db.Exec("UPDATE knowledges SET acl_protected=true WHERE id='manage-doc'").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		1,
		"manage-doc",
		"manage-kb",
		2,
		policy.Inherit,
		nil,
		"manager",
		audit,
	); !errors.Is(
		err,
		ErrPolicyInconsistent,
	) {
		t.Fatalf("inconsistent protection marker: %v", err)
	}
}
