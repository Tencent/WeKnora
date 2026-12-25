package docparser

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestResolveAndStoreRelativeHTMLImages(t *testing.T) {
	png := createTestPNG(200, 150)
	result := &types.ReadResult{
		MarkdownContent: `<table><tr><td><img src="images/profile.jpg" alt="profile"/></td></tr></table>`,
		ImageRefs: []types.ImageRef{
			{
				Filename:    "profile.jpg",
				OriginalRef: "images/profile.jpg",
				MimeType:    "image/png",
				ImageData:   png,
			},
		},
	}

	svc := &captureSaveBytes{}
	r := NewImageResolver()
	out, imgs, err := r.ResolveAndStore(context.Background(), result, svc, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(imgs) != 1 {
		t.Fatalf("expected 1 stored image but got %d", len(imgs))
	}
	if len(svc.saved) != 1 {
		t.Fatalf("expected SaveBytes to be called once but got %d", len(svc.saved))
	}
	if strings.Contains(out, `src="images/profile.jpg"`) {
		t.Fatalf("expected relative html img src to be replaced, got: %s", out)
	}
	if !strings.Contains(out, `src="local://test/`) {
		t.Fatalf("expected stored file url in html img src, got: %s", out)
	}
}

// TestResolveAndStoreDedupsSameImageRefVariants ensures that when the same
// MinerU image is referenced under multiple path forms (e.g. "images/foo.png"
// and "./images/foo.png"), the bytes are uploaded to object storage only once.
func TestResolveAndStoreDedupsSameImageRefVariants(t *testing.T) {
	png := createTestPNG(200, 150)
	result := &types.ReadResult{
		MarkdownContent: strings.Join([]string{
			"![](images/foo.png)",
			`<img src="./images/foo.png"/>`,
		}, "\n"),
		ImageRefs: []types.ImageRef{
			{
				Filename:    "foo.png",
				OriginalRef: "images/foo.png",
				MimeType:    "image/png",
				ImageData:   png,
			},
			{
				Filename:    "foo.png",
				OriginalRef: "./images/foo.png",
				MimeType:    "image/png",
				ImageData:   png,
			},
		},
	}

	svc := &captureSaveBytes{}
	r := NewImageResolver()
	_, _, err := r.ResolveAndStore(context.Background(), result, svc, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(svc.saved) != 1 {
		t.Fatalf("expected SaveBytes to be called once for duplicate refs, got %d", len(svc.saved))
	}
}

// TestResolveAndStoreManyRepeatedRefsSinglePass verifies both Markdown and
// relative HTML image passes rewrite thousands of repeated references in a
// single pass (O(L) rather than O(N*L)) while handling Unicode/spaced paths.
func TestResolveAndStoreManyRepeatedRefsSinglePass(t *testing.T) {
	const repeatCount = 4000
	png := createTestPNG(200, 150)

	var b strings.Builder
	b.Grow(repeatCount * 96)
	for i := 0; i < repeatCount; i++ {
		b.WriteString("![图](images/内部 图1.png)\n")
		b.WriteString(`<img src="images/html_图.png" alt="h"/>` + "\n")
	}

	result := &types.ReadResult{
		MarkdownContent: b.String(),
		ImageRefs: []types.ImageRef{
			{
				Filename:    "内部 图1.png",
				OriginalRef: "images/内部 图1.png",
				MimeType:    "image/png",
				ImageData:   png,
			},
			{
				Filename:    "html_图.png",
				OriginalRef: "images/html_图.png",
				MimeType:    "image/png",
				ImageData:   png,
			},
		},
	}

	svc := &captureSaveBytes{}
	out, imgs, err := NewImageResolver().ResolveAndStore(context.Background(), result, svc, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(svc.saved) != 2 {
		t.Fatalf("expected 2 unique SaveBytes calls, got %d", len(svc.saved))
	}
	if len(imgs) != 2 {
		t.Fatalf("expected 2 deduplicated StoredImages, got %d", len(imgs))
	}
	if strings.Contains(out, "images/内部 图1.png") || strings.Contains(out, "images/html_图.png") {
		t.Fatal("expected all repeated markdown and HTML refs to be replaced")
	}
	if got := strings.Count(out, "local://test/"); got != repeatCount*2 {
		t.Fatalf("expected %d replaced refs, got %d", repeatCount*2, got)
	}
}

// TestResolveAndStoreDedupsSameCanonicalRefAcrossMarkdownAndHTML ensures a
// canonical ref used in both Markdown and an HTML <img> tag produces only one
// StoredImage record (preventing duplicate multimodal OCR/VLM tasks).
func TestResolveAndStoreDedupsSameCanonicalRefAcrossMarkdownAndHTML(t *testing.T) {
	png := createTestPNG(200, 150)
	result := &types.ReadResult{
		MarkdownContent: "![fig](images/shared.png)\n" +
			`<table><tr><td><img src="images/shared.png"/></td></tr></table>`,
		ImageRefs: []types.ImageRef{
			{
				Filename:    "shared.png",
				OriginalRef: "images/shared.png",
				MimeType:    "image/png",
				ImageData:   png,
			},
		},
	}

	svc := &captureSaveBytes{}
	out, imgs, err := NewImageResolver().ResolveAndStore(context.Background(), result, svc, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(svc.saved) != 1 {
		t.Fatalf("expected 1 SaveBytes call, got %d", len(svc.saved))
	}
	if len(imgs) != 1 {
		t.Fatalf("expected 1 deduplicated StoredImage across markdown+HTML, got %d", len(imgs))
	}
	if strings.Contains(out, "images/shared.png") {
		t.Fatalf("expected both markdown and HTML refs to be replaced, got: %s", out)
	}
}
