import { Marked, marked, type Renderer, type Token, type MarkedExtension } from 'marked'
import markedKatex from 'marked-katex-extension'
import type { Tokens } from 'marked'

import type { CachedMermaidSvgHtml } from './mermaidStreaming.ts'
import { ensureLiteralSingleTildeOnGlobalMarked, literalSingleTildeExtension } from './markedLiteralTilde.ts'
import { normalizeSandboxArtifactRefs } from './sandboxArtifactRefs.ts'
import {
  collapseStandaloneCitationParagraphs,
  extractCitationHtmlPlaceholders,
  joinCitationTagsToPreviousLine,
  preserveCitationTags,
  restoreCitationHtmlPlaceholders,
  restoreCitationTags,
  stripIncompleteCitationTag,
  type CitationKnowledgeRef,
} from './citationMarkdown.ts'
import { renderWeKnoraEntityLinks, type WeKnoraEntityLinkLabels } from './weknoraEntityLinks.ts'

const STREAMING_IMAGE_PLACEHOLDER =
  '<span class="streaming-image-loading"><span class="streaming-image-loading__skeleton"></span></span>'

let markedConfigured = false

export type ImageRendererArgs = {
  href: string
  title: string | null
  text: string
}

export type ChatMarkdownRendererOptions = {
  codeRenderer?: Renderer['code']
  imageRenderer?: (args: ImageRendererArgs) => string
  invalidImageHtml?: (href: string) => string
  isValidImageUrl?: (href: string) => boolean
}

export type RenderChatMarkdownOptions = {
  renderer: Renderer
  escapeMarkdown: (markdown: string) => string
  sanitizeHtml: (html: string) => string
  /** The source is still growing and may end in ambiguous partial Markdown. */
  streaming?: boolean
  collapseStandaloneCitations?: boolean
  knowledgeReferences?: CitationKnowledgeRef[] | null
  cachedMermaidSvgHtml?: CachedMermaidSvgHtml
  injectCachedMermaidSvg?: (html: string, cachedSvgHtml?: CachedMermaidSvgHtml) => string
  prepareMarkdown?: (markdown: string, cachedSvgHtml?: CachedMermaidSvgHtml) => string
  /** Render `weknora://` URIs as clickable entity links with these labels. */
  entityLinkLabels?: WeKnoraEntityLinkLabels
}

export function configureMarkedForChatMarkdown(): void {
  if (markedConfigured) return
  marked.use({ breaks: true, gfm: true })
  ensureLiteralSingleTildeOnGlobalMarked()
  marked.use(markedKatex({ throwOnError: false, nonStandard: true }))
  markedConfigured = true
}

export function preprocessMathDelimiters(rawText: string): string {
  if (!rawText || typeof rawText !== 'string') return ''
  return rawText
    .replace(/\\\[([\s\S]*?)\\\]/g, '$$$$$1$$$$')
    .replace(/\\\(([\s\S]*?)\\\)/g, '$$$1$$')
}

// Probe only the destination with an empty label. Marked handles balanced
// parentheses and escaped title delimiters without re-lexing the answer.
const imageTokenizer = new marked.Lexer({ gfm: true }).options.tokenizer

