package searchutil

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/sourceloc"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// NormalizeMarkdownImageTarget maps the raw parenthesized target of a
// Markdown image (the [markdownImageSpan target range]) to the URL key that
// image_info entries are indexed by: surrounding whitespace trimmed, an
// optional `<...>` destination unwrapped, and an optional trailing
// `"title"` / 'title' / (title) cut.
//
// CommonMark also allows a whitespace-separated title (`![alt](url
// "title")`) and an angle-bracket destination (`![alt](<url>)`), while
// image_info stores the plain URL. A raw target used directly as a lookup
// key matches neither form, so a perfectly valid image silently drops out
// of filtering, pruning and enrichment. Every site that indexes image_info
// by a raw target must go through here first.
func NormalizeMarkdownImageTarget(target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if strings.HasPrefix(target, "<") {
		// Angle-bracket destination: everything up to the first unescaped `>`
		// is the destination — including whitespace, which is why this must
		// be resolved before the bare-destination title cut — and an
		// optional title follows after it.
		if end := indexUnescaped(target, '>'); end >= 0 {
			return strings.TrimSpace(target[1:end])
		}
		// No closing bracket: not an angle destination after all; fall
		// through to the bare-destination rules with the capture as-is.
	}
	if i := cutMarkdownImageTitle(target); i >= 0 {
		target = strings.TrimSpace(target[:i])
	}
	return target
}

// indexUnescaped returns the index of the first unescaped b in s, or -1.
func indexUnescaped(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++ // escaped byte: part of the destination, never the terminator
			continue
		}
		if s[i] == b {
			return i
		}
	}
	return -1
}

// cutMarkdownImageTitle reports the byte offset at which a link title starts
// in a raw target, or -1 when there is none. CommonMark opens the title
// with a double quote, a single quote or a parenthesis and separates it from
// the destination by whitespace (space, tab, newline or carriage return —
// the separator may span a line break); a bare destination cannot contain
// unescaped whitespace, so the first non-escaped whitespace run followed by
// one of those delimiters is the boundary. A whitespace run not followed by
// a title delimiter is left alone: the target is then treated as the
// destination itself, exactly as before this normalization existed.
func cutMarkdownImageTitle(target string) int {
	for i := 0; i < len(target); i++ {
		if target[i] == '\\' && i+1 < len(target) {
			i++ // escaped byte: part of the destination, never a boundary
			continue
		}
		if !isMarkdownImageSpace(target[i]) {
			continue
		}
		rest := strings.TrimLeft(target[i:], " \t\n\r")
		if rest != "" && (rest[0] == '"' || rest[0] == '\'' || rest[0] == '(') {
			return i
		}
		return -1
	}
	return -1
}

// HTMLImageSrcRegex matches an HTML <img> tag with a quoted src attribute.
// Documents that rely on surrounding markup for layout embed their screenshots
// this way, so image-derived text has to be matched back to these tags as well
// as to Markdown image links.
//
// Submatches: 1 = attributes before src, 2 = the src value, 3 = attributes
// after. Callers index the value through HTMLImageSrcURLGroup rather than
// assuming a position.
//
// src must be preceded by whitespace so that data-src and other hyphenated
// attribute names are not mistaken for it — matching those would capture a
// lazy-loading placeholder and leave the real src unvisited. An unquoted src
// and a srcset-only tag are deliberately out of scope; both are rare in
// authored documents and matching them reliably needs an HTML parser.
//
// Both this package and the document parser share this one definition. Two
// copies would be free to drift, and an image the parser stores but the
// enricher cannot match back is exactly the kind of gap this exists to close.
var HTMLImageSrcRegex = regexp.MustCompile(`(?i)<img\b([^>]*?)\ssrc\s*=\s*['"]([^'"]+)['"]([^>]*)>`)

// HTMLImageSrcURLGroup is the submatch index of the src value in
// HTMLImageSrcRegex.
const HTMLImageSrcURLGroup = 2

