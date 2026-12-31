package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// countingFileService is a minimal FileService stub for cloneChunkImageInfo tests.
// copyOwnedObject copies by GetFile-then-SaveBytes (so extracted images land in
// the servable exports/ namespace), so this stub streams the source path back as
// the file bytes from GetFile and reconstructs a deterministic exports-style
// destination path in SaveBytes, making dedup and rewrite behaviour verifiable.
type countingFileService struct {
	copyCalls   int
	copiedFrom  []string
	failOnURL   string // when non-empty, GetFile returns an error for this srcPath
	deleteCalls int
}

func (c *countingFileService) CheckConnectivity(ctx context.Context) error { return nil }

func (c *countingFileService) SaveFile(ctx context.Context, file *multipart.FileHeader, tenantID uint64, knowledgeID string) (string, error) {
	return "", nil
}

// SaveBytes records each copy and returns a deterministic exports-namespace path
// derived from the streamed source bytes (which GetFile set to the source path).
func (c *countingFileService) SaveBytes(ctx context.Context, data []byte, tenantID uint64, fileName string, temp bool) (string, error) {
	src := string(data)
	c.copyCalls++
	c.copiedFrom = append(c.copiedFrom, src)
	return fmt.Sprintf("local://%d/exports/copy-of-%s", tenantID, src), nil
}

// GetFile streams the requested path back as the file content so SaveBytes can
// build a deterministic destination. failOnURL simulates an unreadable source.
func (c *countingFileService) GetFile(ctx context.Context, filePath string) (io.ReadCloser, error) {
	if c.failOnURL != "" && filePath == c.failOnURL {
		return nil, fmt.Errorf("simulated read failure for %s", filePath)
	}
	return io.NopCloser(strings.NewReader(filePath)), nil
}

func (c *countingFileService) GetFileURL(ctx context.Context, filePath string) (string, error) {
	return filePath, nil
}

func (c *countingFileService) DeleteFile(ctx context.Context, filePath string) error {
	c.deleteCalls++
	return nil
}

func (c *countingFileService) CopyFile(ctx context.Context, srcPath string, tenantID uint64, knowledgeID string) (string, error) {
	return "", fmt.Errorf("CopyFile must not be used for embedded image copies")
}

func mustImageInfoJSON(t *testing.T, imgs []types.ImageInfo) string {
	t.Helper()
	b, err := json.Marshal(imgs)
	if err != nil {
		t.Fatalf("marshal image_info: %v", err)
	}
	return string(b)
}

