package store

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestExternalSyncIsAtomicAndRejectsStaleJobs(t *testing.T) {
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
	if err := db.Exec(
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id) " +
			"VALUES ('external-doc',1,'external-kb'); CREATE TABLE acl_sync_test_audit (status text, version bigint)",
	).Error; err != nil {
		t.Fatal(err)
	}
	s := New(db)
	ctx := context.Background()
	audit := func(tx *gorm.DB, c ExternalChange) error {
		return tx.Exec("INSERT INTO acl_sync_test_audit (status,version) VALUES (?,?)", c.Status, c.Version).Error
	}
	req := ExternalUpdate{
		TenantID:           1,
		KnowledgeBaseID:    "external-kb",
		KnowledgeID:        "external-doc",
		SourceID:           "source-1",
		ExternalDocumentID: "remote-doc",
		IdentityNamespace:  "corp",
		Actor:              "connector",
		ExpectedVersion:    0,
		Status:             policy.Pending,
	}
	version, err := s.UpdateExternal(ctx, req, audit)
	if err != nil || version != 1 {
		t.Fatalf("pending: %d %v", version, err)
	}
	state, err := s.Lookup(ctx, 1, "external-doc")
	if err != nil || !state.Protected || state.Policy.Mode != policy.External || state.Policy.Status != policy.Pending {
		t.Fatalf("pending state: %#v %v", state, err)
	}
	expiry := time.Now().Add(time.Hour)
	req.ExpectedVersion = version
	req.Status = policy.Active
	req.SourceRevision = "r1"
	req.ExpiresAt = &expiry
	req.Grants = []policy.Subject{{Type: policy.ExternalGroup, ID: "team", Namespace: "corp"}}
	version, err = s.UpdateExternal(ctx, req, audit)
	if err != nil || version != 2 {
		t.Fatalf("activate: %d %v", version, err)
	}
	state, err = s.Lookup(ctx, 1, "external-doc")
	if err != nil || len(state.Policy.Grants) != 1 || state.Policy.SourceRevision != "r1" {
		t.Fatalf("active state: %#v %v", state, err)
	}
	targets, err := s.ExternalTargetsForSource(ctx, 1, "external-kb", "source-1")
	if err != nil || len(targets) != 1 || targets[0].KnowledgeID != "external-doc" ||
		targets[0].ExternalDocumentID != "remote-doc" || targets[0].IdentityNamespace != "corp" ||
		targets[0].Version != version {
		t.Fatalf("source snapshot: %#v %v", targets, err)
	}
	for _, outside := range []ExternalTarget{
		{TenantID: 2, KnowledgeBaseID: "external-kb", SourceID: "source-1"},
		{TenantID: 1, KnowledgeBaseID: "other-kb", SourceID: "source-1"},
		{TenantID: 1, KnowledgeBaseID: "external-kb", SourceID: "source-2"},
	} {
		targets, err := s.ExternalTargetsForSource(ctx, outside.TenantID, outside.KnowledgeBaseID, outside.SourceID)
		if err != nil || len(targets) != 0 {
			t.Fatalf("scope %#v returned %#v: %v", outside, targets, err)
		}
	}
	if _, err = s.UpdateExternal(ctx, req, audit); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale job: %v", err)
	}
	req.ExpectedVersion = 2
	req.SourceID = "source-2"
	if _, err = s.UpdateExternal(ctx, req, audit); !errors.Is(err, ErrExternalManaged) {
		t.Fatalf("other source: %v", err)
	}
	req.SourceID = "source-1"
	req.IdentityNamespace = "foreign"
	req.Grants = nil
	if _, err = s.UpdateExternal(ctx, req, audit); !errors.Is(err, ErrExternalManaged) {
		t.Fatalf("identity domain changed: %v", err)
	}
	req.IdentityNamespace = "corp"
	req.ExternalDocumentID = "another-document"
	if _, err = s.UpdateExternal(ctx, req, audit); !errors.Is(err, ErrExternalManaged) {
		t.Fatalf("external document changed: %v", err)
	}
	req.ExternalDocumentID = "remote-doc"
	req.Grants = []policy.Subject{{Type: policy.ExternalGroup, ID: "team", Namespace: "other"}}
	if _, err = s.UpdateExternal(ctx, req, audit); !errors.Is(err, ErrInvalid) {
		t.Fatalf("foreign namespace: %v", err)
	}
	req.Grants = nil
	req.Status = policy.Status("error")
	req.SourceRevision = "r2"
	req.ExpiresAt = nil
	fail := func(*gorm.DB, ExternalChange) error { return errors.New("audit failed") }
	if _, err = s.UpdateExternal(ctx, req, fail); err == nil {
		t.Fatal("failed audit committed")
	}
	state, _ = s.Lookup(ctx, 1, "external-doc")
	if state.Version != 2 || state.Policy.Status != policy.Active || len(state.Policy.Grants) != 1 {
		t.Fatalf("rollback: %#v", state)
	}
	version, err = s.UpdateExternal(ctx, req, audit)
	if err != nil || version != 3 {
		t.Fatalf("failure state: %d %v", version, err)
	}
	state, _ = s.Lookup(ctx, 1, "external-doc")
	if !state.Protected || state.Policy.Status != "error" || len(state.Policy.Grants) != 0 {
		t.Fatalf("failed sync must deny: %#v", state)
	}
	var n int64
	if err = db.Table("acl_sync_test_audit").Count(&n).Error; err != nil || n != 3 {
		t.Fatalf("audit count %d %v", n, err)
	}
}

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
	audit := func(*gorm.DB, ExternalChange) error { return nil }
	req := ExternalUpdate{
		TenantID:           1,
		KnowledgeBaseID:    "external-corrupt-kb",
		KnowledgeID:        "external-corrupt",
		SourceID:           "s",
		ExternalDocumentID: "remote",
		IdentityNamespace:  "domain",
		Actor:              "connector",
		Status:             policy.Pending,
	}
	if _, err = s.UpdateExternal(ctx, req, audit); err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().Add(time.Hour)
	req.ExpectedVersion = 1
	req.Status = policy.Active
	req.SourceRevision = "v1"
	req.ExpiresAt = &expiry
	req.Grants = []policy.Subject{{Type: policy.ExternalGroup, ID: "g", Namespace: "domain"}}
	if _, err = s.UpdateExternal(ctx, req, audit); err != nil {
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

func TestExternalSyncConcurrentJobsUseVersion(t *testing.T) {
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
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id) VALUES ('external-race',1,'external-race-kb')",
	).Error; err != nil {
		t.Fatal(err)
	}
	s := New(db)
	ctx := context.Background()
	audit := func(*gorm.DB, ExternalChange) error { return nil }
	req := ExternalUpdate{
		TenantID:           1,
		KnowledgeBaseID:    "external-race-kb",
		KnowledgeID:        "external-race",
		SourceID:           "s",
		ExternalDocumentID: "remote",
		IdentityNamespace:  "domain",
		Actor:              "connector",
		Status:             policy.Pending,
	}
	if _, err = s.UpdateExternal(ctx, req, audit); err != nil {
		t.Fatal(err)
	}
	req.ExpectedVersion = 1
	req.Status = policy.Active
	req.SourceRevision = "v1"
	expiry := time.Now().Add(time.Hour)
	req.ExpiresAt = &expiry
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; _, err := s.UpdateExternal(ctx, req, audit); results <- err }()
	}
	close(start)
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("success=%d conflicts=%d", success, conflicts)
	}
	state, err := s.Lookup(ctx, 1, "external-race")
	if err != nil || state.Version != 2 {
		t.Fatalf("state=%#v err=%v", state, err)
	}
	if policy.Allowed(
		true,
		1,
		state.Protected,
		state.Policy,
		policy.Principal{TenantID: 1, Kind: policy.ExternalUser, ID: "user", Namespace: "domain"},
		time.Now(),
	) {
		t.Fatal("empty external ACL granted access")
	}
}