// CollectImageInfoByChunkIDs collects merged image_info JSON for each given
// chunk ID by querying child chunks (image_ocr / image_caption). It supports
// two-level resolution:
//   - If chunkIDs are text chunks, their direct children are image chunks → one query.
//   - If chunkIDs are parent_text chunks, their children are text chunks
//     whose children are image chunks → two queries.
//
// Disabled children are skipped at both levels. Removing an image from a chunk
// disables its image_ocr / image_caption children (syncEditedChunkImages), and
// disabling a text chunk disables them too; honoring that flag here is what
// keeps a deleted image out of retrieval, summaries and model context.
//
// Returns a map of input chunkID → merged image_info JSON string.
func CollectImageInfoByChunkIDs(
	ctx context.Context,
	chunkRepo interfaces.ChunkRepository,
	tenantID uint64,
	chunkIDs []string,
) map[string]string {
	return collectImageInfoByChunkIDs(chunkIDs, func(parentIDs []string) ([]*types.Chunk, error) {
		return chunkRepo.ListChunksByParentIDs(ctx, tenantID, parentIDs)
	})
}

// CollectImageInfoByChunkIDsOnly is the shared-KB variant of
// CollectImageInfoByChunkIDs: the chunk IDs can belong to an org-shared KB
// owned by another workspace, so the child lookup must not filter by the
// caller's tenant (#3342).
func CollectImageInfoByChunkIDsOnly(
	ctx context.Context,
	chunkRepo interfaces.ChunkRepository,
	chunkIDs []string,
) map[string]string {
	return collectImageInfoByChunkIDs(chunkIDs, func(parentIDs []string) ([]*types.Chunk, error) {
		return chunkRepo.ListChunksByParentIDsOnly(ctx, parentIDs)
	})
}

func collectImageInfoByChunkIDs(
	chunkIDs []string,
	listChildren func(parentIDs []string) ([]*types.Chunk, error),
) map[string]string {
	info, _ := collectChildEvidence(chunkIDs, listChildren)
	return info
}

