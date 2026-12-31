import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

const FRONTEND_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..')
const SRC_ROOT = path.join(FRONTEND_ROOT, 'src')

const SOURCE_EXTENSIONS = new Set(['.vue', '.ts', '.tsx', '.js'])

function walkSourceFiles(rootDir: string): string[] {
  const out: string[] = []
  const stack = [rootDir]
  while (stack.length > 0) {
    const dir = stack.pop()!
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      if (entry.name.startsWith('.') || entry.name === 'node_modules' || entry.name === 'dist') {
        continue
      }
      const fullPath = path.join(dir, entry.name)
      if (entry.isDirectory()) {
        stack.push(fullPath)
      } else if (
        entry.isFile() &&
        SOURCE_EXTENSIONS.has(path.extname(entry.name)) &&
        !entry.name.includes('.test.')
      ) {
        out.push(fullPath)
      }
    }
  }
  return out.sort()
}

function relFrontendPath(absPath: string): string {
  return path.relative(FRONTEND_ROOT, absPath).split(path.sep).join('/')
}

function assertRatcheted(
  ruleName: string,
  guidance: string,
  found: Map<string, string[]>,
  baseline: Record<string, number>,
): void {
  const files = new Set<string>([...found.keys(), ...Object.keys(baseline)])
  const errors: string[] = []
  for (const rel of [...files].sort()) {
    const hits = found.get(rel) ?? []
    const allowed = baseline[rel] ?? 0
    if (hits.length > allowed) {
      errors.push(
        `[${ruleName}] ${rel} has ${hits.length} site(s), exceeding baseline ${allowed}.\n` +
          `  Fix: ${guidance}\n` +
          `  Sites:\n    - ${hits.join('\n    - ')}`,
      )
    } else if (allowed > 0 && hits.length === 0) {
      errors.push(
        `[${ruleName}] ${rel} now has 0 sites (baseline was ${allowed}): remove it from the baseline to lock in the fix`,
      )
    }
  }
  assert.deepEqual(errors, [], errors.join('\n\n'))
}

