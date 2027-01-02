import JSZip from 'jszip'

const HEX_CODEPOINT_RE = /^[0-9a-fA-F]{1,6}$/
const SAFE_FONT_RE = /[^A-Za-z0-9 _,-]/g

/**
 * Sanitize OOXML before handing a .docx archive to docx-preview.
 *
 * docx-preview@0.4.x interpolates `<w:sym w:char="...">` verbatim into
 * `span.innerHTML = '&#x' + elem.char + ';'`, which allows crafted DOCX XML to
 * execute arbitrary HTML/JS during `renderAsync` before any post-render DOM
 * sanitizer can run. Validating `<w:sym>` attributes and stripping `<w:altChunk>`
 * at the XML layer neutralizes the sink before parsing.
 */
export function sanitizeDocxXml(xml: string): string {
  // Strip any altChunk elements as defense-in-depth alongside renderAltChunks: false.
  let cleaned = xml
    .replace(/<(?:\w+:)?altChunk\b[^>]*\/>/gi, '')
    .replace(/<(?:\w+:)?altChunk\b[^>]*>[\s\S]*?<\/(?:\w+:)?altChunk>/gi, '')

  // Sanitize <w:sym ...> (or unprefixed <sym ...>) char and font attributes.
  cleaned = cleaned.replace(/<((?:\w+:)?sym)\b([^>]*?)(\/?)>/gi, (_full, tag: string, attrs: string, slash: string) => {
    const safeAttrs = attrs
      .replace(
        /(\s(?:\w+:)?char\s*=\s*)(["'])([\s\S]*?)\2/gi,
        (_m: string, prefix: string, quote: string, val: string) => {
          const trimmed = val.trim()
          const safeVal = HEX_CODEPOINT_RE.test(trimmed) ? trimmed : '003F'
          return `${prefix}${quote}${safeVal}${quote}`
        },
      )
      .replace(
        /(\s(?:\w+:)?font\s*=\s*)(["'])([\s\S]*?)\2/gi,
        (_m: string, prefix: string, quote: string, val: string) => {
          const safeFont = val.replace(SAFE_FONT_RE, '').slice(0, 64)
          return `${prefix}${quote}${safeFont}${quote}`
        },
      )
    return `<${tag}${safeAttrs}${slash}>`
  })

  return cleaned
}

/**
 * Produce a sanitized copy of a DOCX Blob with dangerous OOXML constructs
 * neutralized before rendering with docx-preview.
 */
export async function sanitizeDocxBlob(blob: Blob): Promise<Blob> {
  const zip = await JSZip.loadAsync(await blob.arrayBuffer())
  const xmlPaths = Object.keys(zip.files).filter((name) => {
    const entry = zip.files[name]
    return !entry.dir && name.toLowerCase().endsWith('.xml')
  })

  await Promise.all(
    xmlPaths.map(async (name) => {
      const original = await zip.files[name].async('string')
      const sanitized = sanitizeDocxXml(original)
      if (sanitized !== original) {
        zip.file(name, sanitized)
      }
    }),
  )

  const buf = await zip.generateAsync({ type: 'arraybuffer' })
  return new Blob([buf], {
    type: blob.type || 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  })
}

/**
 * Post-render defense-in-depth DOM cleanup on the docx-preview output container.
 */
export function sanitizeRenderedDocxContainer(container: HTMLElement): void {
  for (const el of container.querySelectorAll('script, iframe, object, embed, foreignObject, base, meta')) {
    el.remove()
  }

  // Strip @import and external network url(...) from DOCX-generated <style> blocks.
  for (const styleEl of container.querySelectorAll('style')) {
    const css = styleEl.textContent || ''
    styleEl.textContent = css
      .replace(/@import\b[^;]*;?/gi, '')
      .replace(/url\s*\(\s*(['"]?)\s*(?:https?:|\/\/)[^)]*\)/gi, 'none')
  }

  for (const el of container.querySelectorAll('*')) {
    for (const attr of Array.from(el.attributes)) {
      const lower = attr.name.toLowerCase()
      if (lower.startsWith('on') || lower === 'srcdoc') {
        el.removeAttribute(attr.name)
        continue
      }
      if (lower === 'id' && attr.value && !attr.value.startsWith('docx-bm-')) {
        // Prefix DOCX bookmark IDs to prevent DOM clobbering against host globals.
        el.setAttribute('id', `docx-bm-${attr.value}`)
      }
    }
  }

  // DOCX relationships supply link destinations outside the Markdown sanitizer.
  for (const link of container.querySelectorAll<HTMLAnchorElement>('a[href]')) {
    const rawHref = link.getAttribute('href') || ''
    if (rawHref.startsWith('#')) continue
    if (!['https:', 'http:', 'mailto:'].includes(link.protocol)) {
      link.removeAttribute('href')
    } else {
      link.setAttribute('rel', 'noopener noreferrer')
    }
  }
}