// collectChildEvidence reads the image children of chunkIDs once and returns
// their merged image_info JSON and, per chunk, the recognized text of each
// scanned PDF page (1-based page → quote) taken from children that carry a
// page locator. OCR text wins over a caption for the same page.
func collectChildEvidence(
	chunkIDs []string,
	listChildren func(parentIDs []string) ([]*types.Chunk, error),
) (map[string]string, map[string]map[int]string) {
	if len(chunkIDs) == 0 {
		return nil, nil
	}

	children, err := listChildren(chunkIDs)
	if err != nil || len(children) == 0 {
		return nil, nil
	}

	pageQuotes := make(map[string]map[int]string)
	addPageQuote := func(targetID string, child *types.Chunk) {
		quote := sourceloc.CleanQuote(child.Content)
		if quote == "" {
			return
		}
		for _, loc := range child.SourceLocators {
			if loc.Type != types.SourceLocatorPDF || loc.Page <= 0 {
				continue
			}
			pages, ok := pageQuotes[targetID]
			if !ok {
				pages = make(map[int]string)
				pageQuotes[targetID] = pages
			}
			if _, taken := pages[loc.Page]; !taken || child.ChunkType == types.ChunkTypeImageOCR {
				pages[loc.Page] = quote
			}
		}
	}

	type imageAgg struct {
		byURL map[string]types.ImageInfo
	}
	aggMap := make(map[string]*imageAgg)

	addInfo := func(targetID string, child *types.Chunk) {
		if child.ImageInfo == "" {
			return
		}
		var infos []types.ImageInfo
		if err := json.Unmarshal([]byte(child.ImageInfo), &infos); err != nil || len(infos) == 0 {
			return
		}
		agg, ok := aggMap[targetID]
		if !ok {
			agg = &imageAgg{byURL: make(map[string]types.ImageInfo)}
			aggMap[targetID] = agg
		}
		for _, info := range infos {
			key := info.URL
			if key == "" {
				key = info.OriginalURL
			}
			if key == "" {
				continue
			}
			existing, exists := agg.byURL[key]
			if !exists {
				agg.byURL[key] = info
			} else {
				if info.OCRText != "" {
					existing.OCRText = info.OCRText
				}
				if info.Caption != "" {
					existing.Caption = info.Caption
				}
				agg.byURL[key] = existing
			}
		}
	}

	var textChildIDs []string
	textToParent := make(map[string]string)

	for _, child := range children {
		if !child.IsEnabled {
			continue
		}
		switch child.ChunkType {
		case types.ChunkTypeImageOCR, types.ChunkTypeImageCaption:
			addInfo(child.ParentChunkID, child)
			addPageQuote(child.ParentChunkID, child)
		case types.ChunkTypeText:
			textChildIDs = append(textChildIDs, child.ID)
			textToParent[child.ID] = child.ParentChunkID
		}
	}

	if len(textChildIDs) > 0 {
		grandChildren, err := listChildren(textChildIDs)
		if err == nil {
			for _, gc := range grandChildren {
				if !gc.IsEnabled {
					continue
				}
				if gc.ChunkType != types.ChunkTypeImageOCR && gc.ChunkType != types.ChunkTypeImageCaption {
					continue
				}
				if parentTextID, ok := textToParent[gc.ParentChunkID]; ok {
					addInfo(parentTextID, gc)
					addPageQuote(parentTextID, gc)
				}
			}
		}
	}

	out := make(map[string]string, len(aggMap))
	for id, agg := range aggMap {
		if len(agg.byURL) == 0 {
			continue
		}
		merged := make([]types.ImageInfo, 0, len(agg.byURL))
		for _, info := range agg.byURL {
			merged = append(merged, info)
		}
		// Map iteration order is random; sort so the merged JSON is
		// byte-identical for the same set of images on every call.
		sort.Slice(merged, func(i, j int) bool {
			return imageInfoSortKey(merged[i]) < imageInfoSortKey(merged[j])
		})
		data, err := json.Marshal(merged)
		if err != nil {
			continue
		}
		out[id] = string(data)
	}
	return out, pageQuotes
}

// EnrichSearchResultsImageInfo fills in ImageInfo for SearchResults that have
// none by batch-querying child image chunks. The same children give scanned
// PDF pages their recognized text as locator quotes, so a citation can be
// matched to the page it came from.
func EnrichSearchResultsImageInfo(
	ctx context.Context,
	chunkRepo interfaces.ChunkRepository,
	tenantID uint64,
	results []*types.SearchResult,
) {
	enrichSearchResultsImageInfo(results, func(parentIDs []string) ([]*types.Chunk, error) {
		return chunkRepo.ListChunksByParentIDs(ctx, tenantID, parentIDs)
	})
}

// EnrichSearchResultsImageInfoOnly is the shared-KB variant of
// EnrichSearchResultsImageInfo for results that may come from an org-shared
// KB owned by another workspace. The result IDs must already be authorized
// (they come from retrieval over KBs the caller may read).
func EnrichSearchResultsImageInfoOnly(
	ctx context.Context,
	chunkRepo interfaces.ChunkRepository,
	results []*types.SearchResult,
) {
	enrichSearchResultsImageInfo(results, func(parentIDs []string) ([]*types.Chunk, error) {
		return chunkRepo.ListChunksByParentIDsOnly(ctx, parentIDs)
	})
}

func enrichSearchResultsImageInfo(
	results []*types.SearchResult,
	listChildren func(parentIDs []string) ([]*types.Chunk, error),
) {
	var chunkIDs []string
	seen := make(map[string]bool)
	for _, r := range results {
		// Results that already carry image info only need their children
		// again when they are scanned pages waiting for recognized text.
		if r.ImageInfo != "" && !scannedPagesOnly(r.SourceLocators) {
			continue
		}
		if !seen[r.ID] {
			seen[r.ID] = true
			chunkIDs = append(chunkIDs, r.ID)
		}
	}
	if len(chunkIDs) == 0 {
		return
	}

	infoMap, pageQuotes := collectChildEvidence(chunkIDs, listChildren)

	for _, r := range results {
		if merged, ok := infoMap[r.ID]; ok && r.ImageInfo == "" {
			r.ImageInfo = merged
		}
		if pages, ok := pageQuotes[r.ID]; ok {
			r.SourceLocators = withPageQuotes(r.SourceLocators, pages)
		}
	}
}

