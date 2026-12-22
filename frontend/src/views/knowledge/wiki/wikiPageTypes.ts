import type { WikiPage } from '@/api/wiki'

export function wikiPageTypeLabel(type: string, t: (key: string) => string): string {
  const map: Record<string, string> = {
    knowledge: t('knowledgeEditor.wikiBrowser.filterKnowledge'),
    summary: t('knowledgeEditor.wikiBrowser.filterSummary'),
    entity: t('knowledgeEditor.wikiBrowser.filterEntity'),
    concept: t('knowledgeEditor.wikiBrowser.filterConcept'),
    synthesis: t('knowledgeEditor.wikiBrowser.filterSynthesis'),
    comparison: t('knowledgeEditor.wikiBrowser.filterComparison'),
    index: 'Index',
  }
  return map[type] || type
}

export function formatDate(dateStr: string) {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}/${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

// getPageIcon picks a distinct icon per page_type so the merged knowledge
// tab can still tell entities, concepts, etc. apart at a glance.
export function getPageIcon(page: WikiPage): string {
  const map: Record<string, string> = {
    entity: 'tag',
    concept: 'lightbulb',
    synthesis: 'relativity',
    comparison: 'view-module',
    summary: 'file',
  }
  return map[page.page_type] || 'file'
}
