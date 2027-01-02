// Convert the \(...\) and \[...\] math delimiters that generated content
// commonly uses into the $...$ / $$...$$ forms understood by
// marked-katex-extension.
//
// Fenced and inline code are left untouched: delimiters inside code samples
// (for example `find . \( -name '*.go' \)` or `\(\d+\)`) are part of the
// command or pattern and must stay copyable.
const MARKDOWN_CODE_RE = /(```[\s\S]*?```|~~~[\s\S]*?~~~|`[^`\n]*`)/g

function convertMathDelimiters(segment: string): string {
  return segment
    .replace(/\\\[([\s\S]*?)\\\]/g, '$$$$$1$$$$')
    .replace(/\\\(([\s\S]*?)\\\)/g, '$$$1$$')
}

export function preprocessMathDelimiters(rawText: string): string {
  if (!rawText || typeof rawText !== 'string') return ''
  return rawText
    .split(MARKDOWN_CODE_RE)
    .map((part, index) => (index % 2 === 1 ? part : convertMathDelimiters(part)))
    .join('')
}