// needsPageQuotes reports whether a chunk has whole-page PDF locators without
// usable text: the pages of a scanned PDF, whose chunk text is only the page
// images.
func needsPageQuotes(locators types.SourceLocators) bool {
	for _, loc := range locators {
		if loc.Type == types.SourceLocatorPDF && loc.Page > 0 && len(loc.BBox) == 0 && weakQuote(loc.Quote) {
			return true
		}
	}
	return false
}

// scannedPagesOnly reports whether every locator is a textless whole PDF
// page, as for a scanned PDF. An embedded figure inside a text page also
// yields a textless page locator, but its chunk has boxed text locators too.
func scannedPagesOnly(locators types.SourceLocators) bool {
	if len(locators) == 0 {
		return false
	}
	for _, loc := range locators {
		if loc.Type != types.SourceLocatorPDF || loc.Page <= 0 || len(loc.BBox) != 0 || !weakQuote(loc.Quote) {
			return false
		}
	}
	return true
}

func weakQuote(quote string) bool {
	quote = strings.TrimSpace(quote)
	return quote == "" || strings.HasPrefix(quote, "![")
}

// withPageQuotes returns a copy of locators whose textless page locators carry
// the recognized text of their page.
func withPageQuotes(locators types.SourceLocators, pages map[int]string) types.SourceLocators {
	if !needsPageQuotes(locators) {
		return locators
	}
	out := make(types.SourceLocators, len(locators))
	copy(out, locators)
	for i, loc := range out {
		if loc.Type != types.SourceLocatorPDF || len(loc.BBox) != 0 || !weakQuote(loc.Quote) {
			continue
		}
		if quote, ok := pages[loc.Page]; ok {
			out[i].Quote = quote
		}
	}
	return out
}

// imageInfoSortKey is the stable identity of an image entry: URL, falling
// back to OriginalURL. Both merge sites sort by it before marshaling so the
// output array order does not depend on Go map iteration order.
func imageInfoSortKey(info types.ImageInfo) string {
	if info.URL != "" {
		return info.URL
	}
	return info.OriginalURL
}

// MergeImageInfoJSON combines per-chunk image_info JSON strings (from
// CollectImageInfoByChunkIDs) into a single JSON array, deduplicating by URL.
func MergeImageInfoJSON(perChunk map[string]string) string {
	if len(perChunk) == 0 {
		return ""
	}
	seen := make(map[string]bool)
	var all []types.ImageInfo
	for _, raw := range perChunk {
		var infos []types.ImageInfo
		if err := json.Unmarshal([]byte(raw), &infos); err != nil {
			continue
		}
		for _, info := range infos {
			key := info.URL
			if key == "" {
				key = info.OriginalURL
			}
			if key != "" && !seen[key] {
				seen[key] = true
				all = append(all, info)
			}
		}
	}
	if len(all) == 0 {
		return ""
	}
	// perChunk is a map, so append order is random; sort so the merged JSON
	// is byte-identical for the same set of images on every call.
	sort.Slice(all, func(i, j int) bool {
		return imageInfoSortKey(all[i]) < imageInfoSortKey(all[j])
	})
	data, err := json.Marshal(all)
	if err != nil {
		return ""
	}
	return string(data)
}

