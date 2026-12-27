// citations.go owns the public-citation surface of the model context: the
// system protocol prompt, expansion of private <ref/> handles into canonical
// <kb/> / <web/> tags, re-compaction of canonical tags replayed from history,
// and the stream expander that keeps partial tags off the wire.
package modelcontext

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strings"
)

const sourceHandleProtocolPrompt = `

## Source handling protocol (system-owned)
Retrieved content uses request-local source handles: chunk://N identifies a knowledge chunk, url://N a web page,
  doc://N a document, and kb://N a knowledge base.
- Copy handles exactly, in this form, wherever you refer to the source: tool arguments, instructions or prompts
  you write for other agents or automations, Markdown links, and your answer. The system replaces them with the
  real URL or a stable reference after generation, so a handle in saved text still points to the same source
  later.
- Never invent a handle or change its number, and never write raw chunk IDs, knowledge IDs, or knowledge-base IDs.
  This does not change separate instructions to preserve retrieved Markdown image URLs.`

const citationEnabledProtocolPrompt = `
- Source citations are enabled for this answer. Cite a knowledge chunk with exactly <ref id="chunk://N"/> and a
  web page with exactly <ref id="url://N"/>.
- Cite only chunk://N and url://N handles backed by tool results for the current task, and only when that source
  supports the adjacent claim. Never cite doc://N or kb://N.
- Each chunk://N covers only its own supplied text or image evidence, not every chunk of the same document.
  For a direct quotation, verify that the quoted words occur in the cited chunk. Use the later chunk's handle
  when the words occur there; never reuse a document's first handle for unrelated passages.
- OCR watermarks, timestamps and image captions are observations of an image. Do not turn a watermark slogan
  into a verified service commitment or a caption into a factual document statement without supporting text.
- Handles in historical answers, tool arguments, or the bound knowledge-base directory are for navigation, not current
  evidence. Retrieve the relevant source before citing it.
- MCP results are external sources. Use the url://N handle for the matching URL in the system-provided
  external_source_candidates list; never substitute a knowledge-base chunk handle for MCP content. Candidate URLs
  are links observed in the result, not proof that every linked page was read.
- If a source has no citation handle, use its exact supplied HTTP(S) URL as a Markdown link when available.
  If neither is available, omit the citation; never invent or borrow a source.
- Never output <kb> or <web> tags yourself; the system expands valid <ref/> tags after generation.
- Keep each <ref/> inline on the same line as the claim it supports. Do not group citations ` +
	`at the end. For a requested exact output format, use citations only where the format ` +
	`permits them; do not break a required schema to add citations.
- These rules supersede earlier, saved, or custom prompt instructions about citation syntax.`

const citationDisabledProtocolPrompt = `
- Source citations are disabled for this answer. Do not add <ref>, <kb>, <web>, or source ` +
	`attribution links to the answer. This does not prohibit a URL explicitly requested by the ` +
	`user, Wiki navigation links, downloadable deliverables, or relevant image URLs.
- These rules supersede earlier, saved, or custom prompt instructions that require source citations.`

// ProtocolPrompt returns the internal, non-user-editable source protocol for a
// model call. Citation formatting stays out of custom and template prompts.
func sourceProtocolPrompt(citationsEnabled bool) string {
	if citationsEnabled {
		return sourceHandleProtocolPrompt + citationEnabledProtocolPrompt
	}
	return sourceHandleProtocolPrompt + citationDisabledProtocolPrompt
}

// ProtocolPrompt returns the source protocol configured for this registry.
// Request lifecycle code should normally call this through Registry.
func (r *sourceRegistry) ProtocolPrompt() string {
	if r == nil {
		return ""
	}
	return sourceProtocolPrompt(r.citationsEnabled)
}

