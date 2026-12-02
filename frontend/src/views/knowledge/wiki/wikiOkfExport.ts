import type { WikiPage } from '@/api/wiki'

type ConceptPage = Pick<WikiPage, 'slug' | 'page_type' | 'title' | 'summary' | 'content'>

// Use YAML-compatible double quotes around each scalar so values cannot
// introduce another metadata field or close the frontmatter.
function quoteScalar(value: string): string {
  return JSON.stringify(value).replace(/[\u0085\u2028\u2029]/g, character =>
    '\\u' + character.charCodeAt(0).toString(16).padStart(4, '0'))
}

export function wikiPageToOkf(page: ConceptPage): { filename: string; markdown: string } {
  const type = page.page_type.trim()
  const metadata = [
    'type: ' + quoteScalar(type ? 'WeKnora Wiki ' + type : 'WeKnora Wiki Page'),
  ]
  if (page.title.trim()) metadata.push('title: ' + quoteScalar(page.title.trim()))
  const summary = page.summary?.trim().replace(/\s+/g, ' ')
  if (summary) metadata.push('description: ' + quoteScalar(summary))

  // A downloaded page is one concept. Preserve its body, including any
  // WeKnora-specific links, and keep the file distinct from OKF index/log files.
  const leaf = page.slug.split('/').at(-1)?.replace(/\.md$/i, '') || ''
  const cleaned = Array.from(leaf).filter(character => character.charCodeAt(0) >= 32)
    .join('').replace(/[<>:"\\|?*]/g, '-').replace(/^[. ]+|[. ]+$/g, '')
  const stem = Array.from(cleaned || 'page').slice(0, 60).join('')
  return {
    filename: 'wiki-' + stem + '.md',
    markdown: ['---', ...metadata, '---', '', page.content].join('\n'),
  }
}
