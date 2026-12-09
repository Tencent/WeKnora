package native

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type fakeContentCheck struct {
	allowed bool
	err     error
	kb, id  string
}

func (f *fakeContentCheck) Check(_ context.Context, kb, id string) (bool, error) {
	f.kb = kb
	f.id = id
	return f.allowed, f.err
}

type fakeChunkReader struct{ chunk *types.Chunk }

func (f fakeChunkReader) GetChunkByIDOnly(context.Context, string) (*types.Chunk, error) {
	return f.chunk, nil
}

func TestDocumentAndChunkMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	check := &fakeContentCheck{allowed: true}
	guard := NewDocumentGuard(
		fakeKnowledgeReader{&types.Knowledge{ID: "doc", TenantID: 1, KnowledgeBaseID: "kb"}},
		fakeChunkReader{&types.Chunk{ID: "chunk", TenantID: 1, KnowledgeBaseID: "kb", KnowledgeID: "doc"}},
		check,
	)
	router := gin.New()
	router.GET("/documents/:id", guard.Knowledge("id"), func(c *gin.Context) { c.Status(200) })
	router.GET("/chunks/:id", guard.Chunk("id"), func(c *gin.Context) { c.Status(200) })
	router.GET(
		"/scoped/:doc/chunks/:id",
		guard.ChunkUnderKnowledge("id", "doc"),
		func(c *gin.Context) { c.Status(200) },
	)
	call := func(path string) int {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code
	}
	if got := call("/documents/doc"); got != 200 || check.kb != "kb" || check.id != "doc" {
		t.Fatalf("document: %d %#v", got, check)
	}
	if got := call("/chunks/chunk"); got != 200 || check.id != "doc" {
		t.Fatalf("chunk: %d %#v", got, check)
	}
	if got := call("/scoped/other/chunks/chunk"); got != http.StatusNotFound {
		t.Fatalf("chunk under wrong document: %d", got)
	}
	guard.chunks = fakeChunkReader{&types.Chunk{ID: "chunk", TenantID: 2, KnowledgeBaseID: "other", KnowledgeID: "doc"}}
	if got := call("/chunks/chunk"); got != http.StatusNotFound {
		t.Fatalf("inconsistent chunk binding: %d", got)
	}
	guard.chunks = fakeChunkReader{&types.Chunk{ID: "chunk", TenantID: 1, KnowledgeBaseID: "kb", KnowledgeID: "doc"}}
	check.allowed = false
	if got := call("/documents/doc"); got != http.StatusForbidden {
		t.Fatalf("denied: %d", got)
	}
	check.err = errors.New("ACL storage unavailable")
	if got := call("/chunks/chunk"); got != http.StatusServiceUnavailable {
		t.Fatalf("failure: %d", got)
	}
	if got := call("/documents/other"); got != http.StatusNotFound {
		t.Fatalf("wrong document: %d", got)
	}
}

func TestContentAccessPreservesNativeOperationCapabilities(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalAPITenant, ID: "1"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceAPITenantKey)
	ctx = types.WithTenantAPIKeyScope(
		ctx,
		types.TenantAPIKeyScope{
			KeyID:            42,
			KnowledgeBaseIDs: types.StringArray{"kb"},
			Capabilities:     types.StringArray{string(types.APIKeyCapabilityIngest)},
		},
	)
	acl := &fakeACLService{}
	guard := NewContentAccess(fakeNativeAccess{allow: true}, acl, nil)
	allowed, err := guard.Check(ctx, "kb", "doc")
	if err != nil || !allowed || acl.lastRequest.Principal.Kind != policy.APIKey {
		t.Fatalf("ingest-scoped machine: %v %#v %v", allowed, acl.lastRequest, err)
	}
}

type fakeTransferACL struct {
	fakeACLService
	allowed bool
	err     error
	owner   int64
}

func (a *fakeTransferACL) UnrestrictedForTransfer(_ context.Context, owner int64, _, _ string) (bool, error) {
	a.owner = owner
	return a.allowed, a.err
}

func (a *fakeTransferACL) KnowledgeBaseUnrestrictedForTransfer(_ context.Context, owner int64, _ string) (bool, error) {
	a.owner = owner
	return a.allowed, a.err
}

func TestTransferRequiresContentAndUnrestrictedPolicy(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "user"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	acl := &fakeTransferACL{allowed: true}
	access := NewContentAccess(fakeNativeAccess{allow: true}, acl, nil)
	if ok, err := access.CheckTransfer(ctx, "kb", "doc"); err != nil || !ok || acl.owner != 9 {
		t.Fatalf("ordinary: %v %v owner %d", ok, err, acl.owner)
	}
	if ok, err := access.CheckKnowledgeBaseTransfer(ctx, "kb"); err != nil || !ok || acl.owner != 9 {
		t.Fatalf("ordinary KB: %v %v owner %d", ok, err, acl.owner)
	}
	acl.allowed = false
	if ok, err := access.CheckTransfer(ctx, "kb", "doc"); err != nil || ok {
		t.Fatalf("restricted: %v %v", ok, err)
	}
	if ok, err := access.CheckKnowledgeBaseTransfer(ctx, "kb"); err != nil || ok {
		t.Fatal("restricted KB accepted")
	}
	acl.err = errors.New("offline")
	if ok, err := access.CheckTransfer(ctx, "kb", "doc"); err == nil || ok {
		t.Fatal("failed policy lookup accepted")
	}
	access = NewContentAccess(fakeNativeAccess{allow: false}, acl, nil)
	if ok, err := access.CheckTransfer(ctx, "kb", "doc"); err != nil || ok {
		t.Fatal("native denial accepted")
	}
	access = NewContentAccess(fakeNativeAccess{allow: true}, &fakeACLService{}, nil)
	if ok, err := access.CheckTransfer(ctx, "kb", "doc"); err == nil || ok {
		t.Fatal("missing transfer policy accepted")
	}
}