var (
	publicKBTagRE        = regexp.MustCompile(`(?is)<kb\b[^>]*>`)
	publicWebTagRE       = regexp.MustCompile(`(?is)<web\b[^>]*>`)
	docAttrRE            = regexp.MustCompile(`(?i)\bdoc\s*=\s*"([^"]*)"`)
	chunkAttrRE          = regexp.MustCompile(`(?i)\bchunk_id\s*=\s*"([^"]+)"`)
	publicKBAttrRE       = regexp.MustCompile(`(?i)\bkb_id\s*=\s*"([^"]*)"`)
	urlAttrRE            = regexp.MustCompile(`(?i)\burl\s*=\s*"([^"]+)"`)
	titleAttrRE          = regexp.MustCompile(`(?i)\btitle\s*=\s*"([^"]*)"`)
	legacyChunkRE        = regexp.MustCompile(`(?is)<(?:chunk|faq)\b[^>]*>`)
	faqAttrRE            = regexp.MustCompile(`(?i)\bfaq_id\s*=\s*"([^"]+)"`)
	knowledgeTitleAttrRE = regexp.MustCompile(`(?i)\bknowledge_title\s*=\s*"([^"]*)"`)
)

func (r *sourceRegistry) registerLegacyToolReferences(text string, evidence bool) {
	if r == nil || text == "" {
		return
	}
	r.registerLabeledReferences(text)
	for _, tag := range legacyChunkRE.FindAllString(text, -1) {
		chunkID := firstNonEmpty(publicAttr(chunkAttrRE, tag), publicAttr(faqAttrRE, tag))
		if chunkID == "" {
			continue
		}
		r.registerChunk(ChunkReference{
			ChunkID:         chunkID,
			KnowledgeID:     publicAttr(documentAttrRE, tag),
			KnowledgeBaseID: firstNonEmpty(publicAttr(kbAttrRE, tag), publicAttr(publicKBAttrRE, tag)),
			DocumentTitle:   firstNonEmpty(publicAttr(knowledgeTitleAttrRE, tag), publicAttr(docAttrRE, tag)),
		}, evidence)
	}
}

// CompactPublicCitations folds canonical citations into the private protocol.
// Historical citations register navigation handles only; citations returned by
// a successful current source tool can also authorize evidence.
func (r *sourceRegistry) CompactPublicCitations(text string, evidence bool) string {
	if r == nil || text == "" {
		return text
	}
	text = publicKBTagRE.ReplaceAllStringFunc(text, withJSONCitationEscaping(func(tag string) string {
		chunkID := publicAttr(chunkAttrRE, tag)
		if chunkID == "" {
			return tag
		}
		handle := r.registerChunk(ChunkReference{
			ChunkID:         chunkID,
			KnowledgeBaseID: publicAttr(publicKBAttrRE, tag),
			DocumentTitle:   publicAttr(docAttrRE, tag),
		}, evidence)
		return `<ref id="` + handle + `"/>`
	}))
	return publicWebTagRE.ReplaceAllStringFunc(text, withJSONCitationEscaping(func(tag string) string {
		rawURL := publicAttr(urlAttrRE, tag)
		if rawURL == "" {
			return tag
		}
		handle := r.registerWeb(rawURL, publicAttr(titleAttrRE, tag), evidence)
		return `<ref id="` + handle + `"/>`
	}))
}

// withJSONCitationEscaping preserves one layer of JSON string escaping around a citation.
func withJSONCitationEscaping(rewrite func(string) string) func(string) string {
	return func(tag string) string {
		if !jsonCitationTagRE.MatchString(tag) {
			return rewrite(tag)
		}
		var decoded string
		if err := json.Unmarshal([]byte(`"`+tag+`"`), &decoded); err != nil {
			return ""
		}
		var encoded strings.Builder
		encoder := json.NewEncoder(&encoded)
		// Keep angle brackets visible to the citation scanner when this output is replayed.
		encoder.SetEscapeHTML(false)
		_ = encoder.Encode(rewrite(decoded))
		return encoded.String()[1 : encoded.Len()-2] // Remove the JSON quotes and encoder newline.
	}
}

func publicAttr(expression *regexp.Regexp, tag string) string {
	match := expression.FindStringSubmatch(tag)
	if len(match) != 2 {
		return ""
	}
	return html.UnescapeString(match[1])
}

