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

func TestPostgresRepository(t *testing.T) {
	dsn := os.Getenv("WEKNORA_ACL_TEST_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_ACL_TEST_DSN is not set; run tests/integration/test_repository.sh")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	s := New(db)
	ctx := context.Background()
	if err := db.Exec(`INSERT INTO acl_external_identities (tenant_id,user_id,identity_namespace,` +
		`external_subject_type,external_subject_id,status,verified_at,expires_at) VALUES
		(1,'user-a','corp','group','current','active',now(),now()+interval '1 hour'),
		(1,'user-a','corp','group','expired','active',now(),now()-interval '1 hour'),
		(1,'user-a','corp','group','unverified','active',NULL,NULL),
		(1,'user-a','corp','group','revoked','revoked',now(),NULL),
		(2,'user-a','other','group','other-tenant','active',now(),NULL)`).Error; err != nil {
		t.Fatal(err)
	}
	identities, err := s.Identities(ctx, 1, "user-a", time.Now())
	if err != nil || len(identities) != 1 || identities[0].ID != "current" ||
		identities[0].Type != policy.ExternalGroup {
		t.Fatalf("identities: %#v, %v", identities, err)
	}
	if err := db.Exec(
		"UPDATE acl_external_identities SET status='revoked' WHERE external_subject_id='current'",
	).Error; err != nil {
		t.Fatal(err)
	}
	identities, err = s.Identities(ctx, 1, "user-a", time.Now())
	if err != nil || len(identities) != 0 {
		t.Fatalf("revocation not observed: %#v, %v", identities, err)
	}
	state, err := s.Lookup(ctx, 1, "doc-a")
	if err != nil || state.Protected || state.Policy != nil {
		t.Fatalf("initial state: %#v, %v", state, err)
	}
	if _, err := s.Lookup(ctx, 2, "doc-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross tenant: %v", err)
	}
	grants := []policy.Subject{{Type: policy.User, ID: "alice"}}
	if _, err := s.ReplaceLocal(ctx, 1, "doc-a", 0, policy.Restricted, grants, "manager"); err != nil {
		t.Fatal(err)
	}
	state, err = s.Lookup(ctx, 1, "doc-a")
	if err != nil || !state.Protected || state.Version != 1 || len(state.Policy.Grants) != 1 {
		t.Fatalf("restricted: %#v, %v", state, err)
	}
	if _, err := s.ReplaceLocal(ctx, 1, "doc-a", 0, policy.Restricted, grants, "manager"); !errors.Is(
		err,
		ErrConflict,
	) {
		t.Fatalf("stale version: %v", err)
	}
	if _, err := s.ReplaceLocal(ctx, 1, "doc-a", 1, policy.Restricted, []policy.Subject{
		{Type: policy.ExternalGroup, ID: "group"},
	}, "manager"); !errors.Is(
		err,
		ErrInvalid,
	) {
		t.Fatalf("invalid grant: %v", err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, id := range []string{"bob", "carol"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, err := s.ReplaceLocal(
				ctx,
				1,
				"doc-a",
				1,
				policy.Restricted,
				[]policy.Subject{{Type: policy.User, ID: id}},
				"manager",
			)
			results <- err
		}(id)
	}
	wg.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatalf("concurrent update: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
	}
	state, err = s.Lookup(ctx, 1, "doc-a")
	if err != nil || state.Version != 2 || len(state.Policy.Grants) != 1 || state.Policy.Grants[0].ID == "alice" {
		t.Fatalf("concurrent result: %#v, %v", state, err)
	}
	previous := state.Policy.Grants[0].ID
	// Force the second grant insertion to fail and prove that the preceding
	// version change, deletion and first insert are all rolled back.
	if err := db.Exec(
		`CREATE FUNCTION fail_test_grant() RETURNS trigger AS $$ BEGIN IF NEW.subject_id = 'reject' ` +
			`THEN RAISE EXCEPTION 'injected failure'; END IF; RETURN NEW; END $$ LANGUAGE plpgsql; CREATE TRIGGER ` +
			`fail_test_grant BEFORE INSERT ON acl_document_grants FOR EACH ROW EXECUTE FUNCTION fail_test_grant()`,
	).Error; err != nil {
		t.Fatal(err)
	}
	_, err = s.ReplaceLocal(
		ctx,
		1,
		"doc-a",
		2,
		policy.Restricted,
		[]policy.Subject{{Type: policy.User, ID: "first"}, {Type: policy.User, ID: "reject"}},
		"manager",
	)
	if err == nil {
		t.Fatal("expected injected database failure")
	}
	state, err = s.Lookup(ctx, 1, "doc-a")
	if err != nil || state.Version != 2 || len(state.Policy.Grants) != 1 || state.Policy.Grants[0].ID != previous {
		t.Fatalf("failed update was not rolled back: %#v, %v", state, err)
	}
	if err := db.Exec(
		"DROP TRIGGER fail_test_grant ON acl_document_grants; DROP FUNCTION fail_test_grant()",
	).Error; err != nil {
		t.Fatal(err)
	}
	// Transition to inherit is deliberately not exposed until authorization,
	// audit and the complete transition are wired together.
	if _, err := s.ReplaceLocal(ctx, 1, "doc-a", 2, policy.Inherit, nil, "manager"); !errors.Is(
		err,
		ErrTransitionUnsupported,
	) {
		t.Fatalf("unsafe transition: %v", err)
	}
	if err := db.Exec(
		"UPDATE acl_document_policies SET mode = 'external' WHERE tenant_id = 1 AND knowledge_id = 'doc-a'",
	).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplaceLocal(ctx, 1, "doc-a", 2, policy.Restricted, grants, "manager"); !errors.Is(
		err,
		ErrExternalManaged,
	) {
		t.Fatalf("external policy overwritten: %v", err)
	}
	if err := db.Exec(
		"DELETE FROM acl_document_policies WHERE tenant_id = 1 AND knowledge_id = 'doc-a'",
	).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplaceLocal(ctx, 1, "doc-a", 0, policy.Restricted, grants, "manager"); !errors.Is(
		err,
		ErrPolicyMissing,
	) {
		t.Fatalf("missing protected policy: %v", err)
	}
}
