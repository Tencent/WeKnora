import assert from 'node:assert/strict'
import test from 'node:test'

import { highlightCode, highlightCodeElement, hljs, normalizeHighlightLang } from './highlight.ts'

test('normalizeHighlightLang extracts primary lowercase language token', () => {
  assert.equal(normalizeHighlightLang('  TypeScript title="app.ts" '), 'typescript')
  assert.equal(normalizeHighlightLang('Mermaid'), 'mermaid')
  assert.equal(normalizeHighlightLang(''), '')
  assert.equal(normalizeHighlightLang(null), '')
})

test('curated highlight.js core highlights mainstream languages and aliases', () => {
  const cases: Array<[string, string]> = [
    ['typescript', 'const total: number = 42;'],
    ['python', 'def greet(name):\n    return f"hi {name}"'],
    ['go', 'func main() { fmt.Println("ok") }'],
    ['sql', 'SELECT id, name FROM documents WHERE active = TRUE;'],
    ['bash', 'if [ -f "$FILE" ]; then echo "ok"; fi'],
    ['json', '{"enabled": true, "count": 3}'],
    ['yaml', 'name: weknora\nreplicas: 2'],
    ['diff', '+added line\n-removed line'],
    ['vue', '<template><div class="app">Hello</div></template>'],
    ['toml', '[server]\nport = 8080'],
  ]

  for (const [lang, code] of cases) {
    assert.ok(hljs.getLanguage(lang), `expected language/alias ${lang} to be registered`)
    const result = highlightCode(code, lang)
    assert.match(result.html, /hljs-/, `expected highlighted spans for ${lang}`)
  }

  // Mermaid diagrams map to plaintext alias without throwing.
  const mermaidRes = highlightCode('flowchart LR\n  A --> B', 'mermaid')
  assert.equal(mermaidRes.language, 'mermaid')
  assert.match(mermaidRes.html, /flowchart LR/)
  assert.doesNotMatch(mermaidRes.html, /hljs-/)
})

test('unknown explicit language degrades safely to HTML-escaped plaintext without throwing', () => {
  const res = highlightCode('<script>alert("xss")</script> & 1 < 2', 'nonexistent-dsl')
  assert.equal(res.language, 'nonexistent-dsl')
  assert.equal(res.html, '&lt;script&gt;alert(&quot;xss&quot;)&lt;/script&gt; &amp; 1 &lt; 2')
  assert.doesNotMatch(res.html, /<script>/)
})

test('unlabeled code respects maxAutoChars limit and falls back cleanly', () => {
  const huge = 'const x = 1;\n'.repeat(3000)
  const res = highlightCode(huge, '', { maxAutoChars: 100 })
  assert.equal(res.language, 'plaintext')
  assert.doesNotMatch(res.html, /hljs-/)
})

test('highlightCodeElement highlights known language and safely escapes unknown language in-place', () => {
  const makeEl = (cls: string[], text: string) => {
    const classes = new Set(cls)
    return {
      textContent: text,
      innerHTML: '',
      classList: {
        [Symbol.iterator]: () => classes.values(),
        add: (c: string) => classes.add(c),
        has: (c: string) => classes.has(c),
      },
    }
  }

  const pyEl = makeEl(['language-python'], 'def run(): return 1')
  highlightCodeElement(pyEl as unknown as HTMLElement)
  assert.match(pyEl.innerHTML, /hljs-keyword/)
  assert.equal(pyEl.classList.has('hljs'), true)

  const unknownEl = makeEl(['language-customlang'], 'a < b & c')
  highlightCodeElement(unknownEl as unknown as HTMLElement)
  assert.equal(unknownEl.innerHTML, 'a &lt; b &amp; c')
  assert.equal(unknownEl.classList.has('hljs'), true)
})