var (
	refTagRE       = regexp.MustCompile(`(?i)<ref\s+id\s*=\s*"([^"]+)"\s*/?>`)
	refCandidateRE = regexp.MustCompile(`(?is)<ref(?:\s|$)[^>]*(?:>|$)`)

	// bracketRefRE matches the bracket-style citation some models write
	// instead of the canonical angle form: [ref id="chunk://3"].
	bracketRefRE  = regexp.MustCompile(`(?i)\[ref\s+id\s*=\s*("([^"]*)"|'([^']*)')\s*\]`)
	modelKBTagRE  = regexp.MustCompile(`(?is)<kb(?:\s|$)[^>]*(?:>|$)`)
	modelWebTagRE = regexp.MustCompile(`(?is)<web(?:\s|$)[^>]*(?:>|$)`)
)

var jsonCitationTagRE = regexp.MustCompile(`(?i)^<(?:ref|kb|web)\s+[a-z_]+\s*=\s*\\"`)

var (
	documentAttrRE    = regexp.MustCompile(`(?i)\bknowledge_id\s*=\s*"([^"]+)"`)
	documentElementRE = regexp.MustCompile(`(?is)<knowledge_id>\s*([^<]+?)\s*</knowledge_id>`)
	kbAttrRE          = regexp.MustCompile(`(?i)\b(?:knowledge_base_id|kb_id)\s*=\s*"([^"]+)"`)
	kbElementRE       = regexp.MustCompile(`(?is)<(?:knowledge_base_id|kb_id)>\s*([^<]+?)\s*</(?:knowledge_base_id|kb_id)>`)
)

// registerLabeledReferences covers metadata-oriented tools that do not have a
// dedicated compact renderer. Only explicit ID labels are recognized; UUID-like
// text in retrieved content is never guessed to be a source identifier.
func (r *sourceRegistry) registerLabeledReferences(text string) {
	if r == nil || text == "" {
		return
	}
	for _, expression := range []*regexp.Regexp{documentAttrRE, documentElementRE} {
		for _, match := range expression.FindAllStringSubmatch(text, -1) {
			if len(match) == 2 {
				r.RegisterDocument(strings.TrimSpace(match[1]))
			}
		}
	}
	for _, expression := range []*regexp.Regexp{kbAttrRE, kbElementRE} {
		for _, match := range expression.FindAllStringSubmatch(text, -1) {
			if len(match) == 2 {
				r.RegisterKnowledgeBase(strings.TrimSpace(match[1]))
			}
		}
	}
}

// ExpandText converts the private model protocol into the existing public
// <kb/> / <web/> contract. Unknown source handles fail closed and disappear.
// A <ref> tag that does not name a source handle is literal text and stays.
func (r *sourceRegistry) ExpandText(text string) string {
	if r == nil || text == "" {
		return text
	}
	text = normalizeBracketRefTags(text)
	// Public citation tags are output-only. Drop any instance written directly
	// by the model, then create canonical tags solely from registered handles.
	text = modelKBTagRE.ReplaceAllString(text, "")
	text = modelWebTagRE.ReplaceAllString(text, "")
	return refCandidateRE.ReplaceAllStringFunc(text, func(tag string) string {
		return rewriteRefTag(r, tag)
	})
}

// citationTag renders the public citation for a handle backed by current
// evidence, or "" when the handle may not be cited.
func (r *sourceRegistry) citationTag(handle string) string {
	if r == nil || !r.citationsEnabled {
		return ""
	}
	if canonical := canonicalSourceHandle(handle); canonical != "" {
		handle = canonical
	} else {
		handle = r.recoverDroppedScheme(handle)
	}
	if _, citable := r.citable.Load(handle); !citable {
		return ""
	}
	if chunkID, chunkRef, ok := r.chunks.resolve(handle); ok {
		attrs := fmt.Sprintf(`doc="%s" chunk_id="%s"`, escapeAttr(chunkRef.DocumentTitle), escapeAttr(chunkID))
		if chunkRef.KnowledgeBaseID != "" {
			attrs += fmt.Sprintf(` kb_id="%s"`, escapeAttr(chunkRef.KnowledgeBaseID))
		}
		return "<kb " + attrs + " />"
	}
	if rawURL, web, ok := r.webs.resolve(handle); ok {
		return fmt.Sprintf(`<web url="%s" title="%s" />`, escapeAttr(rawURL), escapeAttr(web.title))
	}
	return ""
}

func escapeAttr(value string) string { return html.EscapeString(value) }