func TestCloneChunkImageInfo_Empty(t *testing.T) {
	svc := &countingFileService{}
	out, copied, err := cloneChunkImageInfo(context.Background(), nil, svc, "", 1, "kb-1", map[string]string{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "" || copied != nil {
		t.Fatalf("expected empty result, got out=%q copied=%v", out, copied)
	}
	if svc.copyCalls != 0 {
		t.Fatalf("expected 0 copies, got %d", svc.copyCalls)
	}
}

func TestCloneChunkImageInfo_RewritesURLAndMatchedOriginal(t *testing.T) {
	svc := &countingFileService{}
	src := mustImageInfoJSON(t, []types.ImageInfo{
		{URL: "local://1/k0/a.png", OriginalURL: "local://1/k0/a.png", Caption: "cap"},
	})
	out, copied, err := cloneChunkImageInfo(context.Background(), nil, svc, src, 7, "k-dst", map[string]string{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if svc.copyCalls != 1 || len(copied) != 1 {
		t.Fatalf("expected exactly 1 copy, got calls=%d copied=%v", svc.copyCalls, copied)
	}
	var got []types.ImageInfo
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal out: %v", err)
	}
	want := "local://7/exports/copy-of-local://1/k0/a.png"
	if got[0].URL != want {
		t.Errorf("URL not rewritten: got %q want %q", got[0].URL, want)
	}
	// OriginalURL equalled URL -> must also be rewritten to the new object.
	if got[0].OriginalURL != want {
		t.Errorf("matched OriginalURL not rewritten: got %q want %q", got[0].OriginalURL, want)
	}
	if got[0].Caption != "cap" {
		t.Errorf("Caption mutated: got %q", got[0].Caption)
	}
}

// TestRewriteContentImageURLs_ParentTextChunk covers the core scenario: an
// image lives in an independent child chunk (so its image_info yields the
// old->new URL mapping in urlCache), while the PARENT text chunk carries the
// ![](url) reference with an empty image_info. The parent's content must still
// be rewritten from the shared urlCache.
func TestRewriteContentImageURLs_ParentTextChunk(t *testing.T) {
	svc := &countingFileService{}
	// Child image chunk populates urlCache via its image_info.
	childImageInfo := mustImageInfoJSON(t, []types.ImageInfo{
		{URL: "local://1/k0/a.png", OriginalURL: "local://1/k0/a.png"},
	})
	urlCache := map[string]string{}
	_, _, err := cloneChunkImageInfo(
		context.Background(), nil, svc, childImageInfo, 7, "k-dst", urlCache, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Parent text chunk has NO image_info but embeds the markdown reference.
	parentContent := "See ![diagram](local://1/k0/a.png) here."
	got := newContentImageReplacer(urlCache).Replace(parentContent)
	want := "See ![diagram](local://7/exports/copy-of-local://1/k0/a.png) here."
	if got != want {
		t.Errorf("parent content image URL not rewritten:\n got %q\nwant %q", got, want)
	}
}

// TestRewriteContentImageURLs_NoMappingIsNoop ensures content without any known
// old URL is returned unchanged, and an empty cache is a no-op.
func TestRewriteContentImageURLs_NoMappingIsNoop(t *testing.T) {
	content := "See ![diagram](local://1/k0/a.png) here."
	if got := newContentImageReplacer(nil).Replace(content); got != content {
		t.Errorf("empty cache must be no-op, got %q", got)
	}
	cache := map[string]string{"local://1/k0/other.png": "local://7/k-dst/copy.png"}
	if got := newContentImageReplacer(cache).Replace(content); got != content {
		t.Errorf("unrelated mapping must be no-op, got %q", got)
	}
}

func TestCloneChunkImageInfo_PreservesUnmatchedOriginalURL(t *testing.T) {
	svc := &countingFileService{}
	src := mustImageInfoJSON(t, []types.ImageInfo{
		{URL: "local://1/k0/a.png", OriginalURL: "https://external.example.com/a.png"},
	})
	out, _, err := cloneChunkImageInfo(context.Background(), nil, svc, src, 1, "k-dst", map[string]string{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []types.ImageInfo
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal out: %v", err)
	}
	if got[0].OriginalURL != "https://external.example.com/a.png" {
		t.Errorf("external OriginalURL must be preserved, got %q", got[0].OriginalURL)
	}
}

func TestCloneChunkImageInfo_DedupsIdenticalURLs(t *testing.T) {
	svc := &countingFileService{}
	src := mustImageInfoJSON(t, []types.ImageInfo{
		{URL: "local://1/k0/same.png"},
		{URL: "local://1/k0/same.png"},
		{URL: "local://1/k0/other.png"},
	})
	_, copied, err := cloneChunkImageInfo(context.Background(), nil, svc, src, 1, "k-dst", map[string]string{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if svc.copyCalls != 2 {
		t.Fatalf("expected 2 unique copies (dedup), got %d", svc.copyCalls)
	}
	if len(copied) != 2 {
		t.Fatalf("expected 2 copied URLs, got %v", copied)
	}
}

func TestCloneChunkImageInfo_DedupsAcrossCallsViaSharedCache(t *testing.T) {
	svc := &countingFileService{}
	cache := map[string]string{}
	src := mustImageInfoJSON(t, []types.ImageInfo{{URL: "local://1/k0/shared.png"}})
	if _, _, err := cloneChunkImageInfo(context.Background(), nil, svc, src, 1, "k-dst", cache, nil); err != nil {
		t.Fatalf("first call error: %v", err)
	}
	if _, copied, err := cloneChunkImageInfo(
		context.Background(), nil, svc, src, 1, "k-dst", cache, nil,
	); err != nil {
		t.Fatalf("second call error: %v", err)
	} else if len(copied) != 0 {
		t.Fatalf("second call should reuse cache (0 new copies), got %v", copied)
	}
	if svc.copyCalls != 1 {
		t.Fatalf("expected 1 copy total across calls, got %d", svc.copyCalls)
	}
}

func TestCloneChunkImageInfo_ParseFailureAbortsClone(t *testing.T) {
	svc := &countingFileService{}
	_, _, err := cloneChunkImageInfo(
		context.Background(), nil, svc, "{not valid json", 1, "k-dst", map[string]string{}, nil,
	)
	if err == nil {
		t.Fatal("expected error on invalid image_info JSON, got nil")
	}
	if svc.copyCalls != 0 {
		t.Fatalf("expected no copies on parse failure, got %d", svc.copyCalls)
	}
}

func TestCloneChunkImageInfo_CopyFailureReturnsPartialForCleanup(t *testing.T) {
	svc := &countingFileService{failOnURL: "local://1/k0/bad.png"}
	src := mustImageInfoJSON(t, []types.ImageInfo{
		{URL: "local://1/k0/good.png"},
		{URL: "local://1/k0/bad.png"},
	})
	_, copied, err := cloneChunkImageInfo(context.Background(), nil, svc, src, 1, "k-dst", map[string]string{}, nil)
	if err == nil {
		t.Fatal("expected error when an image copy fails")
	}
	// The already-copied "good.png" must be returned so the caller can clean it up.
	if len(copied) != 1 {
		t.Fatalf("expected 1 already-copied URL for rollback, got %v", copied)
	}
}

func TestCloneChunkImageInfo_SkipsEmptyURL(t *testing.T) {
	svc := &countingFileService{}
	src := mustImageInfoJSON(t, []types.ImageInfo{{URL: "", Caption: "no-image"}})
	out, copied, err := cloneChunkImageInfo(context.Background(), nil, svc, src, 1, "k-dst", map[string]string{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if svc.copyCalls != 0 || len(copied) != 0 {
		t.Fatalf("empty URL must be skipped, calls=%d copied=%v", svc.copyCalls, copied)
	}
	var got []types.ImageInfo
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal out: %v", err)
	}
	if got[0].URL != "" {
		t.Errorf("empty URL should stay empty, got %q", got[0].URL)
	}
}

func TestCloneChunkImageInfo_PreservesExternalHTTPURL(t *testing.T) {
	const extURL = "https://cdn.example.com/whitelisted-chart.png"
	svc := &countingFileService{failOnURL: extURL}
	src := mustImageInfoJSON(t, []types.ImageInfo{{URL: extURL, OriginalURL: extURL}})
	out, copied, err := cloneChunkImageInfo(context.Background(), nil, svc, src, 1, "k-dst", map[string]string{}, nil)
	if err != nil {
		t.Fatalf("external HTTP image URL must be preserved, got error: %v", err)
	}
	if svc.copyCalls != 0 || len(copied) != 0 {
		t.Fatalf("external HTTP URL must not be copied, calls=%d copied=%v", svc.copyCalls, copied)
	}
	var got []types.ImageInfo
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal out: %v", err)
	}
	if got[0].URL != extURL {
		t.Errorf("external URL mutated: got %q want %q", got[0].URL, extURL)
	}
}

type handleCopyFileService struct {
	countingFileService
	saveRef string
	deleted []string
}

func (f *handleCopyFileService) SaveBytes(_ context.Context, _ []byte, _ uint64, _ string, _ bool) (string, error) {
	f.copyCalls++
	return f.saveRef, nil
}

func (f *handleCopyFileService) DeleteFile(_ context.Context, filePath string) error {
	f.deleted = append(f.deleted, filePath)
	return nil
}

func TestCopyOwnedObjectBindsCatalogHandles(t *testing.T) {
	ref := contentRef("z")
	files := &handleCopyFileService{saveRef: ref}
	catalog := &fakeCatalog{}

	got, err := copyOwnedObject(
		context.Background(), files, files, "local://7/src.png", 7, "kn-dst",
		catalog, types.ResourceRelationExtractedImage,
	)
	if err != nil {
		t.Fatalf("copyOwnedObject: %v", err)
	}
	if got != ref {
		t.Fatalf("path = %q, want %q", got, ref)
	}
	if len(catalog.binds) != 1 {
		t.Fatalf("binds = %v, want one extracted_image claim", catalog.binds)
	}
	gotBind := catalog.binds[0]
	if gotBind.ref != ref || gotBind.ownerType != types.ResourceOwnerKnowledge ||
		gotBind.ownerID != "kn-dst" || gotBind.relation != types.ResourceRelationExtractedImage {
		t.Fatalf("bind = %+v", gotBind)
	}
}

func TestCopyOwnedObjectSkipsLegacyProviderPaths(t *testing.T) {
	files := &countingFileService{}
	catalog := &fakeCatalog{}
	got, err := copyOwnedObject(
		context.Background(), files, files, "local://7/src.png", 7, "kn-dst",
		catalog, types.ResourceRelationExtractedImage,
	)
	if err != nil {
		t.Fatalf("copyOwnedObject: %v", err)
	}
	if !strings.HasPrefix(got, "local://") {
		t.Fatalf("path = %q, want a legacy provider URL", got)
	}
	if len(catalog.binds) != 0 {
		t.Fatalf("binds = %v, want none for provider:// paths", catalog.binds)
	}
}

// A catalog hiccup must not fail the clone. Every other claim path logs and
// continues; by the time the claim runs the copy is already written, so
// aborting here would discard a correct copy and strand the object it points
// at. The object stays reachable from its own workspace either way.
func TestCopyOwnedObjectKeepsCopyWhenBindFails(t *testing.T) {
	ref := contentRef("y")
	files := &handleCopyFileService{saveRef: ref}
	catalog := &fakeCatalog{bindErr: fmt.Errorf("db down")}

	got, err := copyOwnedObject(
		context.Background(), files, files, "local://7/src.png", 7, "kn-dst",
		catalog, types.ResourceRelationSourceFile,
	)
	if err != nil {
		t.Fatalf("copyOwnedObject must be best-effort, got %v", err)
	}
	if got != ref {
		t.Fatalf("path = %q, want the copied object %q", got, ref)
	}
	if len(files.deleted) != 0 {
		t.Fatalf("deleted %v, want the copy kept", files.deleted)
	}
}