// ClearImageInfoTextMatchingBody removes the OCR or caption field that exactly
// matches recognized from image_info. Merge re-attaches that body onto Content
// for image_ocr / image_caption hits; chat enrichment would otherwise inject
// the same text again from ImageInfo.
func ClearImageInfoTextMatchingBody(imageInfoJSON, recognized, chunkType string) string {
	if imageInfoJSON == "" || recognized == "" {
		return imageInfoJSON
	}
	var infos []types.ImageInfo
	if err := json.Unmarshal([]byte(imageInfoJSON), &infos); err != nil || len(infos) == 0 {
		return imageInfoJSON
	}
	changed := false
	for i := range infos {
		switch chunkType {
		case string(types.ChunkTypeImageOCR):
			if infos[i].OCRText == recognized {
				infos[i].OCRText = ""
				changed = true
			}
		case string(types.ChunkTypeImageCaption):
			if infos[i].Caption == recognized {
				infos[i].Caption = ""
				changed = true
			}
		case string(types.ChunkTypeImageVector):
			// Its body is the caption, or the OCR text when there was none.
			if infos[i].Caption == recognized {
				infos[i].Caption = ""
				changed = true
			} else if infos[i].OCRText == recognized {
				infos[i].OCRText = ""
				changed = true
			}
		}
	}
	if !changed {
		return imageInfoJSON
	}
	return marshalImageInfos(infos)
}

// contentReplacement is one splice located against the original content:
// [start, end) is the matched Markdown image link, text is its replacement.
type contentReplacement struct {
	start, end int
	text       string
}

// spliceReplacements applies replacements in one right-to-left pass, so
// earlier offsets stay valid and an inserted block is never rescanned.
// That matters here because a replacement quotes the matched text itself —
// EnrichContentWithImageInfo embeds it in <image_original>, the caption
// variants keep it verbatim — so strings.Replace on the evolving string
// would hit the copy inside the first inserted block when the same image
// link repeats, nesting the second block inside the first. This is the same
// rule EnrichContentWithImageInfoForChat already follows.
func spliceReplacements(content string, replacements []contentReplacement) string {
	sort.Slice(replacements, func(i, j int) bool { return replacements[i].start > replacements[j].start })
	for _, r := range replacements {
		content = content[:r.start] + r.text + content[r.end:]
	}
	return content
}

// EnrichContentWithImageInfo embeds image info as XML tags into text content.
// Inline Markdown image links get wrapped in <image> with <image_caption> / <image_ocr>;
// images not found in content are appended as <image> blocks.
func EnrichContentWithImageInfo(content string, imageInfoJSON string) string {
	var imageInfos []types.ImageInfo
	if err := json.Unmarshal([]byte(imageInfoJSON), &imageInfos); err != nil {
		return content
	}
	if len(imageInfos) == 0 {
		return content
	}

	imageInfoMap := make(map[string]*types.ImageInfo)
	for i := range imageInfos {
		if imageInfos[i].URL != "" {
			imageInfoMap[imageInfos[i].URL] = &imageInfos[i]
		}
		if imageInfos[i].OriginalURL != "" {
			imageInfoMap[imageInfos[i].OriginalURL] = &imageInfos[i]
		}
	}

	// Images are located as complete ![...](...) spans: a title containing
	// ')' is part of the construct, and every replacement must cover the
	// whole span or the metadata lands inside the title and the Markdown
	// breaks.
	processedURLs := make(map[string]bool)
	var replacements []contentReplacement

	for _, span := range scanMarkdownImageSpans(content) {
		if span.targetStart >= span.targetEnd {
			continue // empty destination: not an image construct, leave untouched
		}
		imgURL := NormalizeMarkdownImageTarget(content[span.targetStart:span.targetEnd])
		processedURLs[imgURL] = true

		imgInfo, found := imageInfoMap[imgURL]
		var b strings.Builder
		b.WriteString(fmt.Sprintf("<image url=\"%s\">\n", imgURL))
		fmt.Fprintf(&b, "<image_original>%s</image_original>\n", content[span.imageStart:span.imageEnd])
		if found && imgInfo != nil {
			b.WriteString(BuildImageInfoXML(imgInfo))
		}
		b.WriteString("</image>")
		replacements = append(replacements, contentReplacement{
			start: span.imageStart, end: span.imageEnd, text: b.String(),
		})
	}
	content = spliceReplacements(content, replacements)

	var extras []string
	for _, imgInfo := range imageInfos {
		if processedURLs[imgInfo.URL] || processedURLs[imgInfo.OriginalURL] {
			continue
		}
		url := imgInfo.URL
		if url == "" {
			url = imgInfo.OriginalURL
		}
		if block := BuildImageInfoXMLWithURL(url, &imgInfo); block != "" {
			extras = append(extras, block)
		}
	}
	if len(extras) > 0 {
		if content != "" {
			content += "\n"
		}
		content += strings.Join(extras, "\n")
	}
	return content
}