function isIncompleteImageTarget(target: string): boolean {
  if (!target.startsWith('(')) return false
  // Neither a folded title nor an unfinished <URL> needs to be parseable
  // before the first possible closing parenthesis arrives.
  if (!target.includes(')')) return true
  const candidate = `![]${target})`
  if (imageTokenizer?.link(candidate)?.raw === candidate) return true

  // With a partial title, Marked can stop early at a ')' inside the URL.
  // Only accept a match that consumes the entire candidate.
  const opener = /\s(["'(])/.exec(target)?.[1]
  if (!opener) return false
  // A neutral character after a trailing backslash keeps the synthetic
  // closer from becoming an escaped character in the title.
  const withTitle = `![]${target}x${opener === '(' ? ')' : opener})`
  return imageTokenizer?.link(withTitle)?.raw === withTitle
}

// Inspect one inline label only. Brackets inside escapes or code spans don't
// close the label, and a nested [v2] isn't the start of the destination.
function isIncompleteImage(src: string): boolean {
  let depth = 0
  let ticks = 0
  for (const match of src.matchAll(/\\[^\r\n]|`+|[\[\]\r\n]/g)) {
    const marker = match[0]
    if (marker === '\n' || marker === '\r') return false
    if (marker.startsWith('`')) {
      if (!ticks) ticks = marker.length
      else if (ticks === marker.length) ticks = 0
    }
    if (ticks) continue
    if (marker === '[') {
      if (depth && src[match.index - 1] === '!') return false
      depth++
    }
    if (marker === ']' && --depth === 0) {
      return isIncompleteImageTarget(src.slice(match.index + 1))
    }
  }
  return true
}

/** Hide an unfinished alt text or destination at the end of inline prose. */
export function replaceIncompleteImageWithPlaceholder(content: string): string {
  if (!content) return ''

  const lastImgStart = content.lastIndexOf('![')
  if (lastImgStart < 0) return content

  if (isIncompleteImage(content.slice(lastImgStart))) {
    return content.slice(0, lastImgStart) + STREAMING_IMAGE_PLACEHOLDER
  }

  return content
}

const LEGACY_IMAGE_BLOCK_RE = /<image\b([^>]*)>([\s\S]*?)<\/images?>/gi
const LEGACY_IMAGES_WRAPPER_RE = /<\/?images\b[^>]*>/gi
const LEGACY_IMAGE_ORIGINAL_RE = /<image_original>([\s\S]*?)<\/image_original>/i
const LEGACY_IMAGE_CAPTION_RE = /<image_caption>([\s\S]*?)<\/image_caption>/i
const LEGACY_IMAGE_OCR_RE = /<image_ocr>([\s\S]*?)<\/image_ocr>/i
const COMPLETE_MARKDOWN_CODE_RE = /(```[\s\S]*?```|~~~[\s\S]*?~~~|`[^`\n]*`)/g
const IMAGE_URL_SCHEME = '(?:https?|resource|storage|local|minio|s3|cos|tos|oss|obs|ks3)'
const FULLWIDTH_IMAGE_OPEN_RE = new RegExp(`(!\\[[^\\]\\n]*\\])（(?=${IMAGE_URL_SCHEME}://)`, 'gi')
const FULLWIDTH_IMAGE_CLOSE_RE = new RegExp(
  `(!\\[[^\\]\\n]*\\]\\(${IMAGE_URL_SCHEME}://[^）\\n]*?)）`,
  'gi',
)

/**
 * Repair image Markdown when a model localizes its destination parentheses:
 * `![alt]（resource://…）` -> `![alt](resource://…)`.
 *
 * The rewrite is limited to supported image URL schemes and skips code, so
 * ordinary Chinese punctuation and literal Markdown examples stay unchanged.
 * Normalizing an opening parenthesis before the closing one streams in also
 * lets the existing incomplete-image skeleton suppress the unstable tail.
 */
export function normalizeFullwidthMarkdownImageParentheses(content: string): string {
  if (!content || (!content.includes('（') && !content.includes('）'))) return content

  const parts = content.split(COMPLETE_MARKDOWN_CODE_RE)
  for (let i = 0; i < parts.length; i += 2) {
    parts[i] = parts[i]
      .replace(FULLWIDTH_IMAGE_OPEN_RE, '$1(')
      .replace(FULLWIDTH_IMAGE_CLOSE_RE, '$1)')
  }
  return parts.join('')
}

function legacyImageField(body: string, pattern: RegExp): string {
  const value = body.match(pattern)?.[1] || ''
  return value.replace(/<[^>]*>/g, '').replace(/\s+/g, ' ').trim()
}

function escapeMarkdownImageAlt(value: string): string {
  return value.replace(/\\/g, '\\\\').replace(/\[/g, '\\[').replace(/\]/g, '\\]')
}

function legacyImageBlockToMarkdown(attributes: string, body: string): string {
  const original = body.match(LEGACY_IMAGE_ORIGINAL_RE)?.[1]?.trim()
  if (original) return original

  const urlMatch = attributes.match(/\burl\s*=\s*(["'])(.*?)\1/i)
  const url = urlMatch?.[2]?.trim() || ''
  const caption = legacyImageField(body, LEGACY_IMAGE_CAPTION_RE)
  const ocr = legacyImageField(body, LEGACY_IMAGE_OCR_RE)
  if (!url) return caption || ocr

  const alt = escapeMarkdownImageAlt(caption || ocr || 'image')
  return `![${alt}](${url})`
}

function normalizeLegacyImageSegment(content: string): string {
  return content
    .replace(
      LEGACY_IMAGE_BLOCK_RE,
      (_match, attributes: string, body: string) => legacyImageBlockToMarkdown(attributes, body),
    )
    .replace(LEGACY_IMAGES_WRAPPER_RE, '')
}

/**
 * Normalize the legacy image-context protocol if a model copies it into an
 * answer. New chat context is Markdown-native, but persisted conversations and
 * older deployments can still contain `<image url="…">` blocks.
 *
 * Complete blocks become ordinary Markdown images and therefore pass through
 * the same URL validation/sanitization as model-authored images. While a block
 * is still streaming, its unfinished tail is replaced by the existing image
 * skeleton so internal tags, captions, and OCR never flash as prose.
 */
export function normalizeLegacyImageContextMarkup(content: string, streaming = false): string {
  if (!content) return content
  const hasLegacyImageTag = /<\/?images?\b/i.test(content)
  const partialTagPattern = /(^|\n)[ \t]*<i(?:m(?:a(?:g(?:e(?:[ \t][^>\n]*)?)?)?)?)?$/i
  const hasPartialStreamingTag = streaming && partialTagPattern.test(content)
  if (!hasLegacyImageTag && !hasPartialStreamingTag) return content

  const parts = content.split(COMPLETE_MARKDOWN_CODE_RE)
  for (let i = 0; i < parts.length; i += 2) {
    parts[i] = normalizeLegacyImageSegment(parts[i])
  }
  if (streaming) {
    // The split always leaves normal Markdown in the final even-indexed part,
    // so code examples containing literal <image> tags stay untouched.
    const tailIndex = parts.length - 1
    let tail = parts[tailIndex]
    const openingMatches = Array.from(tail.matchAll(/<image(?:\s|>)/gi))
    const lastOpening = openingMatches[openingMatches.length - 1]
    if (lastOpening?.index !== undefined) {
      tail = tail.slice(0, lastOpening.index) + STREAMING_IMAGE_PLACEHOLDER
    } else {
      // Also hide the few frames before the opening tag name itself is complete.
      tail = tail.replace(partialTagPattern, `$1${STREAMING_IMAGE_PLACEHOLDER}`)
    }
    parts[tailIndex] = tail
  }
  return parts.join('')
}

/**
 * Hide a trailing Markdown horizontal-rule candidate while content is streaming.
 *
 * A model often emits `---` as the beginning of a table delimiter or another
 * structure. At that exact typewriter frame, marked renders it as `<hr>`, then
 * removes it when more characters arrive. A real completed horizontal rule is
 * still rendered because this guard is enabled only for an active stream.
 */
export function stripTrailingStreamingHorizontalRule(content: string): string {
  if (!content) return content
  return content.replace(
    /(^|\n)[ \t]{0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$/,
    '$1',
  )
}

// Only the final inline block can still grow. Let marked descend into quotes
// and list items and decide whether the tail is prose, code, or other structure.
function streamingTail(text: string): Token | undefined {
  let token = streamingChatMarked.lexer(text).at(-1)
  while (token?.type === 'blockquote' || token?.type === 'list' || token?.type === 'list_item') {
    const child: Token | undefined =
      token.type === 'list'
        ? token.items.at(-1)
        : 'tokens' in token
          ? token.tokens?.at(-1)
          : undefined
    if (!child) break
    token = child
  }
  return token
}

function stripStreamingMarkerLines(text: string): string {
  const stripped = stripTrailingStreamingListMarker(stripTrailingStreamingHorizontalRule(text))
  return stripped !== text && streamingTail(text)?.type === 'code' ? text : stripped
}

function maskMatches(text: string, regex: RegExp): string {
  return text.replace(regex, (match) => match.replace(/[^\n]/g, '\u0000'))
}

function isOdd(text: string, marker: RegExp): boolean {
  const matches = text.match(marker)
  return matches ? matches.length % 2 === 1 : false
}

/**
 * Stabilize dangling inline markers while content is streaming.
 *
 * Two distinct mid-stream artifacts are smoothed out:
 *
 *  - A marker run with **nothing after it yet** (`… 实验**\n5. *`, or a bare
 *    trailing `**`) is ambiguous — it might open bold, italic, or be the start
 *    of the next `**`. Rendering it shows literal `*`/`~` that vanish a frame
 *    later, so it is hidden until real content follows (like the citation/image
 *    guards).
 *  - A marker run **with content after it** but no closer (`**平台地址：…`) is a
 *    genuinely opened emphasis; its closer is appended so marked renders it as
 *    emphasis from the first frame instead of showing raw `**` and then snapping
 *    to bold (and, for a standalone bold line, also gaining the subtitle
 *    margin) — the jump reported on streamed bold lists/headings.
 *
 * Inline/fenced code and leading list bullets are masked so their literal
 * `*`/`` ` `` are never treated as emphasis, and an open fenced block is left
 * untouched.
 */
export function closeDanglingStreamingEmphasis(text: string): string {
  if (!text || !/[*~`]/.test(text)) return text

  const tail = streamingTail(text)
  if (!tail || tail.type === 'code' || tail.type === 'html') return text
  if (tail.type === 'table' && /\|\s*$/.test(text)) return text
  const inline: Token[] | undefined =
    tail.type === 'table'
      ? (tail.rows.at(-1) ?? tail.header).at(-1)?.tokens
      : 'tokens' in tail
        ? tail.tokens
        : undefined
  // Completed inline tokens have already been paired by marked. Count only
  // markers still in prose, including an ambiguous marker in an empty list item.
  if (!inline && tail.type !== 'list_item') return text
  let masked: string = inline?.length
    ? inline
        .map((token: Token) =>
          token.type === 'text' ? token.raw : token.raw.replace(/[^\n]/g, '\u0000'),
        )
        .join('')
    : tail.raw
  if (text.endsWith('\n') && !masked.endsWith('\n')) masked += '\n'
  // Preserve the delimiter width when provisionally closing an inline span.
  const open = masked.match(/`+/)
  if (open && !masked.slice(open.index! + open[0].length).trim()) return text
  // The first tick of a two-tick closer can arrive in its own frame.
  const inlineCloser = open?.[0] === '``' && /(?<!`)`$/.test(text) ? '`' : open?.[0] ?? ''
  if (open)
    masked = masked.slice(0, open.index) + masked.slice(open.index).replace(/[^\n]/g, '\u0000')

  // Drop a trailing emphasis-marker run with no content after it: ambiguous and
  // not yet renderable. Anchored to the current line so earlier text is intact.
  let working = text
  if (!inlineCloser) {
    const trailing = masked.match(/[*~]+[ \t]*$/)
    if (trailing) {
      working = text.slice(0, text.length - trailing[0].length)
      masked = masked.slice(0, masked.length - trailing[0].length)
    }
  }

  // Leading list/bullet markers are structure, not emphasis.
  masked = masked.replace(/^(\s*)([*+-])(\s)/gm, (_m, p1, _p2, p3) => `${p1}\u0000${p3}`)

  const needStrike = isOdd(masked, /~~/g)
  const withoutBold = maskMatches(masked, /\*\*/g)
  const needBold = isOdd(masked, /\*\*/g)
  const needItalic = isOdd(withoutBold, /\*/g)

  let closers = inlineCloser
  if (needItalic) closers += '*'
  if (needBold) closers += '**'
  if (needStrike) closers += '~~'

  if (!closers) return working
  // Keep trailing whitespace inside a provisional code span. Moving its
  // closer before the space can join a literal tick into a three-tick run.
  if (inlineCloser) return working + closers

  // A closing emphasis delimiter must not be preceded by whitespace (CommonMark
  // flanking rule), so insert the closers before any trailing whitespace. Bold
  // content with internal spaces (`**XBRL Reporting `) otherwise renders literal
  // (non-bold) on every frame that pauses on a space, flickering bold on/off.
  const trailingWs = working.match(/\s+$/)
  if (!trailingWs) return working + closers
  const cut = working.length - trailingWs[0].length
  return working.slice(0, cut) + closers + working.slice(cut)
}

// Use the same masked source marked supplies to its native emphasis tokenizer.
// Escapes, code spans and link destinations cannot contribute a delimiter.
function flankingPair(src: string, masked: string, prev: string, marker: string) {
  if (!src.startsWith(marker)) return
  const offset = masked.length - src.length
  if (masked[offset - 1] === marker[0]) return
  const end = masked.indexOf(marker[0]!, offset + marker.length)
  if (end <= offset + marker.length || !masked.startsWith(marker, end)) return
  const body = src.slice(marker.length, end - offset)
  if (/^\s|\s$|[\r\n]/.test(body)) return
  const previous = prev && masked.slice(Math.max(0, offset - 2), offset)
  const after = src.slice(end - offset + marker.length)
  const blockedOpen = marker !== '*' && /[\p{L}\p{N}]$/u.test(previous) && /^\p{P}/u.test(body)
  const blockedClose = /\p{P}$/u.test(body) && /^[\p{L}\p{N}]/u.test(after)
  if (!blockedOpen && !blockedClose) return
  if (marker === '*' && /[\p{L}\p{N}]$/u.test(previous)) return
  return { raw: src.slice(0, end - offset + marker.length), text: body }
}

const chatEmphasis: MarkedExtension = {
  tokenizer: {
    emStrong(src, masked, prev = '') {
      if (this.lexer.state.inRawBlock) return false
      const marker = src.startsWith('**') ? '**' : '*'
      const pair = flankingPair(src, masked, prev, marker)
      if (!pair) return false
      return {
        type: marker === '**' ? 'strong' : 'em',
        ...pair,
        tokens: this.lexer.inlineTokens(pair.text),
      }
    },
    del(src, masked, prev = '') {
      if (this.lexer.state.inRawBlock) return false
      const pair = flankingPair(src, masked, prev, '~~')
      if (!pair) return false
      return { type: 'del', ...pair, tokens: this.lexer.inlineTokens(pair.text) }
    },
  },
}

// Only a prose image opener reaches this rule. Marked consumes escapes,
// code spans and whole code blocks without tokenizing their contents.
const incompleteImage: MarkedExtension = {
  extensions: [{
    name: 'incompleteImage',
    level: 'inline',
    tokenizer(src) {
      if (!src.startsWith('![') || this.lexer.state.inRawBlock || this.lexer.state.inLink) return
      if (!isIncompleteImage(src)) return
      return { type: 'html', raw: src, text: STREAMING_IMAGE_PLACEHOLDER }
    },
  }],
}

const chatExtensions: MarkedExtension[] = [
  { breaks: true, gfm: true },
  literalSingleTildeExtension,
  markedKatex({ throwOnError: false, nonStandard: true }),
  chatEmphasis,
]

// A stopped or replayed answer must display unfinished image syntax literally.
const chatMarked = new Marked(...chatExtensions)
const streamingChatMarked = new Marked(...chatExtensions, incompleteImage)

/**
 * Hide a trailing list/underline marker that has no content after it yet.
 *
 * While streaming, the moment a nested bullet's dash arrives before its text
 * (`1. **AAAAA**\n   - `), marked reads the lone `-` as a setext underline and
 * renders the previous line as a giant `<h2>`, which collapses back to bold text
 * once the bullet content streams in — a large layout swing. An ordered marker
 * with no content (`text\n1. `) and bare setext underlines (`==`/`--`) cause the
 * same fl/flicker. Dropping the dangling marker line defers it by a token until
 * it is unambiguous; a real list/heading still renders once content follows.
 *
 * A trailing line that is only a number (`…\n1`) is the start of an ordered
 * marker before its `.`/`)` arrives; rendering it shows a bare unstyled "1" that
 * disappears a frame later, so it is hidden too. Because the line must be only
 * the number, in-sentence numbers (`值是 1`) are unaffected.
 */
export function stripTrailingStreamingListMarker(text: string): string {
  if (!text) return text
  return text.replace(/(^|\n)[ \t]*(?:[-*+]|[-=]{2,}|\d{1,9}[.)]?)[ \t]*$/, '$1')
}

const TAIL_TEXT_RE = />([^<>]+)</g

/**
 * Soften the most-recently streamed characters with a trailing fade.
 *
 * While the answer streams, the newest tail text is wrapped in a
 * `stream-fade-tail` span so CSS can fade its trailing edge (the newest words
 * are faint and settle to full color as more text arrives — the "tail reveal"
 * look). Runs on the final HTML so the span is never touched by the markdown
 * parser or sanitizer, and only the innermost last text run is wrapped.
 */
export function applyStreamingTailFade(html: string, tailLength = 24): string {
  if (!html) return html

  // Track the last text run that actually has visible characters. Whitespace-only
  // runs (e.g. the `\n` marked emits between `</li>` and `</ol>`) are skipped so
  // they do not win the "last run" and suppress the fade.
  let lastMatch: RegExpExecArray | null = null
  let match: RegExpExecArray | null
  TAIL_TEXT_RE.lastIndex = 0
  while ((match = TAIL_TEXT_RE.exec(html)) !== null) {
    if (match[1].trim()) lastMatch = match
  }
  if (!lastMatch) return html

  const text = lastMatch[1]

  const textStart = lastMatch.index + 1
  const textEnd = textStart + text.length
  const chars = Array.from(text)
  const tailChars = chars.slice(Math.max(0, chars.length - tailLength))
  const tail = tailChars.join('')
  // Fade only the trailing run, keeping any leading whitespace outside the span.
  const tailTrimmed = tail.replace(/^\s+/, '')
  if (!tailTrimmed) return html
  const head = text.slice(0, text.length - tailTrimmed.length)
  const wrapped = `${head}<span class="stream-fade-tail">${tailTrimmed}</span>`
  return html.slice(0, textStart) + wrapped + html.slice(textEnd)
}

export function createChatMarkdownRenderer(options: ChatMarkdownRendererOptions = {}): Renderer {
  const renderer = new marked.Renderer()

  if (options.imageRenderer) {
    renderer.image = ({ href, title, text }: Tokens.Image) => {
      const imageHref = href || ''
      if (!imageHref.trim()) return ''
      if (options.isValidImageUrl && !options.isValidImageUrl(imageHref)) {
        return options.invalidImageHtml?.(imageHref) ?? ''
      }
      return options.imageRenderer?.({
        href: imageHref,
        title: title || null,
        text: text || '',
      }) ?? ''
    }
  }

  if (options.codeRenderer) {
    renderer.code = options.codeRenderer
  }

  return renderer
}

export function wrapChatMarkdownTables(html: string): string {
  if (!html || !html.includes('<table')) return html
  return html.replace(
    /<table\b[\s\S]*?<\/table>/gi,
    (tableHtml) => `<div class="chat-markdown-table">${tableHtml}</div>`,
  )
}

const STANDALONE_STRONG_PARAGRAPH_RE =
  /<p>\s*<strong>((?:(?!<\/strong>)[\s\S])*?)<\/strong>\s*<\/p>/g

/**
 * Tag paragraphs whose entire content is a single bold run (e.g. a model that
 * emits `**小节标题：**` instead of a real heading) so they can be styled as a
 * subtitle deterministically.
 *
 * This replaces the CSS `p:has(> strong:only-child)` heuristic, which was
 * streaming-unstable: CSS `:only-child` ignores text nodes, so a normal
 * paragraph that momentarily contained exactly one completed `**bold**` run
 * (surrounded by plenty of body text) matched it and gained a large top margin,
 * then lost it once a second bold run finished — a visible spacing jump
 * mid-stream. Matching the whole paragraph content here only fires when the
 * bold run truly is the entire paragraph.
 */
export function markStandaloneStrongParagraphs(html: string): string {
  if (!html || !html.includes('<strong>')) return html
  return html.replace(
    STANDALONE_STRONG_PARAGRAPH_RE,
    (match: string, inner: string, offset: number, full: string) => {
      // A `<p>` that is a list item's content is list text, not a standalone
      // subtitle. Marking it adds a large margin that shifts sibling items when
      // a streamed list flips from tight to loose, so leave list paragraphs to
      // the list's own (zero) margins.
      if (/<li>\s*$/.test(full.slice(0, offset))) return match
      return `<p class="md-strong-title"><strong>${inner}</strong></p>`
    },
  )
}

export function renderChatMarkdown(rawMarkdown: unknown, options: RenderChatMarkdownOptions): string {
  const rawText = typeof rawMarkdown === 'string' ? rawMarkdown : String(rawMarkdown || '')
  if (!rawText.trim()) return ''

  configureMarkedForChatMarkdown()

  const streamingSafeText = options.streaming
    ? stripStreamingMarkerLines(rawText)
    : rawText
  const imageContextSafeText = normalizeLegacyImageContextMarkup(
    streamingSafeText,
    Boolean(options.streaming),
  )
  const citationSafeText = stripIncompleteCitationTag(imageContextSafeText)
  const { text: tagSafe, tags } = preserveCitationTags(citationSafeText)
  const normalizedImageMarkdown = normalizeFullwidthMarkdownImageParentheses(tagSafe)
  // Skill-generated file names routinely contain spaces and parentheses, which
  // marked would split the destination on. Collapse each reference into a
  // single token before parsing.
  const artifactSafe = normalizeSandboxArtifactRefs(normalizedImageMarkdown)
  const mathSafe = preprocessMathDelimiters(artifactSafe)
  const restoredTags = restoreCitationTags(mathSafe, tags)
  const inlineTags = joinCitationTagsToPreviousLine(restoredTags)
  // Run the list-marker guard again after emphasis balancing: closing/hiding a
  // dangling `*`/`**` (the first chars of the next bullet's bold) can re-expose a
  // bare `   - `, which would otherwise flash an empty nested item under the
  // previous line right as the next item starts streaming.
  const balancedInline = options.streaming
    ? stripStreamingMarkerLines(closeDanglingStreamingEmphasis(inlineTags))
    : inlineTags
  const preparedMarkdown = options.prepareMarkdown
    ? options.prepareMarkdown(balancedInline, options.cachedMermaidSvgHtml)
    : balancedInline
  // Convert <kb>/<web>/wiki tags to HTML placeholders before escapeMarkdown so
  // agent sanitizers (e.g. UUID stripping) cannot damage chunk_id attributes.
  const { content: markdownWithPlaceholders, htmlSnippets, rawSnippets } =
    extractCitationHtmlPlaceholders(preparedMarkdown, options.knowledgeReferences)
  const escapedMarkdown = options.escapeMarkdown(markdownWithPlaceholders)
  const parser = options.streaming ? streamingChatMarked : chatMarked
  const html = parser.parse(escapedMarkdown, {
    renderer: options.renderer,
    breaks: true,
    async: false,
    // Restore literal Markdown before the code renderer highlights or escapes
    // it. Only placeholders in prose should become citation HTML afterwards.
    walkTokens: rawSnippets.length ? (token) => {
      if (token.type === 'code' || token.type === 'codespan') {
        token.text = restoreCitationHtmlPlaceholders(token.text, rawSnippets)
        token.raw = restoreCitationHtmlPlaceholders(token.raw, rawSnippets)
        if (token.type === 'code' && token.lang) {
          token.lang = restoreCitationHtmlPlaceholders(token.lang, rawSnippets)
        }
      }
      // Marked concatenates callback results. Avoid accumulating a value per token.
      return []
    } : undefined,
  }) as string
  const restoredHtml = restoreCitationHtmlPlaceholders(html, htmlSnippets)
  const citationHtml = options.collapseStandaloneCitations === false
    ? restoredHtml
    : collapseStandaloneCitationParagraphs(restoredHtml)
  const entityHtml = options.entityLinkLabels
    ? renderWeKnoraEntityLinks(citationHtml, options.entityLinkLabels)
    : citationHtml
  const tableWrappedHtml = wrapChatMarkdownTables(entityHtml)
  const strongTitleHtml = markStandaloneStrongParagraphs(tableWrappedHtml)
  const sanitized = options.sanitizeHtml(strongTitleHtml)
  const withMermaid = options.injectCachedMermaidSvg
    ? options.injectCachedMermaidSvg(sanitized, options.cachedMermaidSvgHtml)
    : sanitized
  return options.streaming ? applyStreamingTailFade(withMermaid) : withMermaid
}
