package native_test

import (
	"context"
	"errors"
	"os"
	"testing"

	upstreamrepository "github.com/Tencent/WeKnora/internal/application/repository"
	upstreamservice "github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/documentacl/native"
	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestNativeAuditParticipatesInACLTransaction(t *testing.T) {
	dsn := os.Getenv("WEKNORA_ACL_TEST_DSN")
	if dsn == "" {
		t.Skip("requires assembled PostgreSQL fixture")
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
	if err := db.AutoMigrate(&types.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id) VALUES ('audit-doc',1,'audit-kb')",
	).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	repository := store.New(db)
	writer := native.NewAuditWriter(
		ctx,
		"audit-kb",
		"admin",
		"/documents/audit-doc",
		"PUT",
		func(tx *gorm.DB) interfaces.AuditLogService {
			return upstreamservice.NewAuditLogService(upstreamrepository.NewAuditLogRepository(tx))
		},
	)
	grants := []policy.Subject{{Type: policy.User, ID: "alice"}}
	if _, err := repository.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		1,
		"audit-doc",
		"audit-kb",
		0,
		policy.Restricted,
		grants,
		"manager",
		writer,
	); err != nil {
		t.Fatal(err)
	}
	var before int64
	if err := db.Table("audit_logs").Where("target_id = ?", "audit-doc").Count(&before).Error; err != nil ||
		before != 2 {
		t.Fatalf("initial audit count %d, %v", before, err)
	}
	failAfterAudit := func(tx *gorm.DB, change store.Change) error {
		if err := writer(tx, change); err != nil {
			return err
		}
		return errors.New("injected audit failure")
	}
	if _, err := repository.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		1,
		"audit-doc",
		"audit-kb",
		1,
		policy.Inherit,
		nil,
		"manager",
		failAfterAudit,
	); err == nil {
		t.Fatal("expected audit failure")
	}
	state, err := repository.Lookup(ctx, 1, "audit-doc")
	if err != nil || !state.Protected || state.Version != 1 || state.Policy.Mode != policy.Restricted {
		t.Fatalf("rollback: %#v %v", state, err)
	}
	var after int64
	if err := db.Table("audit_logs").Where("target_id = ?", "audit-doc").Count(&after).Error; err != nil ||
		after != before {
		t.Fatalf("audit was not rolled back: %d %v", after, err)
	}
	if _, err := repository.ReplaceLocalForKnowledgeBaseAudited(
		ctx,
		1,
		"audit-doc",
		"audit-kb",
		1,
		policy.Inherit,
		nil,
		"manager",
		writer,
	); err != nil {
		t.Fatal(err)
	}
	var actions []string
	if err := db.Table("audit_logs").Where("target_id = ?", "audit-doc").Order("id").
		Pluck("action", &actions).Error; err != nil {
		t.Fatal(err)
	}
	expected := []string{
		"document_acl.updated",
		"document_acl.mode_changed",
		"document_acl.updated",
		"document_acl.mode_changed",
		"document_acl.revoked",
	}
	if len(actions) != len(expected) {
		t.Fatalf("actions: %#v", actions)
	}
	for i := range expected {
		if actions[i] != expected[i] {
			t.Fatalf("actions: %#v", actions)
		}
	}
}