// A source document may be imported into more than one knowledge base,
// while duplicate bindings within one knowledge base are rejected.
func TestExternalBindingScopesDuplicateToKnowledgeBase(t *testing.T) {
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
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id) " +
			"VALUES ('ext-kb-one',1,'kb-one'),('ext-kb-two',1,'kb-two'),('ext-kb-duplicate',1,'kb-one')",
	).Error; err != nil {
		t.Fatal(err)
	}
	s := New(db)
	ctx := context.Background()
	audit := func(*gorm.DB, ExternalChange) error { return nil }
	req := ExternalUpdate{
		TenantID:           1,
		KnowledgeBaseID:    "kb-one",
		KnowledgeID:        "ext-kb-one",
		SourceID:           "same-source",
		ExternalDocumentID: "same-remote",
		IdentityNamespace:  "domain",
		Actor:              "connector",
		Status:             policy.Pending,
	}
	if _, err = s.UpdateExternal(ctx, req, audit); err != nil {
		t.Fatal(err)
	}
	req.KnowledgeBaseID, req.KnowledgeID = "kb-two", "ext-kb-two"
	if _, err = s.UpdateExternal(ctx, req, audit); err != nil {
		t.Fatalf("separate KB: %v", err)
	}
	req.KnowledgeBaseID, req.KnowledgeID = "kb-one", "ext-kb-duplicate"
	if _, err = s.UpdateExternal(ctx, req, audit); err == nil {
		t.Fatal("duplicate in same KB accepted")
	}
	state, err := s.Lookup(ctx, 1, "ext-kb-duplicate")
	if err != nil || state.Protected || state.Policy != nil {
		t.Fatalf("failed duplicate left policy: %#v %v", state, err)
	}
}
