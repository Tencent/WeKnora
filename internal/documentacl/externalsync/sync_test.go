package externalsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestTrustedSyncLifecycle(t *testing.T) {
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
		"INSERT INTO knowledges (id,tenant_id,knowledge_base_id) VALUES ('sync-doc',1,'sync-kb')",
	).Error; err != nil {
		t.Fatal(err)
	}
	repository := store.New(db)
	ctx := context.Background()
	audit := func(*gorm.DB, store.ExternalChange) error { return nil }
	initial := store.ExternalUpdate{
		TenantID:           1,
		KnowledgeBaseID:    "sync-kb",
		KnowledgeID:        "sync-doc",
		SourceID:           "trusted-source",
		ExternalDocumentID: "remote",
		IdentityNamespace:  "corp",
		Actor:              "connector",
		Status:             policy.Pending,
	}
	if _, err := repository.UpdateExternal(ctx, initial, audit); err != nil {
		t.Fatal(err)
	}
	request := Request{TenantID: 1, KnowledgeBaseID: "sync-kb", KnowledgeID: "sync-doc", Actor: "connector"}
	expires := time.Now().Add(time.Hour)
	manifestPath := filepath.Join(t.TempDir(), "acl.json")
	writeManifest := func(revision, subjects string) {
		t.Helper()
		data := `[{"tenant_id":1,"knowledge_base_id":"sync-kb","source_id":"trusted-source",` +
			`"external_document_id":"remote","identity_namespace":"corp","source_revision":"` +
			revision + `","expires_at":"` + expires.Format(time.RFC3339) + `","subjects":` + subjects + `}]`
		if err := os.WriteFile(manifestPath, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeManifest("r1", `[{"type":"external_user","id":"user"},{"type":"external_group","id":"group"}]`)
	reference := ReferenceProvider(manifestPath)
	provider := ProviderFunc(func(ctx context.Context, target store.ExternalTarget) (Result, error) {
		if target.SourceID != "trusted-source" || target.ExternalDocumentID != "remote" ||
			target.IdentityNamespace != "corp" {
			t.Fatalf("wrong trusted target: %#v", target)
		}
		state, err := repository.LookupInKnowledgeBase(ctx, 1, "sync-doc", "sync-kb")
		if err != nil || state.Policy.Status != policy.Pending || len(state.Policy.Grants) != 0 {
			t.Fatalf("fetch must see pending: %#v %v", state, err)
		}
		return reference(ctx, target)
	})
	syncer := New(repository, provider, audit)
	if err := syncer.Sync(ctx, request); err != nil {
		t.Fatal(err)
	}
	state, err := repository.Lookup(ctx, 1, "sync-doc")
	if err != nil || state.Policy.Status != policy.Active || len(state.Policy.Grants) != 2 {
		t.Fatalf("active: %#v %v", state, err)
	}
	failing := New(repository, ProviderFunc(func(context.Context, store.ExternalTarget) (Result, error) {
		return Result{}, errors.New("source unavailable")
	}), audit)
	if err := failing.Sync(ctx, request); err == nil {
		t.Fatal("source failure lost")
	}
	state, err = repository.Lookup(ctx, 1, "sync-doc")
	if err != nil || state.Policy.Status != policy.Status("error") || len(state.Policy.Grants) != 0 {
		t.Fatalf("failed sync: %#v %v", state, err)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cancelled := New(repository, ProviderFunc(func(context.Context, store.ExternalTarget) (Result, error) {
		cancel()
		return Result{}, context.Canceled
	}), audit)
	if err := cancelled.Sync(cancelCtx, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	state, err = repository.Lookup(ctx, 1, "sync-doc")
	if err != nil || state.Policy.Status != policy.Status("error") {
		t.Fatalf("cancelled sync did not record failure: %#v %v", state, err)
	}
	stale := New(repository, ProviderFunc(func(ctx context.Context, _ store.ExternalTarget) (Result, error) {
		if err := syncer.Sync(ctx, request); err != nil {
			t.Fatal(err)
		}
		return Result{Revision: "stale", ExpiresAt: expires}, nil
	}), audit)
	if err := stale.Sync(ctx, request); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale job overwrote newer result: %v", err)
	}
	state, err = repository.Lookup(ctx, 1, "sync-doc")
	if err != nil || state.Policy.SourceRevision != "r1" || len(state.Policy.Grants) != 2 {
		t.Fatalf("newer result lost: %#v %v", state, err)
	}
	writeManifest("r2", "[]")
	if err := syncer.Sync(ctx, request); err != nil {
		t.Fatal(err)
	}
	state, err = repository.Lookup(ctx, 1, "sync-doc")
	if err != nil || state.Policy.Status != policy.Active || state.Policy.SourceRevision != "r2" ||
		len(state.Policy.Grants) != 0 {
		t.Fatalf("empty ACL must replace previous grants: %#v %v", state, err)
	}
}
