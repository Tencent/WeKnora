/**
 * Display cleanup for agent answers and thinking text.
 *
 * Agent prose can echo internal identifiers that mean nothing to the reader:
 * tool names such as `web_search`, `chunk_id:` labels and record UUIDs. They
 * are replaced with display labels or dropped. Code is shown as written: a
 * fenced block or an inline code span is literal text, so `main()`,
 * `uuid.uuid4()` or a function named `read_file` inside it stay unchanged.
 */

const UUID_RE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi
const ID_LABEL_RE = /\b(knowledge_base_id|knowledge_id|chunk_id|knowledge_base_ids)\s*[:=]\s*/gi
const MCP_TOOL_NAME_RE = /\bmcp_([a-z0-9_]+)/g

// An unclosed fence counts as code up to the end of the text, so a block that
// is still streaming is not rewritten before its closing fence arrives.
const MARKDOWN_CODE_RE = /(```[\s\S]*?(?:```|$)|~~~[\s\S]*?(?:~~~|$)|`[^`\n]*`)/g

// Stands in for removed identifiers until the brackets they leave are cleared.
const REMOVED = ''
const BRACKETS_AROUND_REMOVED_RE = /\(\s*[\s]*\)/g

const toolNamePatterns = new Map<string, RegExp>()

function toolNamePattern(name: string): RegExp {
  let pattern = toolNamePatterns.get(name)
  if (!pattern) {
    // Whole identifiers only: `shell_exec` must not rewrite the front of
    // `shell_exec_async` or of a user's `my_web_search_tool`.
    pattern = new RegExp(`(?<![A-Za-z0-9_])${name}(?![A-Za-z0-9_])`, 'g')
    toolNamePatterns.set(name, pattern)
  }
  return pattern
}

function sanitizeProse(
  text: string,
  toolNameKeys: Readonly<Record<string, string>>,
  translate: (key: string) => string,
): string {
  let result = text
  // This runs on every streamed frame, so only pay for the i18n lookup on
  // names that occur. Plain prose mentions none of the tool names.
  for (const [name, key] of Object.entries(toolNameKeys)) {
    // A plain word such as "thinking" is ordinary prose, not a tool identifier.
    if (!name.includes('_') || !result.includes(name)) continue
    result = result.replace(toolNamePattern(name), () => translate(key))
  }
  result = result.replace(MCP_TOOL_NAME_RE, (_match, rest: string) =>
    rest.split('_').map((p) => p.charAt(0).toUpperCase() + p.slice(1)).join(' '),
  )
  return result.replace(ID_LABEL_RE, REMOVED).replace(UUID_RE, REMOVED)
}

/** An inline code span that only shows an internal identifier, e.g. `chunk_id: <uuid>`. */
function isIdentifierOnlyCodeSpan(code: string): boolean {
  if (code.startsWith('```') || code.startsWith('~~~')) return false
  return code.slice(1, -1).replace(ID_LABEL_RE, '').replace(UUID_RE, '').trim() === ''
}

export function sanitizeAgentDisplayText(
  text: string,
  toolNameKeys: Readonly<Record<string, string>>,
  translate: (key: string) => string,
): string {
  if (!text) return text
  const parts = text.split(MARKDOWN_CODE_RE)
  for (let i = 0; i < parts.length; i++) {
    if (i % 2 === 0) {
      parts[i] = sanitizeProse(parts[i], toolNameKeys, translate)
    } else if (isIdentifierOnlyCodeSpan(parts[i])) {
      parts[i] = REMOVED
    }
  }
  // Clear the brackets a removed identifier leaves behind, as in
  // "(chunk_id: …)", but keep brackets the text wrote itself, as in "init()".
  return parts.join('').replace(BRACKETS_AROUND_REMOVED_RE, '').replaceAll(REMOVED, '')
}
