/** Plain text for compact search previews; highlighting escapes the result. */
export function searchSnippet(content: string): string {
  return Array.from((content || '')
    .replace(/<\/?(?:p|div|span|table|tbody|thead|tr|td|th|br|h[1-6]|ul|ol|li|strong|em|b|i|a|img|pre|code|blockquote|hr)\b[^>]*>/gi, ' ')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/(?:^|\n)\s{0,3}#{1,6}\s+/g, ' ')
    .replace(/&nbsp;|&#160;/gi, ' ')
    .replace(/&quot;/gi, '"').replace(/&#39;/gi, "'")
    .replace(/&lt;/gi, '<').replace(/&gt;/gi, '>').replace(/&amp;/gi, '&')
    .replace(/\s+/g, ' ').trim()).slice(0, 500).join('')
}
