import assert from 'node:assert/strict'
import test from 'node:test'

import { documentPreviewDomPurifyConfig, protectProviderImageSrcInHTML, safeMarkdownToHTML } from './security.ts'

test('protectProviderImageSrcInHTML uses a placeholder src for provider images', () => {
  const html = '<p><img alt="preview" src="local://10000/exports/a.jpg"></p>'
  const sanitized = protectProviderImageSrcInHTML(html)
  const renderedSrc = sanitized.match(/<img[^>]*\ssrc="([^"]+)"/)?.[1]

  assert.match(renderedSrc || '', /^data:image\/gif;base64,/)
  assert.match(sanitized, /data-protected-src="local:\/\/10000\/exports\/a\.jpg"/)
})

test('protectProviderImageSrcInHTML uses a placeholder src for storage-backend images', () => {
  const html =
    '<p><img alt="preview" src="storage://c0d93536-702c-4977-aa5e-fe670073c3cb/local://10000/exports/a.png"></p>'
  const sanitized = protectProviderImageSrcInHTML(html)
  const renderedSrc = sanitized.match(/<img[^>]*\ssrc="([^"]+)"/)?.[1]

  assert.match(renderedSrc || '', /^data:image\/gif;base64,/)
  assert.match(
    sanitized,
    /data-protected-src="storage:\/\/c0d93536-702c-4977-aa5e-fe670073c3cb\/local:\/\/10000\/exports\/a\.png"/,
  )
})

test('protectProviderImageSrcInHTML uses a placeholder src for resource references', () => {
  const html = '<p><img alt="preview" src="resource://AbCdEfGhIjKlMnOpQrStUv"></p>'
  const sanitized = protectProviderImageSrcInHTML(html)
  const renderedSrc = sanitized.match(/<img[^>]*\ssrc="([^"]+)"/)?.[1]

  assert.match(renderedSrc || '', /^data:image\/gif;base64,/)
  assert.match(
    sanitized,
    /data-protected-src="resource:\/\/AbCdEfGhIjKlMnOpQrStUv"/,
  )
})

test('document preview sanitizer keeps target on links alongside image attributes', () => {
  // USE_PROFILES replaces ALLOWED_ATTR, so target must come from ADD_ATTR or
  // the hook-added target="_blank" is stripped again.
  for (const attr of ['target', 'loading', 'decoding', 'fetchpriority']) {
    assert.ok(documentPreviewDomPurifyConfig.ADD_ATTR.includes(attr), attr)
  }
})

test('safeMarkdownToHTML keeps dangerous-tag examples inside fenced code blocks', () => {
  const markdown = [
    '嵌入视频：',
    '',
    '```html',
    '<iframe width="560" src="https://www.youtube.com/embed/abc" allowfullscreen></iframe>',
    '```',
    '',
    '```html',
    '<script async src="https://example.com/gtag.js"></script>',
    '```',
    '',
    '```html',
    '<object data="a.pdf"><embed src="a.pdf" /></object>',
    '```',
  ].join('\n')
  const result = safeMarkdownToHTML(markdown)

  assert.ok(result.includes('<iframe width="560"'))
  assert.ok(result.includes('</iframe>'))
  assert.ok(result.includes('<script async src="https://example.com/gtag.js"></script>'))
  assert.ok(result.includes('<object data="a.pdf">'))
  assert.ok(result.includes('<embed src="a.pdf" />'))
})

test('safeMarkdownToHTML keeps dangerous-tag examples inside inline code', () => {
  const markdown = '用 `<script src="app.js"></script>` 或 `<iframe src="https://example.com/w"></iframe>` 引入。'
  const result = safeMarkdownToHTML(markdown)

  assert.ok(result.includes('`<script src="app.js"></script>`'))
  assert.ok(result.includes('`<iframe src="https://example.com/w"></iframe>`'))
})

test('safeMarkdownToHTML treats an unclosed streaming fence as code to the end', () => {
  // CommonMark: an unclosed fenced block runs to the end of the document, so a
  // half-streamed code example must not be stripped mid-stream either.
  const markdown = '示例：\n\n```html\n<iframe src="https://www.youtube.com/embed/abc"></iframe>'
  const result = safeMarkdownToHTML(markdown)

  assert.ok(result.includes('<iframe src="https://www.youtube.com/embed/abc"></iframe>'))
})

test('safeMarkdownToHTML still strips bare dangerous tags outside code', () => {
  const markdown = '正常回答。<script>alert("xss")</script>中间<iframe src="https://evil.example"></iframe>结尾。'
  const result = safeMarkdownToHTML(markdown)

  assert.ok(!result.includes('<script>'))
  assert.ok(!result.includes('<iframe'))
  assert.ok(result.includes('正常回答。'))
  assert.ok(result.includes('结尾。'))
})
