import test from 'node:test'
import assert from 'node:assert/strict'
import { renderWikiMarkdown } from './wikiMarkdown'

test('wiki markdown renders KaTeX for every supported math delimiter', () => {
  const html = renderWikiMarkdown(
    'inline \\(a^2+b^2\\) and $x=1$\n\n\\[y = \\frac{1}{2}\\]\n\n$$z = 2$$',
  )
  assert.match(html, /class="katex"/)
  assert.doesNotMatch(html, /\\\(/)
  assert.doesNotMatch(html, /\\\[/)
  assert.doesNotMatch(html, /katex-error/)
})

test('wiki markdown leaves math inside fenced code blocks alone', () => {
  const html = renderWikiMarkdown('```\n$x + y$\n```')
  assert.doesNotMatch(html, /class="katex"/)
  assert.match(html, /\$x \+ y\$/)
})

test('wiki markdown keeps math delimiters inside code samples', () => {
  const fenced = renderWikiMarkdown("```sh\nfind . \\( -name '*.go' -o -name '*.ts' \\)\n```")
  assert.match(fenced, /find \. \\\( -name/)
  assert.doesNotMatch(fenced, /class="katex"/)

  const inline = renderWikiMarkdown('regex `\\(\\d+\\)` stays')
  assert.match(inline, /<code>\\\(\\d\+\\\)<\/code>/)
  assert.doesNotMatch(inline, /class="katex"/)
})