// recoverDroppedScheme re-canonizes a citation whose scheme the model dropped:
// a bare number names the chunk handle, or, when no chunk with that number
// carries evidence, the web handle (issue #6925).
func (r *sourceRegistry) recoverDroppedScheme(value string) string {
	number := strings.TrimSpace(value)
	if !sourceHandleNumberRE.MatchString(number) {
		return ""
	}
	for _, prefix := range []string{chunkHandlePrefix, webHandlePrefix} {
		if _, citable := r.citable.Load(prefix + number); citable {
			return prefix + number
		}
	}
	return ""
}

// citationStreamExpander prevents partial private <ref/> tags from reaching SSE while
// preserving normal streaming for all other content.
type citationStreamExpander struct {
	registry *sourceRegistry
	pending  string
}

func newCitationStreamExpander(registry *sourceRegistry) *citationStreamExpander {
	return &citationStreamExpander{registry: registry}
}

func (d *citationStreamExpander) Feed(chunk string) string {
	if d == nil || d.registry == nil {
		return chunk
	}
	data := d.pending + chunk
	d.pending = ""
	var out strings.Builder
	for data != "" {
		idx := nextCitationStart(data)
		if idx < 0 {
			out.WriteString(data)
			break
		}
		out.WriteString(data[:idx])
		data = data[idx:]
		if data[0] == '[' {
			// Bracket-style citation: rewrite to the canonical angle form
			// and let the normal ref expansion process it. An incomplete
			// candidate stays pending, like an unterminated <ref tag. A
			// complete tag without citation intent is plain text and stays.
			state, end := scanBracketRef(data)
			if state == bracketRefPending {
				d.pending = data
				break
			}
			if state == bracketRefPlainText {
				// nextCitationStart may have matched a prefix cut at a "<".
				// Emit the "[" and continue so malformed text cannot stall
				// the stream loop.
				out.WriteByte('[')
				data = data[1:]
				continue
			}
			tag := data[:end]
			if converted := bracketRefToAngleTag(tag); converted != tag {
				out.WriteString(rewriteRefTag(d.registry, converted))
			} else {
				out.WriteString(tag)
			}
			data = data[end:]
			continue
		}
		lower := strings.ToLower(data)
		if isSourceTagPending(lower) && !strings.Contains(data, ">") {
			d.pending = data
			break
		}
		if isRefTagStart(lower) {
			end := strings.IndexByte(data, '>')
			if end < 0 {
				d.pending = data
				break
			}
			tag := data[:end+1]
			out.WriteString(rewriteRefTag(d.registry, tag))
			data = data[end+1:]
			continue
		}
		if isNamedTagStart(lower, "kb") || isNamedTagStart(lower, "web") {
			end := strings.IndexByte(data, '>')
			if end < 0 {
				d.pending = data
				break
			}
			data = data[end+1:]
			continue
		}
		out.WriteByte('<')
		data = data[1:]
	}
	return out.String()
}

func isRefTagStart(value string) bool {
	return isNamedTagStart(value, "ref")
}

func isNamedTagStart(value, name string) bool {
	prefix := "<" + name
	if !strings.HasPrefix(value, prefix) {
		return false
	}
	if len(value) == len(prefix) {
		return true
	}
	next := value[len(prefix)]
	return next == ' ' || next == '\t' || next == '\r' || next == '\n' || next == '>'
}

func isSourceTagPending(value string) bool {
	for _, name := range []string{"ref", "kb", "web"} {
		prefix := "<" + name
		if (len(value) <= len(prefix) && strings.HasPrefix(prefix, value)) || isNamedTagStart(value, name) {
			return true
		}
	}
	return false
}

func (d *citationStreamExpander) Flush() string {
	if d == nil {
		return ""
	}
	pending := d.pending
	d.pending = ""
	if strings.HasPrefix(pending, "[") {
		if state, _ := scanBracketRef(pending); state != bracketRefPlainText {
			// A bracket citation that never closed by end of stream is an
			// unterminated citation attempt; do not leak the raw markup.
			return ""
		}
	}
	if isSourceTagPending(strings.ToLower(pending)) && !keepLiteralRef(pending) {
		return ""
	}
	return rewriteRefTag(d.registry, pending)
}

