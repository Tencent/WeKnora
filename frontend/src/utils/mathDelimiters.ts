// Convert the \(...\) and \[...\] math delimiters that generated content
// commonly uses into the $...$ / $$...$$ forms understood by
// marked-katex-extension.
export function preprocessMathDelimiters(rawText: string): string {
  if (!rawText || typeof rawText !== 'string') return ''
  return rawText
    .replace(/\\\[([\s\S]*?)\\\]/g, '$$$$$1$$$$')
    .replace(/\\\(([\s\S]*?)\\\)/g, '$$$1$$')
}
