import assert from 'node:assert/strict'
import test from 'node:test'
import { DOMParser } from '@xmldom/xmldom'
import { Marked } from 'marked'

import {
  isSafePreviewImageHref,
  renderDocumentPreviewMarkdown,
} from './documentPreviewMarkdown.ts'
import { applyDocumentPreviewImageAttributes } from './security.ts'

test('preview Markdown keeps native lazy image attributes', () => {
  const html = renderDocumentPreviewMarkdown('![test](https://example.com/test.png)', value => value)

  assert.match(html, /src="https:\/\/example.com\/test.png"/)
  assert.match(html, /loading="lazy"/)
  assert.match(html, /decoding="async"/)
  assert.match(html, /fetchpriority="low"/)
})

test('preview Markdown keeps data URI images used by document parsers', () => {
  const html = renderDocumentPreviewMarkdown(
    '![chart](data:image/png;base64,AAAA)',
    value => value,
  )

  assert.match(html, /src="data:image\/png;base64,AAAA"/)
  assert.match(html, /loading="lazy"/)
})

test('preview Markdown keeps relative and protocol-relative images', () => {
  const relative = renderDocumentPreviewMarkdown('![rel](images/a.png)', value => value)
  const protocolRelative = renderDocumentPreviewMarkdown(
    '![cdn](//cdn.example.com/a.png)',
    value => value,
  )

  assert.match(relative, /src="images\/a.png"/)
  assert.match(protocolRelative, /src="\/\/cdn.example.com\/a.png"/)
})

test('preview Markdown drops javascript image URLs', () => {
  const html = renderDocumentPreviewMarkdown('![x](javascript:alert(1))', value => value)

  assert.doesNotMatch(html, /javascript:/i)
  assert.doesNotMatch(html, /<img/i)
})

test('isSafePreviewImageHref matches the shared DOMPurify image URI policy', () => {
  assert.equal(isSafePreviewImageHref('https://example.com/a.png'), true)
  assert.equal(isSafePreviewImageHref('data:image/png;base64,AAAA'), true)
  assert.equal(isSafePreviewImageHref('resource://AbCdEfGhIjKlMnOpQrStUv'), true)
  assert.equal(isSafePreviewImageHref('/files/a.png'), true)
  assert.equal(isSafePreviewImageHref('images/a.png'), true)
  assert.equal(isSafePreviewImageHref('//cdn.example.com/a.png'), true)
  assert.equal(isSafePreviewImageHref('javascript:alert(1)'), false)
  assert.equal(isSafePreviewImageHref('data:text/html,<script>alert(1)</script>'), false)
  assert.equal(isSafePreviewImageHref('#fragment'), false)
})

test('preview Markdown keeps the marked-katex extension when using an image renderer', () => {
  const html = renderDocumentPreviewMarkdown('公式 $E = mc^2$', value => value)

  assert.match(html, /katex/)
})

test('preview Markdown skips highlightAuto on huge unlabeled fences', () => {
  const source = 'a'.repeat(40_000)
  const html = renderDocumentPreviewMarkdown('```\n' + source + '\n```', value => value)

  assert.match(html, /<pre><code class="hljs">/)
  assert.equal(html.includes(`>${source}<`), true)
  assert.doesNotMatch(html, /hljs-/)
})

test('preview Markdown marks only Mermaid fences and escapes their diagram source', () => {
  const markdown = [
    'Intro',
    '',
    '```Mermaid title="Process"',
    'flowchart LR',
    '  A["Left & right<br>Next"] --> B[Done]',
    '```',
    '',
    '```text',
    'flowchart LR',
    '```',
  ].join('\n')
  const html = renderDocumentPreviewMarkdown(markdown, value => value, { renderMermaid: true })

  assert.match(html, /<p>Intro<\/p>/)
  assert.equal(html.match(/data-preview-mermaid/g)?.length, 1)
  assert.match(html, /<pre data-preview-mermaid><code class="hljs">flowchart LR\n/)
  assert.match(html, /Left &amp; right&lt;br&gt;Next/)
  assert.doesNotMatch(html, /<br>Next/)
  assert.match(html, /<pre><code class="hljs">/)
  assert.doesNotMatch(renderDocumentPreviewMarkdown(markdown, value => value), /data-preview-mermaid/)
})

test('raw HTML images cannot override preview loading attributes', () => {
  const attributes = new Map([
    ['alt', 'score > 90'],
    ['title', 'A > B'],
    ['loading', 'eager'],
    ['fetchpriority', 'high'],
  ])
  const image = {
    tagName: 'IMG',
    setAttribute: (name: string, value: string) => attributes.set(name, value),
  }
  applyDocumentPreviewImageAttributes(image as unknown as Node)
  assert.equal(attributes.get('alt'), 'score > 90')
  assert.equal(attributes.get('title'), 'A > B')
  assert.equal(attributes.get('loading'), 'lazy')
  assert.equal(attributes.get('decoding'), 'async')
  assert.equal(attributes.get('fetchpriority'), 'low')
})