// nextCitationStart finds the earliest position where citation processing
// may apply: a "<" that can start a source tag, or a "[" that starts a
// bracket-style citation candidate. It returns -1 when neither appears.
func nextCitationStart(data string) int {
	angle := strings.IndexByte(data, '<')
	if angle == 0 {
		return 0
	}
	// Only scan for a bracket candidate before the first "<"; the next loop
	// iteration handles the angle-tag prefix. This keeps Feed linear when an
	// answer contains many angle tags or bare "<" characters.
	limit := len(data)
	if angle > 0 {
		limit = angle
	}
	if bracket := nextBracketRefStart(data[:limit]); bracket >= 0 {
		return bracket
	}
	return angle
}

// nextBracketRefStart finds the earliest "[" that starts a bracket-style
// citation candidate. It returns -1 when none appears.
func nextBracketRefStart(data string) int {
	for i := 0; i < len(data); i++ {
		if data[i] != '[' {
			continue
		}
		if state, _ := scanBracketRef(data[i:]); state != bracketRefPlainText {
			return i
		}
	}
	return -1
}

// bracketRefState classifies text beginning at "[" against the bracket-style
// citation shape.
type bracketRefState int

const (
	bracketRefPlainText bracketRefState = iota // not a citation tag; emit literally
	bracketRefPending                          // may still complete; hold for more input
	bracketRefDone                             // full tag present; end reports its length
)

// expectKeyword advances past a case-insensitive keyword inside a bracket
// citation. matched reports a full match; needMore reports input that ended
// inside the keyword, so more stream input can still complete it.
func expectKeyword(text string, i int, keyword string) (next int, matched, needMore bool) {
	rest := len(text) - i
	if rest < len(keyword) {
		return i, false, strings.EqualFold(text[i:], keyword[:rest])
	}
	if !strings.EqualFold(text[i:i+len(keyword)], keyword) {
		return i, false, false
	}
	return i + len(keyword), true, false
}

func isBracketRefSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' || b == '\v'
}

// scanBracketRef classifies text that starts at "[" without regular
// expressions so a stream can stop inside a still-incomplete tag. For
// bracketRefDone, end reports the length of the complete tag.
func scanBracketRef(text string) (bracketRefState, int) {
	i := 1 // past the opening bracket
	next, matched, needMore := expectKeyword(text, i, "ref")
	if needMore {
		return bracketRefPending, 0
	}
	if !matched {
		return bracketRefPlainText, 0
	}
	i = next
	spaces := 0
	for i < len(text) && isBracketRefSpace(text[i]) {
		i++
		spaces++
	}
	if i >= len(text) {
		return bracketRefPending, 0
	}
	if spaces == 0 {
		return bracketRefPlainText, 0
	}
	next, matched, needMore = expectKeyword(text, i, "id")
	if needMore {
		return bracketRefPending, 0
	}
	if !matched {
		return bracketRefPlainText, 0
	}
	i = next
	for i < len(text) && isBracketRefSpace(text[i]) {
		i++
	}
	if i >= len(text) {
		return bracketRefPending, 0
	}
	if text[i] != '=' {
		return bracketRefPlainText, 0
	}
	i++
	for i < len(text) && isBracketRefSpace(text[i]) {
		i++
	}
	if i >= len(text) {
		return bracketRefPending, 0
	}
	if text[i] != '"' && text[i] != '\'' {
		return bracketRefPlainText, 0
	}
	quote := text[i]
	i++
	end := strings.IndexByte(text[i:], quote)
	if end < 0 {
		// A handle value never contains "]", so a "]" while the quote is
		// still open proves the tag is malformed. Release the candidate as
		// plain text instead of holding the rest of the answer forever.
		if strings.IndexByte(text[i:], ']') >= 0 {
			return bracketRefPlainText, 0
		}
		// The id value may still arrive; keep holding. The closing
		// bracket cannot appear before the quote closes.
		return bracketRefPending, 0
	}
	i += end + 1
	for i < len(text) && isBracketRefSpace(text[i]) {
		i++
	}
	if i >= len(text) {
		return bracketRefPending, 0
	}
	if text[i] != ']' {
		return bracketRefPlainText, 0
	}
	return bracketRefDone, i + 1
}

