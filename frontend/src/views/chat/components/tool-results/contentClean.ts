/**
 * Strip ingestion noise from chunk text before display: YAML frontmatter,
 * markdown footnote reference markers (e.g. `^(\[4\])`, `[^4]`, `[4]`) and
 * stray backslash escapes. Keeps human-readable prose intact.
 */
const FRONT_MATTER_RE = /^\uFEFF?\s*---[ \t]*\r?\n([\s\S]*?)\r?\n---[ \t]*(?:\r?\n|$)\s*/;
const YAML_KEY_LINE_RE = /^[\w.-]+[ \t]*:/;
/** A blank line, a `key: value` pair, a `- item`, or an indented continuation. */
const YAML_LINE_RE = /^(?:\s*|[\w.-]+[ \t]*:.*|[ \t]*-[ \t].*|[ \t]+\S.*)$/;

/**
 * Whether the text between two `---` lines is YAML front matter. A chunk can
 * also start with a Markdown horizontal rule and contain another one, and the
 * section between them is content.
 */
function isYamlBlock(body: string): boolean {
  const lines = body.split(/\r?\n/);
  return (
    lines.some((line) => YAML_KEY_LINE_RE.test(line)) &&
    lines.every((line) => YAML_LINE_RE.test(line))
  );
}

function stripNoise(text: string): string {
  let s = text || '';

  // Leading YAML frontmatter block: --- ... ---
  s = s.replace(FRONT_MATTER_RE, (block, body: string) => (isYamlBlock(body) ? '' : block));

  // Inline frontmatter leftovers dragged into a single-line snippet
  s = s.replace(
    /-{2,}\s*((?:title|author|url|date|tags?|description)\s*:[\s\S]*?)-{2,}/gi,
    ' ',
  );

  // Footnote / citation markers: ^(\[4\]) / ^[4] / [^4] / [4]. A bracket that a
  // number follows directly is the year of a document number (财税[2016]36号).
  s = s.replace(/\^?\(?\s*\\?\[\s*\^?\d+\s*\\?\](?!\d|第\s*\d)\s*\)?/g, '');

  // Unescape common markdown backslash escapes
  s = s.replace(/\\([\\[\]()*_#`~\-+.!>])/g, '$1');

  return s;
}

/** Clean multi-line content for full display, preserving paragraph breaks. */
export function cleanContent(text: string): string {
  return stripNoise(text)
    .replace(/[ \t]+\n/g, '\n')
    .replace(/\n{3,}/g, '\n\n')
    .trim();
}

/** Clean a snippet down to a single, whitespace-collapsed line. */
export function cleanSnippet(text: string): string {
  return stripNoise(text).replace(/\s+/g, ' ').trim();
}
