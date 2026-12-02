import assert from 'node:assert/strict'
import { test } from 'node:test'
import { wikiPageToOkf } from './wikiOkfExport.ts'

const page = {
  slug: 'concept/catalogue',
  page_type: 'concept',
  title: '目录: "Catalogue"',
  summary: 'One-line\nsummary',
  content: '## Catalogue\n\n- [Provided link](https://example.com)\n',
}

test('exports one OKF concept with a delimiter, type, optional metadata and original Markdown', () => {
  const { filename, markdown } = wikiPageToOkf(page)
  assert.equal(filename, 'wiki-catalogue.md')
  assert.equal(markdown, [
    '---',
    'type: "WeKnora Wiki concept"',
    'title: "目录: \\"Catalogue\\""',
    'description: "One-line summary"',
    '---',
    '',
    page.content,
  ].join('\n'))
})

test('newline and quoting in page values cannot inject another frontmatter field', () => {
  const { markdown } = wikiPageToOkf({ ...page, title: 'a\n---\nverified: true\u2028b', page_type: '' })
  const [opening, type, title, description, closing] = markdown.split('\n')
  assert.equal(opening, '---')
  assert.equal(type, 'type: "WeKnora Wiki Page"')
  assert.equal(JSON.parse(title.slice('title: '.length)), 'a\n---\nverified: true\u2028b')
  assert.equal(description, 'description: "One-line summary"')
  assert.equal(closing, '---')
})

test('suggests portable filenames distinct from OKF reserved names', () => {
  assert.equal(wikiPageToOkf({ ...page, slug: 'concept/index.md' }).filename, 'wiki-index.md')
  assert.equal(wikiPageToOkf({ ...page, slug: 'concept/log' }).filename, 'wiki-log.md')
  assert.equal(wikiPageToOkf({ ...page, slug: 'concept/<>/目录:表' }).filename, 'wiki-目录-表.md')
  assert.equal(wikiPageToOkf({ ...page, slug: 'concept/...' }).filename, 'wiki-page.md')
  assert.equal(wikiPageToOkf({ ...page, slug: 'a'.repeat(250) }).filename.length, 68)
})

test('optional metadata can be omitted for an empty concept', () => {
  const { markdown } = wikiPageToOkf({ ...page, title: '', summary: '', content: '' })
  assert.equal(markdown, '---\ntype: "WeKnora Wiki concept"\n---\n\n')
})