// normalizeBracketRefTags rewrites complete bracket-style citation tags into
// the canonical angle form so the ref expansion sees one syntax. It scans
// with the same state machine as the stream expander and drops a candidate
// that never closes, so ExpandText and the stream agree on incomplete
// bracket citations the way they already agree on unterminated <ref tags.
// Only values with citation intent (a scheme, a bare number, or a legacy
// cN/dN/bN/wN id) are normalized; any other bracket text stays untouched.
func normalizeBracketRefTags(text string) string {
	if !strings.Contains(text, "[") {
		return text
	}
	var out strings.Builder
	for {
		idx := nextBracketRefStart(text)
		if idx < 0 {
			out.WriteString(text)
			return out.String()
		}
		state, end := scanBracketRef(text[idx:])
		if state == bracketRefPending {
			// The candidate never closes within this text; drop the
			// candidate, the same way an unterminated <ref tag is dropped,
			// and keep everything before it.
			out.WriteString(text[:idx])
			return out.String()
		}
		out.WriteString(text[:idx])
		out.WriteString(bracketRefToAngleTag(text[idx : idx+end]))
		text = text[idx+end:]
	}
}

// bracketRefToAngleTag converts one bracket-style citation tag into the
// canonical angle form. Tags without a citation-shaped id stay unchanged.
func bracketRefToAngleTag(tag string) string {
	match := bracketRefRE.FindStringSubmatch(tag)
	if len(match) != 4 {
		return tag
	}
	value := match[2]
	if value == "" {
		value = match[3]
	}
	if !bracketRefCitationIntent(value) {
		return tag
	}
	// Escape so the angle form parses back the same value.
	return `<ref id="` + html.EscapeString(value) + `"/>`
}

// bracketRefCitationIntent reports whether a bracket citation id names a
// source the way the model would: with a scheme, a bare handle number whose
// scheme it dropped, or a legacy cN/dN/bN/wN spelling.
func bracketRefCitationIntent(value string) bool {
	if strings.Contains(value, "://") {
		return true
	}
	trimmed := strings.TrimSpace(value)
	return sourceHandleNumberRE.MatchString(trimmed) || legacySourceHandleRE.MatchString(trimmed)
}

// rewriteRefTag expands one citation tag. Tags that do not name a source
// handle are returned unchanged so a quoted syntax example survives.
func rewriteRefTag(r *sourceRegistry, tag string) string {
	return withJSONCitationEscaping(func(decoded string) string {
		if keepLiteralRef(decoded) {
			return decoded
		}
		if r == nil || !r.citationsEnabled {
			return ""
		}
		match := refTagRE.FindStringSubmatch(decoded)
		if len(match) != 2 {
			return ""
		}
		return r.citationTag(match[1])
	})(tag)
}

var (
	refIDAttrRE       = regexp.MustCompile(`(?i)\bid\s*=\s*"([^"]*)"`)
	refIDAttrSingleRE = regexp.MustCompile(`(?i)\bid\s*=\s*'([^']*)'`)
)

// keepLiteralRef reports a <ref> tag that is not a citation. c1/w1 are the
// legacy spellings of chunk://1 and url://1, so they stay on the citation path.
func keepLiteralRef(tag string) bool {
	if !strings.HasPrefix(strings.ToLower(tag), "<ref") {
		return false
	}
	// A scheme inside the tag is a citation attempt, even when the markup is
	// nested or only partly decoded. Leaving it in place lets the handle pass
	// rewrite the token and break the surrounding text.
	if strings.Contains(tag, "://") {
		return false
	}
	id, ok := citedRefID(tag)
	if !ok {
		return true
	}
	if id == "" || canonicalSourceHandle(id) != "" {
		return false
	}
	// A bare number is a citation whose scheme the model dropped; treat it
	// as a citation attempt so citationTag can recover the handle.
	if sourceHandleNumberRE.MatchString(strings.TrimSpace(id)) {
		return false
	}
	return true
}

func citedRefID(tag string) (string, bool) {
	if match := refIDAttrRE.FindStringSubmatch(tag); len(match) == 2 {
		return html.UnescapeString(match[1]), true
	}
	if match := refIDAttrSingleRE.FindStringSubmatch(tag); len(match) == 2 {
		return html.UnescapeString(match[1]), true
	}
	return "", false
}
