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
	refTagRE = regexp.MustCompile(`(?i)<ref\s+id\s*=\s*"([^"]+)"\s*/?>`)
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
	expander := newCitationStreamExpander(r)
	return expander.Feed(text) + expander.Flush()
}

// citationTag renders the public citation for a handle backed by current
// evidence, or "" when the handle may not be cited.
func (r *sourceRegistry) citationTag(handle string) string {
	if r == nil || !r.citationsEnabled {
		return ""
	}
	handle = canonicalSourceHandle(handle)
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

// citationStreamExpander prevents partial private <ref/> tags from reaching SSE while
// preserving normal streaming for all other content.
type citationStreamExpander struct {
	registry     *sourceRegistry
	pending      string
	pendingTicks string
	markdown     citationMarkdownState
}

func newCitationStreamExpander(registry *sourceRegistry) *citationStreamExpander {
	return &citationStreamExpander{
		registry: registry,
		markdown: citationMarkdownState{lineStart: true},
	}
}

func (d *citationStreamExpander) Feed(chunk string) string {
	if d == nil || d.registry == nil {
		return chunk
	}
	data := d.pending + d.pendingTicks + chunk
	d.pending = ""
	d.pendingTicks = ""
	var out strings.Builder
	for data != "" {
		if data[0] == '`' || data[0] == '~' {
			run := 1
			for run < len(data) && data[run] == data[0] {
				run++
			}
			if run == len(data) {
				d.pendingTicks = data
				break
			}
			d.markdown.consumeRun(data[0], run)
			out.WriteString(data[:run])
			data = data[run:]
			continue
		}
		if data[0] == '<' {
			if d.markdown.inCode() || d.markdown.escaped() {
				d.markdown.consumeText("<")
				out.WriteByte('<')
				data = data[1:]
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
			d.markdown.consumeText("<")
			out.WriteByte('<')
			data = data[1:]
			continue
		}

		next := strings.IndexAny(data, "`~<")
		if next < 0 {
			d.markdown.consumeText(data)
			out.WriteString(data)
			break
		}
		d.markdown.consumeText(data[:next])
		out.WriteString(data[:next])
		data = data[next:]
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
	var out strings.Builder
	if d.pendingTicks != "" {
		d.markdown.consumeRun(d.pendingTicks[0], len(d.pendingTicks))
		out.WriteString(d.pendingTicks)
		d.pendingTicks = ""
	}
	pending := d.pending
	d.pending = ""
	if pending == "" {
		return out.String()
	}
	if d.markdown.inCode() {
		out.WriteString(pending)
	} else if !isSourceTagPending(strings.ToLower(pending)) ||
		keepLiteralRef(pending) {
		out.WriteString(rewriteRefTag(d.registry, pending))
	}
	return out.String()
}

type citationMarkdownState struct {
	fenceChar       byte
	fenceLen        int
	fenceCandidate  bool
	inlineLen       int
	lineStart       bool
	indent          int
	backslashRunLen int
	lineHasContent  bool
	lastWasCR       bool
}

func (s *citationMarkdownState) inCode() bool {
	return s != nil && (s.fenceLen > 0 || s.inlineLen > 0)
}

func (s *citationMarkdownState) consumeText(text string) {
	if s == nil {
		return
	}
	for i := 0; i < len(text); i++ {
		char := text[i]
		if char == '\n' && s.lastWasCR {
			s.lastWasCR = false
			continue
		}
		s.lastWasCR = false
		switch char {
		case '\r':
			s.lastWasCR = true
			s.endLine()
		case '\n':
			s.endLine()
		case ' ':
			s.backslashRunLen = 0
			if s.lineStart && s.indent < 4 {
				s.indent++
			} else if s.lineStart {
				s.lineStart = false
			}
		case '\t':
			s.backslashRunLen = 0
			if !s.fenceCandidate {
				s.lineStart = false
			}
		case '\\':
			s.lineHasContent = true
			s.backslashRunLen++
			s.fenceCandidate = false
			s.lineStart = false
		default:
			s.lineHasContent = true
			s.backslashRunLen = 0
			s.fenceCandidate = false
			s.lineStart = false
		}
	}
}

func (s *citationMarkdownState) consumeRun(char byte, length int) {
	if s == nil || length == 0 {
		return
	}
	atLineStart := s.lineStart && s.indent <= 3
	escaped := s.escaped()
	switch {
	case s.fenceLen > 0:
		if s.fenceCandidate || !atLineStart || char != s.fenceChar || length < s.fenceLen {
			s.fenceCandidate = false
		} else {
			// A closing fence must leave only whitespace on the rest of its line.
			s.fenceCandidate = true
		}
	case !escaped && atLineStart && (char == '`' || char == '~') && length >= 3:
		// A fence starts a new block and interrupts an open paragraph.
		s.inlineLen = 0
		s.fenceChar = char
		s.fenceLen = length
	case s.inlineLen > 0:
		if char == '`' && length == s.inlineLen {
			s.inlineLen = 0
		}
	case !escaped && char == '`':
		s.inlineLen = length
	}
	s.backslashRunLen = 0
	s.lineStart = false
	s.indent = 0
	s.lineHasContent = true
}

func (s *citationMarkdownState) escaped() bool {
	return s != nil && s.backslashRunLen%2 == 1
}

func (s *citationMarkdownState) endLine() {
	if s == nil {
		return
	}
	wasBlankLine := !s.lineHasContent
	if s.fenceLen > 0 && s.fenceCandidate {
		s.fenceChar = 0
		s.fenceLen = 0
	}
	if s.fenceLen == 0 && wasBlankLine {
		s.inlineLen = 0
	}
	s.fenceCandidate = false
	s.lineHasContent = false
	s.lineStart = true
	s.indent = 0
	s.backslashRunLen = 0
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
