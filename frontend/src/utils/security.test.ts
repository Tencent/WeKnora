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

test('safeMarkdownToHTML matches closing fences by marker length', () => {
  // A four-backtick fence may contain three-backtick fences as content. Ending
  // the outer block at the inner ``` would expose the sample to stripping.
  const markdown = ['````markdown', '```html', '<iframe src="https://example.com"></iframe>', '```', '````'].join('\n')
  const result = safeMarkdownToHTML(markdown)

  assert.strictEqual(result, markdown)
})

test('safeMarkdownToHTML matches inline code by opening backtick run length', () => {
  // ``…`` is one inline code span, not an empty span plus loose prose: the
  // shorter opening run must not consume the delimiters of the longer pair.
  const markdown = '示例 ``<iframe src="a"></iframe>`` 与 ```<embed src="b">``` 结尾。'
  const result = safeMarkdownToHTML(markdown)

  assert.strictEqual(result, markdown)
})

test('safeMarkdownToHTML does not let an unmatched backtick expose following prose tags', () => {
  const markdown = '落单 ` 反引号后 <script>alert("xss")</script> 仍要剥。'
  const result = safeMarkdownToHTML(markdown)

  assert.ok(!result.includes('<script>'))
  assert.ok(result.includes('仍要剥。'))
})

test('safeMarkdownToHTML accepts a longer closing fence and tilde fences', () => {
  const longerClose = ['````html', '<iframe src="a"></iframe>', '`````'].join('\n')
  const tildeFence = ['~~~html', '<object data="a.pdf"></object>', '~~~'].join('\n')

  assert.strictEqual(safeMarkdownToHTML(longerClose), longerClose)
  assert.strictEqual(safeMarkdownToHTML(tildeFence), tildeFence)
})

test('safeMarkdownToHTML does not treat fences inside HTML blocks as code', () => {
  // marked passes an HTML block through verbatim, so backticks inside it have no
  // code meaning and a bare <script> there reaches the DOM. Skipping it as a code
  // segment would strip less than main did.
  const cases = [
    '<div>\n```\n<script>alert("xss")</script>\n```\n</div>',
    '<table>\n```\n<iframe src="https://evil.example"></iframe>\n```',
    '<pre>\n```\n<object data="a.pdf"></object>\n```',
    '<!--\n```\n<script>alert("xss")</script>\n```\n-->',
  ]

  for (const markdown of cases) {
    const result = safeMarkdownToHTML(markdown)
    assert.ok(!/<(?:script|iframe|object|embed)\b/i.test(result), markdown)
  }
})

test('safeMarkdownToHTML keeps a real fence that follows an inline HTML line', () => {
  // <b>…</b> is inline HTML, so the paragraph still ends and the fence is code.
  const markdown = '<b>bold</b> 说明\n\n```html\n<iframe src="https://example.com/embed/ok"></iframe>\n```'
  const result = safeMarkdownToHTML(markdown)

  assert.strictEqual(result, markdown)
})

test('safeMarkdownToHTML keeps fences nested in list items and blockquotes', () => {
  // Skill files commonly show fenced samples inside lists and quotes; marked renders
  // those as <pre><code>, so the sample tags are escaped and must not be stripped.
  const cases = [
    '- 项\n\n  ```html\n  <iframe src="https://example.com/embed/a"></iframe>\n  ```',
    '- 项\n\n    ```html\n    <iframe src="https://example.com/embed/a"></iframe>\n    ```',
    '> ```html\n> <iframe src="https://example.com/embed/a"></iframe>\n> ```',
    '- a\n  - b\n\n    ```html\n    <iframe src="https://example.com/embed/a"></iframe>\n    ```',
    '> - 项\n>\n>   ```html\n>   <iframe src="https://example.com/embed/a"></iframe>\n>   ```',
  ]

  for (const markdown of cases) {
    assert.strictEqual(safeMarkdownToHTML(markdown), markdown)
  }
})

test('safeMarkdownToHTML does not let a container fence swallow following prose', () => {
  // A fence inside a list ends with the container; prose after it is rendered as
  // HTML, so its bare tags must still be stripped (a fenced-to-EOF read would leak).
  const cases = [
    {
      markdown: '- 项\n\n  ```html\n  <iframe src="https://example.com/embed/a"></iframe>\n\n<script>alert("xss")</script>',
      kept: '<iframe src="https://example.com/embed/a"></iframe>',
    },
    {
      markdown: '> ```html\n> <iframe src="https://example.com/embed/a"></iframe>\n> ```\n>\n> <script>alert("xss")</script>',
      kept: '<iframe src="https://example.com/embed/a"></iframe>',
    },
    {
      markdown: '- a\n\n  ```html\n  x\n  ```\n\n  - b <script>alert("xss")</script>',
      kept: 'x',
    },
  ]

  for (const { markdown, kept } of cases) {
    const result = safeMarkdownToHTML(markdown)
    assert.ok(!/<script\b/i.test(result), markdown)
    assert.ok(result.includes(kept), markdown)
  }
})