// EnrichContentWithImageInfoForChat enriches matching Markdown images with
// caption / OCR text while keeping the image itself as Markdown. Chat context is
// deliberately answer-ready: if a model copies a relevant image from its
// context, the copied content should still render instead of leaking the
// internal <image> XML protocol into the answer.
//
// Only images with a matching image_info entry are enriched. This avoids adding
// every parent thumbnail when only a few pages were retrieved, and skips orphan
// image_info extras.
func EnrichContentWithImageInfoForChat(content string, imageInfoJSON string) string {
	var imageInfos []types.ImageInfo
	if err := json.Unmarshal([]byte(imageInfoJSON), &imageInfos); err != nil {
		return content
	}
	if len(imageInfos) == 0 {
		return content
	}

	imageInfoMap := make(map[string]*types.ImageInfo)
	for i := range imageInfos {
		if imageInfos[i].URL != "" {
			imageInfoMap[imageInfos[i].URL] = &imageInfos[i]
		}
		if imageInfos[i].OriginalURL != "" {
			imageInfoMap[imageInfos[i].OriginalURL] = &imageInfos[i]
		}
	}

	// Screenshots embedded as HTML carry their image_info the same way as
	// Markdown links: without covering both, a document that keeps its images in
	// <img> tags reaches the model as bare markup with the caption and OCR text
	// stripped out, even though the analysis ran and the entry is right here.
	//
	// Both syntaxes are located against the ORIGINAL content and spliced in one
	// right-to-left pass. Running one regex over the other's output would let a
	// metadata block that itself quotes an image reference be rescanned, cutting
	// the OCR sentence in half and injecting the same block twice.
	type injection struct {
		at   int
		text string
	}
	var injections []injection

	// Markdown images inject after the COMPLETE ![...](...) construct: a
	// title may contain ')' and unbalanced quote tracking would otherwise
	// drop the metadata inside the title. HTML attribute values may be
	// padded, so the src is trimmed; a Markdown target may carry an
	// angle-bracket destination or a trailing title, so it goes through
	// NormalizeMarkdownImageTarget — otherwise a valid CommonMark image like
	// ![alt](url "title") looks up a key no image_info entry has.
	appendFor := func(locs [][]int, urlGroup int) {
		for _, loc := range locs {
			start, end := loc[2*urlGroup], loc[2*urlGroup+1]
			if start < 0 {
				continue
			}
			imgInfo, found := imageInfoMap[strings.TrimSpace(content[start:end])]
			if !found || imgInfo == nil {
				continue
			}
			metadata := buildImageInfoMarkdownMetadata(imgInfo)
			if metadata == "" {
				continue
			}
			injections = append(injections, injection{at: loc[1], text: "\n\n" + metadata})
		}
	}
	for _, span := range scanMarkdownImageSpans(content) {
		if span.targetStart >= span.targetEnd {
			continue
		}
		imgInfo, found := imageInfoMap[NormalizeMarkdownImageTarget(content[span.targetStart:span.targetEnd])]
		if !found || imgInfo == nil {
			continue
		}
		metadata := buildImageInfoMarkdownMetadata(imgInfo)
		if metadata == "" {
			continue
		}
		injections = append(injections, injection{at: span.imageEnd, text: "\n\n" + metadata})
	}
	appendFor(HTMLImageSrcRegex.FindAllStringSubmatchIndex(content, -1), HTMLImageSrcURLGroup)

	sort.Slice(injections, func(i, j int) bool { return injections[i].at > injections[j].at })
	for _, inj := range injections {
		content = content[:inj.at] + inj.text + content[inj.at:]
	}
	return content
}

