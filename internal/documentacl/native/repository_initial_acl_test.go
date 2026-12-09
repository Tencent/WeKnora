package native_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	native "github.com/Tencent/WeKnora/internal/documentacl/native"
	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestPatchedRepositoryCreatesDocumentWithInitialACLAtomically(t *testing.T) {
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
		"CREATE SCHEMA acl_initial_hook; SET LOCAL search_path=acl_initial_hook,public",
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.AutoMigrate(&types.Knowledge{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Exec(
		"CREATE TABLE users (id " +
			"varchar(36) PRIMARY KEY); CREATE UNIQUE INDEX acl_initial_owner ON knowledges(tenant_id," +
			"id); INSERT INTO users VALUES ('creator'); CREATE TABLE local_audit (knowledge_id text NOT NULL)",
	).Error; err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"000001_document_acl.up.sql",
		"000002_document_creator.up.sql",
		"000003_external_binding.up.sql",
		"000004_retrieval_candidates.up.sql",
	} {
		data, err := os.ReadFile("../../../extensions/document-acl/migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		migration := strings.TrimSpace(string(data))
		migration = strings.TrimSpace(strings.TrimPrefix(migration, "BEGIN;"))
		migration = strings.TrimSpace(strings.TrimSuffix(migration, "COMMIT;"))
		if err := tx.Exec(migration).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "creator")
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "creator"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	audit := func(tx *gorm.DB, change store.Change) error {
		return tx.Exec("INSERT INTO local_audit VALUES (?)", change.KnowledgeID).Error
	}
	grants := []policy.Subject{{Type: policy.User, ID: "allowed"}}
	protected, err := native.PrepareInitialLocalACL(ctx, 1, "kb", grants, audit)
	if err != nil {
		t.Fatal(err)
	}
	grants[0].ID = "mutated-after-prepare"
	if _, err := native.PrepareInitialLocalACL(ctx, 1, "kb", nil, nil); err == nil {
		t.Fatal("missing audit accepted")
	}
	if _, err := native.PrepareInitialLocalACL(ctx, 1, "kb", []policy.Subject{
		{Type: policy.User, ID: "same"},
		{Type: policy.User, ID: "same"},
	}, audit); err == nil {
		t.Fatal("duplicate subjects accepted")
	}
	machine := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalAPITenant, ID: "system"})
	if _, err := native.PrepareInitialLocalACL(machine, 1, "kb", nil, audit); err == nil {
		t.Fatal("unverified creator accepted")
	}
	repo := repository.NewKnowledgeRepository(tx)
	doc := &types.Knowledge{ID: "acl-created", TenantID: 1, KnowledgeBaseID: "kb", Type: "file", Title: "created"}
	if err := repo.CreateKnowledge(protected, doc); err != nil {
		t.Fatal(err)
	}
	state, err := store.New(tx).LookupInKnowledgeBase(ctx, 1, doc.ID, "kb")
	if err != nil || !state.Protected || state.Policy == nil || state.Policy.Mode != policy.Restricted ||
		len(state.Policy.Grants) != 1 {
		t.Fatalf("initial ACL: %#v %v", state, err)
	}
	if state.Policy.Grants[0].ID != "allowed" {
		t.Fatal("prepared grants changed after validation")
	}
	wrongKB := &types.Knowledge{ID: "acl-wrong-kb", TenantID: 1, KnowledgeBaseID: "other", Type: "file", Title: "wrong"}
	if err := repo.CreateKnowledge(protected, wrongKB); err == nil {
		t.Fatal("plan accepted wrong knowledge base")
	}
	wrongTenant := &types.Knowledge{
		ID:              "acl-wrong-tenant",
		TenantID:        2,
		KnowledgeBaseID: "kb",
		Type:            "file",
		Title:           "wrong",
	}
	if err := repo.CreateKnowledge(protected, wrongTenant); err == nil {
		t.Fatal("plan accepted wrong tenant")
	}
	var wrongCount int64
	if err := tx.Table("knowledges").Where("id=?", wrongKB.ID).Count(&wrongCount).Error; err != nil || wrongCount != 0 {
		t.Fatal("wrong KB document did not roll back")
	}
	creator, err := store.New(tx).Creator(ctx, 1, doc.ID)
	if err != nil || creator != "creator" {
		t.Fatalf("creator: %q %v", creator, err)
	}
	var count int64
	if err := tx.Table("local_audit").Where("knowledge_id=?", doc.ID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("audit: %d %v", count, err)
	}
	emptyPlan, err := native.PrepareInitialLocalACL(ctx, 1, "kb", nil, audit)
	if err != nil {
		t.Fatal(err)
	}
	empty := &types.Knowledge{ID: "acl-empty", TenantID: 1, KnowledgeBaseID: "kb", Type: "file", Title: "empty"}
	if err := repo.CreateKnowledge(emptyPlan, empty); err != nil {
		t.Fatal(err)
	}
	emptyState, err := store.New(tx).LookupInKnowledgeBase(ctx, 1, empty.ID, "kb")
	if err != nil || !emptyState.Protected || emptyState.Policy == nil || emptyState.Policy.Mode != policy.Restricted ||
		len(emptyState.Policy.Grants) != 0 {
		t.Fatalf("empty ACL: %#v %v", emptyState, err)
	}
	failure, err := native.PrepareInitialLocalACL(
		ctx,
		1,
		"kb",
		nil,
		func(*gorm.DB, store.Change) error { return errors.New("audit unavailable") },
	)
	if err != nil {
		t.Fatal(err)
	}
	failed := &types.Knowledge{ID: "acl-rollback", TenantID: 1, KnowledgeBaseID: "kb", Type: "file", Title: "rollback"}
	if err := repo.CreateKnowledge(failure, failed); err == nil {
		t.Fatal("expected audit failure")
	}
	if err := tx.Table("knowledges").Where("id=?", failed.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("document did not roll back: %d %v", count, err)
	}
	if err := tx.Table("acl_document_creators").Where("knowledge_id=?", failed.ID).Count(&count).Error; err != nil ||
		count != 0 {
		t.Fatalf("creator did not roll back: %d %v", count, err)
	}
	externalAudit := func(tx *gorm.DB, change store.ExternalChange) error {
		return tx.Exec("INSERT INTO local_audit VALUES (?)", change.KnowledgeID).Error
	}
	background := context.Background()
	external, err := native.PrepareInitialExternalACL(
		background,
		1,
		"kb",
		"source",
		"external-id",
		"corp",
		"connector",
		externalAudit,
	)
	if err != nil {
		t.Fatal(err)
	}
	externalDoc := &types.Knowledge{
		ID:              "acl-external",
		TenantID:        1,
		KnowledgeBaseID: "kb",
		Type:            "file",
		Title:           "external",
		Metadata:        types.JSON(`{"datasource_id":"spoofed"}`),
	}
	if err := repo.CreateKnowledge(external, externalDoc); err != nil {
		t.Fatal(err)
	}
	externalState, err := store.New(tx).LookupInKnowledgeBase(ctx, 1, externalDoc.ID, "kb")
	if err != nil || !externalState.Protected || externalState.Policy == nil ||
		externalState.Policy.Mode != policy.External ||
		externalState.Policy.Status != policy.Pending ||
		externalState.Policy.SourceID != "source" {
		t.Fatalf("external initial ACL: %#v %v", externalState, err)
	}
	externalFailure, err := native.PrepareInitialExternalACL(
		background,
		1,
		"kb",
		"source",
		"failed-id",
		"corp",
		"connector",
		func(*gorm.DB, store.ExternalChange) error { return errors.New("audit unavailable") },
	)
	if err != nil {
		t.Fatal(err)
	}
	failedExternal := &types.Knowledge{
		ID:              "acl-external-rollback",
		TenantID:        1,
		KnowledgeBaseID: "kb",
		Type:            "file",
		Title:           "rollback",
	}
	if err := repo.CreateKnowledge(externalFailure, failedExternal); err == nil {
		t.Fatal("expected external audit failure")
	}
	if err := tx.Table("knowledges").Where("id=?", failedExternal.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("external document did not roll back: %d %v", count, err)
	}
	wrongExternal := &types.Knowledge{
		ID:              "acl-external-wrong-kb",
		TenantID:        1,
		KnowledgeBaseID: "other",
		Type:            "file",
		Title:           "wrong",
	}
	if err := repo.CreateKnowledge(external, wrongExternal); err == nil {
		t.Fatal("external plan accepted wrong knowledge base")
	}
	if _, err := native.PrepareInitialExternalACL(
		protected,
		1,
		"kb",
		"source",
		"external-id",
		"corp",
		"connector",
		externalAudit,
	); err == nil {
		t.Fatal("conflicting creation plans accepted")
	}
	t.Run("move checkpoints and local ACL are mutually exclusive", func(t *testing.T) {
		repo := repository.NewKnowledgeRepository(tx)
		acl := store.New(tx)
		for _, restrictFirst := range []bool{true, false} {
			id := "place-acl-after-move"
			if restrictFirst {
				id = "place-acl-before-move"
			}
			doc := &types.Knowledge{
				ID: id, TenantID: 1, KnowledgeBaseID: "kb",
				Type: "file", Title: id, ParseStatus: types.ParseStatusCompleted,
			}
			if err := repo.CreateKnowledge(background, doc); err != nil {
				t.Fatal(err)
			}
			before, err := repo.GetKnowledgeByID(background, 1, id)
			if err != nil {
				t.Fatal(err)
			}
			claim := *before
			claim.ParseStatus = types.ParseStatusProcessing
			claim.Metadata = types.JSON(`{"_knowledge_transfer":{"operation":"move","phase":"moving"}}`)
			if restrictFirst {
				if _, err := acl.ReplaceLocal(background, 1, id, 0, policy.Restricted, nil, "creator"); err != nil {
					t.Fatal(err)
				}
				if err := repo.UpdateKnowledgeForTransfer(background, before, &claim); err == nil {
					t.Fatal("restricted document entered a move checkpoint")
				}
				current, err := repo.GetKnowledgeByID(background, 1, id)
				if err != nil || current.KnowledgeBaseID != "kb" || current.ParseStatus != types.ParseStatusCompleted {
					t.Fatalf("rejected checkpoint changed the document: %#v %v", current, err)
				}
				continue
			}
			if err := repo.UpdateKnowledgeForTransfer(background, before, &claim); err != nil {
				t.Fatal(err)
			}
			if _, err := acl.ReplaceLocal(background, 1, id, 0, policy.Restricted, nil, "creator"); !errors.Is(
				err,
				store.ErrMoveInProgress,
			) {
				t.Fatalf("ACL update during move claim: %v", err)
			}
			moved := claim
			moved.KnowledgeBaseID = "destination"
			moved.ParseStatus = types.ParseStatusCompleted
			moved.Metadata = types.JSON(`{"_knowledge_transfer":{"operation":"move","phase":"done"}}`)
			if err := repo.UpdateKnowledgeForTransfer(background, &claim, &moved); err != nil {
				t.Fatal(err)
			}
			if _, err := acl.ReplaceLocalForKnowledgeBaseAudited(
				background,
				1,
				id,
				"kb",
				0,
				policy.Restricted,
				nil,
				"creator",
				audit,
			); !errors.Is(
				err,
				store.ErrNotFound,
			) {
				t.Fatalf("source ACL update after move: %v", err)
			}
			if version, err := acl.ReplaceLocalForKnowledgeBaseAudited(
				background,
				1,
				id,
				"destination",
				0,
				policy.Restricted,
				nil,
				"creator",
				audit,
			); version != 1 ||
				err != nil {
				t.Fatalf("destination ACL update after move: version %d, %v", version, err)
			}
		}
	})
}