test('safeMarkdownToHTML keeps indented fenced samples and strips following prose', () => {
  // A fence indented by four spaces still renders escaped by marked, so the sample
  // must survive; prose after it is real HTML and must still be stripped.
  const kept = 'text\n\n    ```html\n    <iframe src="https://example.com/embed/a"></iframe>\n    ```'
  assert.ok(safeMarkdownToHTML(kept).includes('<iframe src="https://example.com/embed/a"></iframe>'))

  const followed = 'text\n\n    code\n\n<script>alert("xss")</script>'
  assert.ok(!/<script\b/i.test(safeMarkdownToHTML(followed)))

  // A four-space line after prose is a lazy paragraph continuation, not code.
  const continuation = 'para text\n    <script>alert("xss")</script>'
  assert.ok(!/<script\b/i.test(safeMarkdownToHTML(continuation)))
})

test('safeMarkdownToHTML keeps a top-level fence indented by one to three spaces', () => {
  // CommonMark allows up to three spaces before a top-level fence, and the code
  // lines inside may still be unindented. Only a fence inside a list item can end
  // early when following lines fall back to a shallower indent.
  const cases = [
    ' ```html\n<iframe src="https://example.com/embed/a"></iframe>\n```',
    '  ```html\n<iframe src="https://example.com/embed/a"></iframe>\n  ```',
    '   ```html\n<iframe src="https://example.com/embed/a"></iframe>\n```',
  ]

  for (const markdown of cases) {
    assert.strictEqual(safeMarkdownToHTML(markdown), markdown)
  }
})

test('safeMarkdownToHTML still ends a list fence when the list item ends', () => {
  // A shallow top-level fence after a list must not be treated as continuing the
  // list item's code block: marked starts a new block there and the code is HTML.
  const markdown = '- 项\n\n  ```html\n  <iframe src="https://example.com/embed/a"></iframe>\n```\n\n<script>alert("xss")</script>'
  const result = safeMarkdownToHTML(markdown)

  assert.ok(result.includes('<iframe src="https://example.com/embed/a"></iframe>'))
  assert.ok(!/<script\b/i.test(result))
})

test('safeMarkdownToHTML ends a list item at a shallower block marker before a fence', () => {
  // A heading (or hr, or a new fence) at column 0 ends the list item even without
  // a blank line, so the indented fence after it is top-level and self-contained.
  const cases = [
    '- item\n# heading\n  ```html\n<iframe src="https://example.com/embed/a"></iframe>\n  ```',
    '- item\n---\n  ```html\n<iframe src="https://example.com/embed/a"></iframe>\n  ```',
    '- item\n```\nplain\n```\n  ```html\n<iframe src="https://example.com/embed/a"></iframe>\n  ```',
  ]

  for (const markdown of cases) {
    assert.ok(
      safeMarkdownToHTML(markdown).includes('<iframe src="https://example.com/embed/a"></iframe>'),
      markdown,
    )
  }
})

test('safeMarkdownToHTML handles CRLF documents', () => {
  // Windows-edited skill files arrive with CRLF; a closing fence followed by \r
  // must still close the block, otherwise the rest of the document stays "code"
  // and its prose tags are never stripped.
  const markdown = '```html\r\n<iframe src="https://example.com/embed/a"></iframe>\r\n```\r\n\r\n正文 <script>alert("xss")</script> 结束。\r\n'
  const result = safeMarkdownToHTML(markdown)

  assert.ok(result.includes('<iframe src="https://example.com/embed/a"></iframe>'))
  assert.ok(!result.includes('<script>'))
  assert.ok(result.includes('结束。'))
})

test('safeMarkdownToHTML still strips bare dangerous tags outside code', () => {
  const markdown = '正常回答。<script>alert("xss")</script>中间<iframe src="https://evil.example"></iframe>结尾。'
  const result = safeMarkdownToHTML(markdown)

  assert.ok(!result.includes('<script>'))
  assert.ok(!result.includes('<iframe'))
  assert.ok(result.includes('正常回答。'))
  assert.ok(result.includes('结尾。'))
})
