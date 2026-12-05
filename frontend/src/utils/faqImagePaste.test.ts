import assert from 'node:assert/strict'
import test from 'node:test'
import { DOMParser } from '@xmldom/xmldom'
import { renderDocumentPreviewMarkdown } from './documentPreviewMarkdown.ts'
import { faqImagePasteMarkdown } from './faqImagePaste.ts'

function paste(html: string) {
  const doc = new DOMParser().parseFromString(`<html><body>${html}</body></html>`, 'text/html')
  Object.assign(doc, { body: doc.getElementsByTagName('body')[0] })
  return faqImagePasteMarkdown(doc as unknown as Document)
}

test('copied text and multiple linked images keep their order in the stored Markdown answer', () => {
  const value = paste('<p>First step</p><img src="https://example.com/one.png" alt="First"/>' +
    '<p>Second step</p><img src="https://example.com/two.png" alt="Second"/>')!
  assert.equal(value, 'First step\n\n![First](<https://example.com/one.png>)\n\n' +
    'Second step\n\n![Second](<https://example.com/two.png>)')
  const saved = JSON.parse(JSON.stringify({ answers: [value] }))
  const html = renderDocumentPreviewMarkdown(saved.answers[0], value => value)
  assert.equal((html.match(/<img /g) || []).length, 2)
  assert.ok(html.indexOf('First step') < html.indexOf('one.png'))
  assert.ok(html.indexOf('one.png') < html.indexOf('Second step'))
  assert.ok(html.indexOf('Second step') < html.indexOf('two.png'))
})

test('plain text and HTML without linked images retain native textarea pasting', () => {
  assert.equal(paste('<p>**literal text**</p>'), undefined)
})

for (const src of ['javascript:alert(1)', 'data:image/png;base64,AAAA', 'file:///a.png', 'blob:local', '/image.png']) {
  test(`${src.split(':')[0]} images are not converted into retained links`, () => {
    assert.equal(paste(`<p>Text</p><img src="${src}"/>`), undefined)
  })
}

test('HTML attributes and scripts are not carried into image Markdown or its preview', () => {
  const value = paste('<p>**literal** &lt;button&gt;</p><script>alert(1)</script>' +
    '<img src="https://example.com/image(a).png" alt="[label]" onerror="alert(2)"/>' +
    '<img src="javascript:alert(3)" alt="unsafe"/>')!
  assert.ok(value.includes('\\*\\*literal\\*\\*'))
  assert.ok(value.includes('![\\[label\\]](<https://example.com/image(a).png>)'))
  const html = renderDocumentPreviewMarkdown(value, value => value)
  assert.equal((html.match(/<img /g) || []).length, 1)
  assert.doesNotMatch(html, /<script|onerror|javascript:|alert\(/)
  assert.match(html, /&lt;button&gt;/)
})

test('line breaks and nested text are kept around an image with an encoded URL', () => {
  const value = paste('<div>Line 1<br/>Line <b>2</b></div><img src="https://example.com/a b.png"/>')!
  assert.ok(value.startsWith('Line 1\nLine 2\n\n'))
  assert.ok(value.includes('https://example.com/a%20b.png'))
})
