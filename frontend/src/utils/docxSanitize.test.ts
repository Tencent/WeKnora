import assert from 'node:assert/strict'
import test from 'node:test'
import JSZip from 'jszip'
import { sanitizeDocxBlob, sanitizeDocxXml } from './docxSanitize.ts'

test('sanitizeDocxXml neutralizes non-hex w:sym char attributes (docx-preview renderSymbol XSS)', () => {
  const crafted =
    '<w:document><w:body><w:p><w:r>' +
    '<w:sym w:font="Wingdings;background:url(x)" w:char="41;&lt;img src=x onerror=alert(1)&gt;"/>' +
    '<w:sym w:font="Symbol" w:char="00A9"/>' +
    '<w:altChunk r:id="rId9"/>' +
    '</w:r></w:p></w:body></w:document>'

  const cleaned = sanitizeDocxXml(crafted)
  assert.doesNotMatch(cleaned, /onerror/i)
  assert.doesNotMatch(cleaned, /altChunk/i)
  assert.match(cleaned, /w:char="003F"/)
  assert.match(cleaned, /w:char="00A9"/)
  assert.match(cleaned, /w:font="Wingdingsbackgroundurlx"/)
})

test('sanitizeDocxBlob cleans XML parts inside a .docx ZIP archive', async () => {
  const zip = new JSZip()
  zip.file(
    'word/document.xml',
    '<w:document><w:body><w:p><w:r><w:sym w:font="Symbol" w:char="41;&lt;svg onload=alert(1)&gt;"/></w:r></w:p></w:body></w:document>',
  )
  const rawBuf = await zip.generateAsync({ type: 'arraybuffer' })
  const rawBlob = new Blob([rawBuf])

  const cleanBlob = await sanitizeDocxBlob(rawBlob)
  const cleanZip = await JSZip.loadAsync(await cleanBlob.arrayBuffer())
  const docXml = await cleanZip.file('word/document.xml')!.async('string')

  assert.doesNotMatch(docXml, /onload/i)
  assert.match(docXml, /w:char="003F"/)
})
