package externalsync

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
)

func TestReferenceProviderUsesExactBindingAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reference.json")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entry := `{"tenant_id":1,"knowledge_base_id":"kb","source_id":"ref","external_document_id":"doc",` +
		`"identity_namespace":"corp","source_revision":"v1","expires_at":"2099-01-01T00:00:00Z",` +
		`"subjects":[{"type":"external_user","id":"alice"},{"type":"external_group","id":"engineering"}]}`
	write("[" + entry + "]")
	provider := ReferenceProvider(path)
	ctx := context.Background()
	target := store.ExternalTarget{
		TenantID:           1,
		KnowledgeBaseID:    "kb",
		SourceID:           "ref",
		ExternalDocumentID: "doc",
		IdentityNamespace:  "corp",
	}
	got, err := provider(ctx, target)
	if err != nil || got.Revision != "v1" || got.ExpiresAt.IsZero() || len(got.Subjects) != 2 ||
		got.Subjects[0] != (policy.Subject{Type: policy.ExternalUser, ID: "alice", Namespace: "corp"}) ||
		got.Subjects[1] != (policy.Subject{Type: policy.ExternalGroup, ID: "engineering", Namespace: "corp"}) {
		t.Fatalf("initial ACL = %#v, %v", got, err)
	}

	for _, wrong := range []store.ExternalTarget{
		{TenantID: 2, KnowledgeBaseID: "kb", SourceID: "ref", ExternalDocumentID: "doc", IdentityNamespace: "corp"},
		{TenantID: 1, KnowledgeBaseID: "other", SourceID: "ref", ExternalDocumentID: "doc", IdentityNamespace: "corp"},
		{TenantID: 1, KnowledgeBaseID: "kb", SourceID: "other", ExternalDocumentID: "doc", IdentityNamespace: "corp"},
		{TenantID: 1, KnowledgeBaseID: "kb", SourceID: "ref", ExternalDocumentID: "other", IdentityNamespace: "corp"},
		{TenantID: 1, KnowledgeBaseID: "kb", SourceID: "ref", ExternalDocumentID: "doc", IdentityNamespace: "other"},
	} {
		if _, err := provider(ctx, wrong); err == nil {
			t.Fatalf("unexpected ACL for %#v", wrong)
		}
	}

	write(
		`[{"tenant_id":1,"knowledge_base_id":"kb","source_id":"ref","external_document_id":"doc",` +
			`"identity_namespace":"corp","source_revision":"v2","expires_at":"2099-01-01T00:00:00Z","subjects":[]}]`,
	)
	got, err = provider(ctx, target)
	if err != nil || got.Revision != "v2" || len(got.Subjects) != 0 {
		t.Fatalf("updated empty ACL = %#v, %v", got, err)
	}
	for _, invalid := range []string{
		"[" + entry + "," + entry + "]",
		"[" + entry + "]{}",
		"[" + strings.Replace(entry, "2099", "2000", 1) + "]",
		"[" + strings.Replace(entry, "external_user", "user", 1) + "]",
		"[",
		"[]",
	} {
		write(invalid)
		if _, err := provider(ctx, target); err == nil {
			t.Fatalf("accepted invalid manifest %s", invalid)
		}
	}
}