// GFM task lists must survive the preview pipeline as sanitizer-safe spans:
// marked's default <input type="checkbox"> is stripped by the DOMPurify tag
// allowlist, which degraded "- [x] 任务" to a plain bullet.
test('task list items render styled checkbox spans, checked and unchecked', () => {
  const html = renderDocumentPreviewMarkdown(
    '- [x] 任务1\n\n- [ ] 任务2\n',
    value => value,
  )

  assert.match(html, /<span class="task-checkbox checked"><\/span>任务1/)
  assert.match(html, /<span class="task-checkbox"><\/span>任务2/)
  assert.ok(!html.includes('<input'), 'no raw checkbox input may be emitted')
})

test('plain bullets are not affected by the task checkbox override', () => {
  const html = renderDocumentPreviewMarkdown('- 普通项\n', value => value)

  assert.match(html, /<li>普通项<\/li>/)
  assert.ok(!html.includes('task-checkbox'))
})


test('preview math leaves code literals and Mermaid source unchanged', async t => {
  const tick = String.fromCharCode(96)
  const fence = tick.repeat(3)
  const code = 'const pattern = /\\(hello\\)/; // \\[A-Z\\]'
  const cases: [string, string, string][] = [
    ['backtick fence', fence + 'js\n' + code + '\n' + fence, code],
    ['long fence', tick.repeat(4) + '\n' + fence + '\n' + code + '\n' + tick.repeat(4), fence + '\n' + code],
    ['tilde fence', '~~~\n' + code + '\n~~~', code],
    ['indented code', '    ' + code, code],
    ['inline code', tick + code + tick, code],
    ['multiple-backtick code span', tick.repeat(2) + ' a' + tick + '\\(hello\\) ' + tick.repeat(2), 'a' + tick + '\\(hello\\)'],
    ['list code', '- item\n\n  ' + fence + '\n  ' + code + '\n  ' + fence, code],
    ['quoted code', '> ' + fence + '\n> ' + code + '\n> ' + fence, code],
    ['unfinished fence', fence + '\n' + code, code],
    ['raw HTML block', '<pre><code>' + code + '</code></pre>', code],
    ['Mermaid', fence + 'mermaid\nflowchart LR\nA["\\(literal\\)"] --> B\n' + fence, 'flowchart LR\nA["\\(literal\\)"] --> B'],
  ]
  for (const [name, markdown, expected] of cases) {
    await t.test(name, () => {
      const html = renderDocumentPreviewMarkdown(markdown, value => value, { renderMermaid: true })
      const dom = new DOMParser().parseFromString('<body>' + html + '</body>', 'text/html')
      assert.equal(dom.getElementsByTagName('code')[0]?.textContent, expected)
      assert.doesNotMatch(html, /class="katex/)
    })
  }
})

test('preview math keeps ordinary formulas, native HTML escapes, and URL destinations', () => {
  for (const source of [
    '\\(a+b\\)', '\\[x^2\\]', '\\[\nx^2\n\\]', '\\(\nx^2\n\\)',
    '$a+b$', '$$\nx^2\n$$',
    '\\[\r\nx^2\r\n\\]', '\\(\r\na+b\r\n\\)',
    '- Formula \\(a+b\\)', '> Formula \\[x^2\\]',
    '- \\[\n  x^2\n  \\]', '> \\(\n> a+b\n> \\)',
  ]) {
    assert.match(renderDocumentPreviewMarkdown(source, value => value), /class="katex/)
  }
  const htmlCode = '<code>/\\(literal\\)/</code>'
  assert.equal(
    renderDocumentPreviewMarkdown(htmlCode, value => value),
    new Marked({ breaks: true, gfm: true }).parse(htmlCode),
  )
  const destinations = renderDocumentPreviewMarkdown(
    '[label](https://example.com/\\(literal\\)) ![image](https://example.com/\\[literal\\].png)',
    value => value,
  )
  const dom = new DOMParser().parseFromString('<body>' + destinations + '</body>', 'text/html')
  assert.equal(dom.getElementsByTagName('a')[0]?.getAttribute('href'), 'https://example.com/(literal)')
  assert.equal(dom.getElementsByTagName('img')[0]?.getAttribute('src'), 'https://example.com/[literal].png')
  const tick = String.fromCharCode(96)
  const mixed = renderDocumentPreviewMarkdown(tick + '\\(literal\\)' + tick + ' and \\(x^2\\)', value => value)
  assert.match(mixed, /<code>\\\(literal\\\)<\/code>/)
  assert.match(mixed, /class="katex/)
})