test('v-html, innerHTML, outerHTML, and document.write sinks stay within audited baseline', () => {
  const vhtmlHits = new Map<string, string[]>()
  const innerHtmlHits = new Map<string, string[]>()
  const forbiddenDomHits = new Map<string, string[]>()

  for (const file of walkSourceFiles(SRC_ROOT)) {
    const rel = relFrontendPath(file)
    const lines = fs.readFileSync(file, 'utf8').split(/\r?\n/)
    lines.forEach((line, idx) => {
      const trimmed = line.trim()
      if (trimmed.startsWith('//') || trimmed.startsWith('*') || trimmed.startsWith('<!--')) {
        return
      }
      const lineNo = idx + 1
      if (/\bv-html\s*=/.test(line)) {
        const list = vhtmlHits.get(rel) ?? []
        list.push(`line ${lineNo}: ${trimmed}`)
        vhtmlHits.set(rel, list)
      }
      if (
        /\.innerHTML\s*=/.test(line) &&
        !/\.innerHTML\s*=\s*(['"])\1\s*;?$/.test(trimmed)
      ) {
        const list = innerHtmlHits.get(rel) ?? []
        list.push(`line ${lineNo}: ${trimmed}`)
        innerHtmlHits.set(rel, list)
      }
      if (/\.outerHTML\s*=|\bdocument\.write\s*\(/.test(line)) {
        const list = forbiddenDomHits.get(rel) ?? []
        list.push(`line ${lineNo}: ${trimmed}`)
        forbiddenDomHits.set(rel, list)
      }
    })
  }

  assertRatcheted(
    'no-outerHTML-or-document-write',
    'never use outerHTML assignment or document.write',
    forbiddenDomHits,
    {},
  )

  // Every v-html sink must sanitize untrusted input through DOMPurify (security.ts /
  // markdownDomPurify.ts). Adding a new v-html site requires explicit review here.
  assertRatcheted(
    'audited-v-html-sinks',
    'sanitize HTML with DOMPurify and explicitly audit/register any new v-html sink',
    vhtmlHits,
    {
      'src/components/GlobalCommandPalette.vue': 2,
      'src/components/SkillFilesPanel.vue': 2,
      'src/components/doc-content.vue': 3,
      'src/components/document-preview.vue': 5,
      'src/components/manual-knowledge-editor.vue': 1,
      'src/views/agent/AgentEditorModal.vue': 6,
      'src/views/chat/components/AgentStreamDisplay.vue': 22,
      'src/views/chat/components/ArtifactFileIcon.vue': 1,
      'src/views/chat/components/RagPipelineProgress.vue': 2,
      'src/views/chat/components/tool-results/ContentPopup.vue': 3,
      'src/views/chat/components/tool-results/KnowledgeChunksList.vue': 1,
      'src/views/dev/MarkdownTestPage.vue': 9,
      'src/views/knowledge/gallery/GalleryViewer.vue': 2,
      'src/views/knowledge/wiki/WikiMarkdownBody.vue': 1,
      'src/views/settings/WeKnoraCloudSettings.vue': 1,
    },
  )

  assertRatcheted(
    'audited-innerHTML-sinks',
    'avoid direct innerHTML assignment (use textContent or DOMPurify + register audited sink)',
    innerHtmlHits,
    {
      'src/components/mermaid-file/render.js': 1,
      'src/directives/stableHtml.ts': 2,
      'src/utils/highlight.ts': 1,
      'src/utils/markdownSourceLocate.ts': 1,
      'src/utils/mermaidShared.ts': 1,
      'src/utils/mermaidViewer.ts': 2,
      'src/views/knowledge/wiki/useWikiGraphCanvas.ts': 1,
    },
  )
})

test('window.open(_blank) calls always specify noopener', () => {
  const hits = new Map<string, string[]>()
  for (const file of walkSourceFiles(SRC_ROOT)) {
    const rel = relFrontendPath(file)
    const lines = fs.readFileSync(file, 'utf8').split(/\r?\n/)
    lines.forEach((line, idx) => {
      const trimmed = line.trim()
      if (trimmed.startsWith('//') || trimmed.startsWith('*')) return
      if (/window\.open\s*\(.*['"]_blank['"]/.test(line) && !/noopener/.test(line)) {
        const list = hits.get(rel) ?? []
        list.push(`line ${idx + 1}: ${trimmed}`)
        hits.set(rel, list)
      }
    })
  }

  assertRatcheted(
    'window-open-noopener',
    "pass 'noopener,noreferrer' to window.open(..., '_blank', 'noopener,noreferrer')",
    hits,
    {
      'src/components/UserMenu.vue': 2,
      'src/views/chat/components/AgentStreamDisplay.vue': 1,
      'src/views/integrations/ApiIntegrationSettings.vue': 1,
      'src/views/knowledge/components/FAQEntryManager.vue': 1,
    },
  )
})

test('src iframes never combine allow-scripts with allow-same-origin', () => {
  const hits = new Map<string, string[]>()
  for (const file of walkSourceFiles(SRC_ROOT)) {
    const rel = relFrontendPath(file)
    const content = fs.readFileSync(file, 'utf8')
    const iframeRe = /<iframe\b[^>]*>/gi
    for (const match of content.matchAll(iframeRe)) {
      const tag = match[0]
      if (/allow-scripts/i.test(tag) && /allow-same-origin/i.test(tag)) {
        const list = hits.get(rel) ?? []
        list.push(tag.replace(/\s+/g, ' '))
        hits.set(rel, list)
      }
    }
  }

  assertRatcheted(
    'no-weak-iframe-sandbox',
    'never combine allow-scripts and allow-same-origin on a sandboxed iframe',
    hits,
    {},
  )
})

test('frontend/nginx.conf retains mandatory edge security controls', () => {
  const nginxConf = fs.readFileSync(path.join(FRONTEND_ROOT, 'nginx.conf'), 'utf8')
  const requiredDirectives: Array<[string, RegExp]> = [
    ['X-Content-Type-Options nosniff', /add_header\s+X-Content-Type-Options\s+"?nosniff"?/],
    ['X-Frame-Options', /add_header\s+X-Frame-Options\s+"?(SAMEORIGIN|DENY)"?/],
    ['Referrer-Policy', /add_header\s+Referrer-Policy\b/],
    ['main SPA Content-Security-Policy', /add_header\s+Content-Security-Policy\s+"default-src 'self'/],
    ['block /api/v1/local-browser/internal', /location\s*=\s*\/api\/v1\/local-browser\/internal[\s\S]*?return\s+404;/],
    ['embed frame-ancestors policy hook', /auth_request\s+\/_embed-frame-policy;/],
  ]

  for (const [label, pattern] of requiredDirectives) {
    assert.match(nginxConf, pattern, `frontend/nginx.conf missing required control: ${label}`)
  }
})
