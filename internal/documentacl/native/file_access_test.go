package native

import (
	"context"
	"errors"
	"testing"

	aclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
)

type fakeFileOrigins struct {
	result store.RecordedOrigins
	err    error
}

func (f fakeFileOrigins) RecordedFileOrigins(context.Context, int64, string) (store.RecordedOrigins, error) {
	return f.result, f.err
}

func TestDocumentFileAccessRequiresBoundAuthorizedDocument(t *testing.T) {
	doc := &types.Knowledge{ID: "doc", TenantID: 1, KnowledgeBaseID: "kb"}
	check := &fakeContentCheck{allowed: true}
	origins := fakeFileOrigins{
		result: store.RecordedOrigins{Documents: []store.FileDocument{{ID: "doc", KnowledgeBaseID: "kb"}}},
	}
	a := NewDocumentFileAccess(fakeKnowledgeReader{doc}, origins, check)
	ctx := context.Background()
	if ok, err := a.Check(ctx, "doc", "resource://handle"); err != nil || !ok {
		t.Fatalf("allowed: %v %v", ok, err)
	}
	check.allowed = false
	if ok, err := a.Check(ctx, "doc", "resource://handle"); err != nil || ok {
		t.Fatal("unauthorized document accepted")
	}
	check.allowed = true
	origins.result.Unresolved = true
	a.origins = origins
	if ok, err := a.Check(ctx, "doc", "resource://handle"); err != nil || ok {
		t.Fatal("unresolved origin accepted")
	}
	origins.result.Unresolved = false
	origins.result.Documents[0].ID = "other"
	a.origins = origins
	if ok, err := a.Check(ctx, "doc", "resource://handle"); err != nil || ok {
		t.Fatal("unbound file accepted")
	}
	origins.err = errors.New("offline")
	a.origins = origins
	if ok, err := a.Check(ctx, "doc", "resource://handle"); err == nil || ok {
		t.Fatal("origin lookup failure accepted")
	}
}

type sequenceFileCheck struct{ calls int }

func (s *sequenceFileCheck) Check(context.Context, string, string) (bool, error) {
	s.calls++
	return s.calls == 1, nil
}

func TestDocumentFileRechecksAfterOriginLookup(t *testing.T) {
	check := &sequenceFileCheck{}
	a := NewDocumentFileAccess(
		fakeKnowledgeReader{&types.Knowledge{ID: "doc", TenantID: 1, KnowledgeBaseID: "kb"}},
		fakeFileOrigins{
			result: store.RecordedOrigins{Documents: []store.FileDocument{{ID: "doc", KnowledgeBaseID: "kb"}}},
		},
		check,
	)
	if allowed, err := a.Check(context.Background(), "doc", "resource://handle"); err != nil || allowed ||
		check.calls != 2 {
		t.Fatalf("revocation: allowed=%v calls=%d error=%v", allowed, check.calls, err)
	}
}

type embedTestFileOrigins struct{ fakeFileOrigins }

func (embedTestFileOrigins) LegacyFilesUnrestricted(context.Context, int64) (bool, error) {
	return false, nil
}

type embedTestACL struct{ ACLAccess }

func (embedTestACL) CheckAccess(context.Context, aclservice.Request) (bool, error) {
	return false, errors.New("embed access must check for inheritance")
}

func (embedTestACL) UnrestrictedForTransfer(_ context.Context, tenant int64, kb, doc string) (bool, error) {
	return tenant == 7 && kb == "kb" && doc == "ordinary", nil
}

func TestEmbedFileChecksItsOwnDocumentACL(t *testing.T) {
	origins := embedTestFileOrigins{fakeFileOrigins{result: store.RecordedOrigins{
		Documents: []store.FileDocument{{ID: "ordinary", KnowledgeBaseID: "kb"}},
	}}}
	guard := NewDocumentFileAccess(nil, origins, &ContentAccess{acl: embedTestACL{}})
	ctx := t.Context()
	const path = "local://7/documents/original"
	if allowed, err := guard.CheckInheritedFile(ctx, 7, path); err != nil || !allowed {
		t.Fatalf("ordinary origin: allowed=%v err=%v", allowed, err)
	}
	origins.result.Documents = append(
		origins.result.Documents,
		store.FileDocument{ID: "restricted", KnowledgeBaseID: "kb"},
	)
	guard.origins = origins
	if allowed, err := guard.CheckInheritedFile(ctx, 7, path); err != nil || allowed {
		t.Fatalf("restricted origin: allowed=%v err=%v", allowed, err)
	}
	guard.origins = embedTestFileOrigins{}
	if allowed, err := guard.CheckInheritedFile(ctx, 7, path); err != nil || allowed {
		t.Fatalf("unresolved origin: allowed=%v err=%v", allowed, err)
	}
}
