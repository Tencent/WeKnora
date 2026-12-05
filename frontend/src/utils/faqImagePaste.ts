function imageURL(value: string | null): string | undefined {
  if (!value) return undefined
  try {
    const url = new URL(value)
    if (url.protocol === 'http:' || url.protocol === 'https:') return url.href
  } catch { /* Relative, local and embedded images cannot be retained as linked images. */ }
  return undefined
}

const escapeText = (value: string) => value.replace(/[\\`*_[\]~<>]/g, '\\$&')

// Convert only a paste containing linked images. Ordinary text/HTML pastes
// keep the textarea's native behavior; this is not a general rich-text editor.
export function faqImagePasteMarkdown(document: Document): string | undefined {
  if (!Array.from(document.getElementsByTagName('img')).some(img => imageURL(img.getAttribute('src')))) {
    return undefined
  }
  function visit(node: Node): string {
    if (node.nodeType === 3) return escapeText(node.nodeValue || '')
    if (node.nodeType !== 1) return ''
    const element = node as Element
    const tag = element.tagName.toLowerCase()
    if (['script', 'style', 'noscript', 'iframe', 'object', 'svg'].includes(tag)) return ''
    if (tag === 'br') return '\n'
    if (tag === 'img') {
      const url = imageURL(element.getAttribute('src'))
      const alt = escapeText((element.getAttribute('alt') || '').replace(/[\r\n]+/g, ' '))
      return url ? `\n\n![${alt}](<${url}>)\n\n` : alt
    }
    const content = Array.from(element.childNodes).map(visit).join('')
    return /^(p|div|li|ul|ol|blockquote|tr|td|th|h[1-6])$/.test(tag) ? `${content}\n` : content
  }
  const root = document.body || document.documentElement
  return visit(root).replace(/\n{3,}/g, '\n\n').trim()
}
