package searchutil

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestNormalizeMarkdownImageTarget(t *testing.T) {
	cases := []struct{ in, want string }{
		{"u1", "u1"},
		{" u1 ", "u1"},
		{"<u1>", "u1"},
		{"< u1 >", "u1"},
		{`u1 "title"`, "u1"},
		{`u1 'title'`, "u1"},
		{`u1 (title)`, "u1"},
		{`<u1> "title"`, "u1"},
		{` u1   "the title" `, "u1"},
		{`<u1 with space> "title"`, "u1 with space"},
		// An escaped space is part of the destination, not a title boundary.
		{`path/a\ b.png`, `path/a\ b.png`},
		// Whitespace not followed by a title delimiter is left in place.
		{"local://my file.png", "local://my file.png"},
	}
	for _, c := range cases {
		if got := NormalizeMarkdownImageTarget(c.in); got != c.want {
			t.Fatalf("NormalizeMarkdownImageTarget(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFilterImageInfoByContentURLs_TitledAndAngleBracketTargets(t *testing.T) {
	content := "![a](u1 \"arch diagram\")\n![b](<u2>)"
	raw, err := json.Marshal([]types.ImageInfo{
		{URL: "u1", Caption: "one"},
		{URL: "u2", Caption: "two"},
		{URL: "u3", Caption: "three"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := FilterImageInfoByContentURLs(content, string(raw))
	var filtered []types.ImageInfo
	if err := json.Unmarshal([]byte(got), &filtered); err != nil {
		t.Fatalf("unmarshal filtered: %v", err)
	}
	if len(filtered) != 2 || filtered[0].URL != "u1" || filtered[1].URL != "u2" {
		t.Fatalf("filtered: %+v", filtered)
	}
}

func TestPruneMarkdownImagesByImageInfo_KeepsTitledAndAngleBracketImages(t *testing.T) {
	content := "![a](u1 \"arch diagram\")\n\n![b](<u2>)\n\n![c](u3)"
	raw, err := json.Marshal([]types.ImageInfo{{URL: "u1"}, {URL: "u2"}})
	if err != nil {
		t.Fatal(err)
	}
	got := PruneMarkdownImagesByImageInfo(content, string(raw))
	if !strings.Contains(got, `![a](u1 "arch diagram")`) || !strings.Contains(got, "![b](<u2>)") {
		t.Fatalf("valid images pruned: %q", got)
	}
	if strings.Contains(got, "u3") {
		t.Fatalf("unreferenced image kept: %q", got)
	}
}

func TestPruneMarkdownImagesByImageInfo_StillPrunesWithoutInfo(t *testing.T) {
	content := "![a](u1 \"title\")"
	got := PruneMarkdownImagesByImageInfo(content, "")
	if got != "" {
		t.Fatalf("prune with no image_info: got %q", got)
	}
}

func TestEnrichContentWithImageInfo_TitledTargetUsesPlainURL(t *testing.T) {
	content := `![a](u1 "arch diagram")`
	raw, err := json.Marshal([]types.ImageInfo{{URL: "u1", Caption: "cap"}})
	if err != nil {
		t.Fatal(err)
	}
	got := EnrichContentWithImageInfo(content, string(raw))
	if !strings.Contains(got, `<image url="u1">`) ||
		!strings.Contains(got, `<image_original>![a](u1 "arch diagram")</image_original>`) ||
		!strings.Contains(got, "<image_caption>cap</image_caption>") {
		t.Fatalf("enrich: %q", got)
	}
	if n := strings.Count(got, `<image url="u1">`); n != 1 {
		t.Fatalf("image wrapped %d times, want 1: %q", n, got)
	}
}

func TestEnrichContentWithImageInfoForChat_TitledTargetEnriched(t *testing.T) {
	content := `![a](u1 "arch diagram")`
	raw, err := json.Marshal([]types.ImageInfo{{URL: "u1", Caption: "cap"}})
	if err != nil {
		t.Fatal(err)
	}
	got := EnrichContentWithImageInfoForChat(content, string(raw))
	if !strings.Contains(got, "**Image caption:** cap") {
		t.Fatalf("titled image not enriched: %q", got)
	}
}

func TestEnrichContentCaptionAndOCR_TitledTargetEnriched(t *testing.T) {
	content := `![a](<u1>)`
	raw, err := json.Marshal([]types.ImageInfo{{URL: "u1", Caption: "cap", OCRText: "ocr"}})
	if err != nil {
		t.Fatal(err)
	}
	got := EnrichContentCaptionAndOCR(content, string(raw))
	if !strings.Contains(got, "<image_caption>cap</image_caption>") ||
		!strings.Contains(got, "<image_ocr>ocr</image_ocr>") {
		t.Fatalf("angle-bracket image not enriched: %q", got)
	}
}

func TestNormalizeMarkdownImageTarget_CommonMarkWhitespace(t *testing.T) {
	cases := []struct{ in, want string }{
		// CommonMark whitespace includes line breaks: the separator between
		// destination and title may span a newline.
		{"u1\n\"title\"", "u1"},
		{"u1\r\n\"title\"", "u1"},
		{"u1 \n\t \"t\"", "u1"},
		// An angle destination may contain parentheses and whitespace.
		{"<u1(1).png>", "u1(1).png"},
		{`<local://x.png> "stage 1) ok"`, "local://x.png"},
	}
	for _, c := range cases {
		if got := NormalizeMarkdownImageTarget(c.in); got != c.want {
			t.Fatalf("NormalizeMarkdownImageTarget(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// The docparser stores images like ![图片](<local://test/x.png> "阶段 1) 图片")
// (TestResolveAndStoreMarkdownImageWithAngleDestination): the ')' inside the
// quoted title is part of the image construct, so every splice and prune
// must operate on the complete span, not stop at the first ')'.
func TestImageInfoChains_AngleDestinationTitleWithParen(t *testing.T) {
	const image = `![图片](<local://test/x.png> "阶段 1) 图片")`
	info := []types.ImageInfo{{URL: "local://test/x.png", Caption: "cap", OCRText: "ocr"}}

	t.Run("filter keeps the metadata", func(t *testing.T) {
		raw, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		got := FilterImageInfoByContentURLs("x "+image+" y", string(raw))
		var filtered []types.ImageInfo
		if err := json.Unmarshal([]byte(got), &filtered); err != nil || len(filtered) != 1 {
			t.Fatalf("filtered = %q, %v", got, err)
		}
		if len(filtered) == 1 && filtered[0].URL != "local://test/x.png" {
			t.Fatalf("filtered URL = %q", filtered[0].URL)
		}
	})

	t.Run("prune keeps the image intact", func(t *testing.T) {
		raw, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		got := PruneMarkdownImagesByImageInfo(image+"\n\n![b](u2)", string(raw))
		if got != image {
			t.Fatalf("prune = %q, want %q", got, image)
		}
	})

	t.Run("prune removes unmatched images without leaving an orphan", func(t *testing.T) {
		raw, err := json.Marshal([]types.ImageInfo{{URL: "other"}})
		if err != nil {
			t.Fatal(err)
		}
		got := PruneMarkdownImagesByImageInfo("before "+image+" after", string(raw))
		if got != "before  after" {
			t.Fatalf("prune = %q, want %q (no %q orphan)", got, "before  after", ` 图片")`)
		}
	})

	t.Run("EnrichContentWithImageInfo wraps the whole construct", func(t *testing.T) {
		raw, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		want := "<image url=\"local://test/x.png\">\n" +
			"<image_original>" + image + "</image_original>\n" +
			"<image_caption>cap</image_caption>\n" +
			"<image_ocr>ocr</image_ocr>\n" +
			"</image>"
		got := EnrichContentWithImageInfo(image, string(raw))
		if got != want {
			t.Fatalf("enrich = %q, want %q", got, want)
		}
	})

	t.Run("EnrichContentWithImageInfoForChat appends metadata after the construct", func(t *testing.T) {
		raw, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		want := image + "\n\n> **Image caption:** cap\n> \n> **Image text (OCR):** ocr"
		got := EnrichContentWithImageInfoForChat(image, string(raw))
		if got != want {
			t.Fatalf("chat enrich = %q, want %q", got, want)
		}
	})

	t.Run("EnrichContentCaptionOnly appends after the construct", func(t *testing.T) {
		raw, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		want := image + "\n<image_caption>cap</image_caption>"
		got := EnrichContentCaptionOnly(image, string(raw))
		if got != want {
			t.Fatalf("caption enrich = %q, want %q", got, want)
		}
	})

	t.Run("EnrichContentCaptionAndOCR appends after the construct", func(t *testing.T) {
		raw, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		want := image + "\n<image_caption>cap</image_caption>\n<image_ocr>ocr</image_ocr>"
		got := EnrichContentCaptionAndOCR(image, string(raw))
		if got != want {
			t.Fatalf("caption+ocr enrich = %q, want %q", got, want)
		}
	})
}

func TestImageInfoChains_TitledImageWithParen(t *testing.T) {
	const image = `![a](u1 "phase 1) done")`
	raw, err := json.Marshal([]types.ImageInfo{{URL: "u1", Caption: "cap"}})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("filter keeps the metadata", func(t *testing.T) {
		got := FilterImageInfoByContentURLs(image, string(raw))
		var filtered []types.ImageInfo
		if err := json.Unmarshal([]byte(got), &filtered); err != nil || len(filtered) != 1 || filtered[0].URL != "u1" {
			t.Fatalf("filtered = %q, %v", got, err)
		}
	})

	t.Run("prune removes unmatched images without leaving an orphan", func(t *testing.T) {
		other, err := json.Marshal([]types.ImageInfo{{URL: "u2"}})
		if err != nil {
			t.Fatal(err)
		}
		got := PruneMarkdownImagesByImageInfo("before "+image+" after", string(other))
		if got != "before  after" {
			t.Fatalf("prune = %q, want %q", got, "before  after")
		}
	})

	t.Run("EnrichContentWithImageInfoForChat keeps the full image and appends metadata", func(t *testing.T) {
		want := image + "\n\n> **Image caption:** cap"
		got := EnrichContentWithImageInfoForChat(image, string(raw))
		if got != want {
			t.Fatalf("chat enrich = %q, want %q", got, want)
		}
	})

	t.Run("EnrichContentWithImageInfo wraps the whole construct", func(t *testing.T) {
		want := "<image url=\"u1\">\n<image_original>" + image +
			"</image_original>\n<image_caption>cap</image_caption>\n</image>"
		got := EnrichContentWithImageInfo(image, string(raw))
		if got != want {
			t.Fatalf("enrich = %q, want %q", got, want)
		}
	})

	t.Run("EnrichContentCaptionOnly appends after the construct", func(t *testing.T) {
		want := image + "\n<image_caption>cap</image_caption>"
		got := EnrichContentCaptionOnly(image, string(raw))
		if got != want {
			t.Fatalf("caption enrich = %q, want %q", got, want)
		}
	})

	t.Run("EnrichContentCaptionAndOCR appends after the construct", func(t *testing.T) {
		info, err := json.Marshal([]types.ImageInfo{{URL: "u1", Caption: "cap", OCRText: "ocr"}})
		if err != nil {
			t.Fatal(err)
		}
		want := image + "\n<image_caption>cap</image_caption>\n<image_ocr>ocr</image_ocr>"
		got := EnrichContentCaptionAndOCR(image, string(info))
		if got != want {
			t.Fatalf("caption+ocr enrich = %q, want %q", got, want)
		}
	})
}

func TestImageInfoChains_NewlineSeparatedTitle(t *testing.T) {
	const image = "![a](u1\n\"title\")"
	raw, err := json.Marshal([]types.ImageInfo{{URL: "u1", Caption: "cap"}})
	if err != nil {
		t.Fatal(err)
	}

	urls := ImageURLsInContent(image)
	if len(urls) != 1 || !urls["u1"] {
		t.Fatalf("ImageURLsInContent(%q) = %v, want {u1:true} (no newline in the key)", image, urls)
	}

	if got := FilterImageInfoByContentURLs(image, string(raw)); got == "" {
		t.Fatalf("filter dropped a newline-titled image: %q", got)
	}

	if got := PruneMarkdownImagesByImageInfo(image, string(raw)); got != image {
		t.Fatalf("prune = %q, want %q", got, image)
	}
	if got := PruneMarkdownImagesByImageInfo(image, ""); got != "" {
		t.Fatalf("prune without info = %q, want empty string", got)
	}

	want := image + "\n\n> **Image caption:** cap"
	if got := EnrichContentWithImageInfoForChat(image, string(raw)); got != want {
		t.Fatalf("chat enrich = %q, want %q", got, want)
	}
}

func TestImageInfoChains_AngleDestinationWithParen(t *testing.T) {
	const image = "![a](<u1(1).png>)"
	raw, err := json.Marshal([]types.ImageInfo{{URL: "u1(1).png", Caption: "cap"}})
	if err != nil {
		t.Fatal(err)
	}

	urls := ImageURLsInContent(image)
	if len(urls) != 1 || !urls["u1(1).png"] {
		t.Fatalf("ImageURLsInContent(%q) = %v, want {u1(1).png:true}", image, urls)
	}

	if got := FilterImageInfoByContentURLs(image, string(raw)); got == "" {
		t.Fatalf("filter dropped an angle destination containing ')': %q", got)
	}

	if got := PruneMarkdownImagesByImageInfo(image, string(raw)); got != image {
		t.Fatalf("prune = %q, want %q", got, image)
	}
	if got := PruneMarkdownImagesByImageInfo(image, ""); got != "" {
		t.Fatalf("prune without info = %q, want empty string", got)
	}

	want := image + "\n\n> **Image caption:** cap"
	if got := EnrichContentWithImageInfoForChat(image, string(raw)); got != want {
		t.Fatalf("chat enrich = %q, want %q", got, want)
	}
}

func TestPruneMarkdownImagesOutsideRange_TitledImageWithParen(t *testing.T) {
	content := `![a](u1 "x) y") plain`
	// The title's ')' must not split the image: pruning with a range that
	// covers the whole content keeps it, a range covering only " plain"
	// removes the construct whole.
	whole := utf8.RuneCountInString(content)
	if got := PruneMarkdownImagesOutsideRange(content, 0, 0, whole); got != content {
		t.Fatalf("in-range prune = %q, want %q", got, content)
	}
	imageRunes := utf8.RuneCountInString(`![a](u1 "x) y")`)
	if got := PruneMarkdownImagesOutsideRange(content, 0, imageRunes, whole); got != "plain" {
		t.Fatalf("out-of-range prune = %q, want %q", got, "plain")
	}
}