// buildImageInfoMarkdownMetadata keeps image-derived text explicit for the LLM
// without introducing a second, user-visible markup protocol. Blockquotes keep
// multiline OCR attached to its image and remain harmless if copied verbatim.
func buildImageInfoMarkdownMetadata(img *types.ImageInfo) string {
	if img == nil {
		return ""
	}

	var lines []string
	if caption := strings.TrimSpace(img.Caption); caption != "" {
		lines = append(lines, "**Image caption:** "+caption)
	}
	if ocr := strings.TrimSpace(img.OCRText); ocr != "" {
		lines = append(lines, "**Image text (OCR):** "+ocr)
	}
	if len(lines) == 0 {
		return ""
	}

	return "> " + strings.ReplaceAll(strings.Join(lines, "\n\n"), "\n", "\n> ")
}

// BuildImageInfoMarkdownWithURL formats one image as answer-ready Markdown for
// LLM-facing chat/tool context. The URL is intentionally preserved verbatim;
// resource and provider URLs are opaque handles resolved by the frontend.
func BuildImageInfoMarkdownWithURL(url string, img *types.ImageInfo) string {
	if img == nil {
		return ""
	}
	url = strings.TrimSpace(url)
	metadata := buildImageInfoMarkdownMetadata(img)
	if url == "" {
		return metadata
	}

	alt := strings.Join(strings.Fields(img.Caption), " ")
	if alt == "" {
		alt = "image"
	}
	alt = strings.NewReplacer(
		`\`, `\\`,
		`[`, `\[`,
		`]`, `\]`,
	).Replace(alt)

	image := fmt.Sprintf("![%s](%s)", alt, url)
	if metadata == "" {
		return image
	}
	return image + "\n\n" + metadata
}

// BuildImageInfoXML returns XML-tagged caption / ocr for one image.
func BuildImageInfoXML(img *types.ImageInfo) string {
	var b strings.Builder
	if img.Caption != "" {
		b.WriteString(fmt.Sprintf("<image_caption>%s</image_caption>\n", img.Caption))
	}
	if img.OCRText != "" {
		b.WriteString(fmt.Sprintf("<image_ocr>%s</image_ocr>\n", img.OCRText))
	}
	return b.String()
}

// BuildImageInfoXMLWithURL wraps image info in an <image> element carrying the URL.
func BuildImageInfoXMLWithURL(url string, img *types.ImageInfo) string {
	inner := BuildImageInfoXML(img)
	if inner == "" {
		return ""
	}
	return fmt.Sprintf("<image url=\"%s\">\n%s</image>", url, inner)
}

// EnrichContentCaptionOnly is like EnrichContentWithImageInfo but only
// includes image captions (no OCR text). Original content (including Markdown
// image links) is preserved. Useful for summary generation where OCR would
// add too much noise.
func EnrichContentCaptionOnly(content string, imageInfoJSON string) string {
	var imageInfos []types.ImageInfo
	if err := json.Unmarshal([]byte(imageInfoJSON), &imageInfos); err != nil {
		return content
	}
	if len(imageInfos) == 0 {
		return content
	}

	imageInfoMap := make(map[string]*types.ImageInfo)
	for i := range imageInfos {
		if imageInfos[i].URL != "" {
			imageInfoMap[imageInfos[i].URL] = &imageInfos[i]
		}
		if imageInfos[i].OriginalURL != "" {
			imageInfoMap[imageInfos[i].OriginalURL] = &imageInfos[i]
		}
	}

	processedURLs := make(map[string]bool)
	var replacements []contentReplacement

	for _, span := range scanMarkdownImageSpans(content) {
		if span.targetStart >= span.targetEnd {
			continue // empty destination: not an image construct, leave untouched
		}
		imgURL := NormalizeMarkdownImageTarget(content[span.targetStart:span.targetEnd])
		processedURLs[imgURL] = true

		imgInfo, found := imageInfoMap[imgURL]
		if found && imgInfo != nil && imgInfo.Caption != "" {
			replacement := content[span.imageStart:span.imageEnd] + "\n" +
				fmt.Sprintf("<image_caption>%s</image_caption>", imgInfo.Caption)
			replacements = append(replacements, contentReplacement{
				start: span.imageStart, end: span.imageEnd, text: replacement,
			})
		}
	}
	content = spliceReplacements(content, replacements)

	var extras []string
	for _, imgInfo := range imageInfos {
		if processedURLs[imgInfo.URL] || processedURLs[imgInfo.OriginalURL] {
			continue
		}
		if imgInfo.Caption != "" {
			extras = append(extras, fmt.Sprintf("<image_caption>%s</image_caption>", imgInfo.Caption))
		}
	}
	if len(extras) > 0 {
		if content != "" {
			content += "\n"
		}
		content += strings.Join(extras, "\n")
	}
	return content
}

// EnrichContentCaptionAndOCR is like EnrichContentCaptionOnly but ALSO
// embeds OCR text alongside captions. URL and <image_original> wrapper
// blocks are deliberately omitted (unlike EnrichContentWithImageInfo) —
// the summary LLM only needs the human-readable text, not opaque export
// hashes. Used as a fallback for image-dominated documents where caption
// alone carries too little signal.
func EnrichContentCaptionAndOCR(content string, imageInfoJSON string) string {
	var imageInfos []types.ImageInfo
	if err := json.Unmarshal([]byte(imageInfoJSON), &imageInfos); err != nil {
		return content
	}
	if len(imageInfos) == 0 {
		return content
	}

	imageInfoMap := make(map[string]*types.ImageInfo)
	for i := range imageInfos {
		if imageInfos[i].URL != "" {
			imageInfoMap[imageInfos[i].URL] = &imageInfos[i]
		}
		if imageInfos[i].OriginalURL != "" {
			imageInfoMap[imageInfos[i].OriginalURL] = &imageInfos[i]
		}
	}

	processedURLs := make(map[string]bool)
	var replacements []contentReplacement

	for _, span := range scanMarkdownImageSpans(content) {
		if span.targetStart >= span.targetEnd {
			continue // empty destination: not an image construct, leave untouched
		}
		imgURL := NormalizeMarkdownImageTarget(content[span.targetStart:span.targetEnd])
		processedURLs[imgURL] = true

		imgInfo, found := imageInfoMap[imgURL]
		if !found || imgInfo == nil {
			continue
		}
		appended := buildCaptionOCRBlock(imgInfo)
		if appended == "" {
			continue
		}
		replacement := content[span.imageStart:span.imageEnd] + "\n" + appended
		replacements = append(replacements, contentReplacement{
			start: span.imageStart, end: span.imageEnd, text: replacement,
		})
	}
	content = spliceReplacements(content, replacements)

	var extras []string
	for _, imgInfo := range imageInfos {
		if processedURLs[imgInfo.URL] || processedURLs[imgInfo.OriginalURL] {
			continue
		}
		if block := buildCaptionOCRBlock(&imgInfo); block != "" {
			extras = append(extras, block)
		}
	}
	if len(extras) > 0 {
		if content != "" {
			content += "\n"
		}
		content += strings.Join(extras, "\n")
	}
	return content
}

// buildCaptionOCRBlock returns the inline caption + OCR snippet (no URL
// wrapper) used by EnrichContentCaptionAndOCR. Empty string when the image
// has neither caption nor OCR.
func buildCaptionOCRBlock(img *types.ImageInfo) string {
	var parts []string
	if img.Caption != "" {
		parts = append(parts, fmt.Sprintf("<image_caption>%s</image_caption>", img.Caption))
	}
	if img.OCRText != "" {
		parts = append(parts, fmt.Sprintf("<image_ocr>%s</image_ocr>", img.OCRText))
	}
	return strings.Join(parts, "\n")
}
