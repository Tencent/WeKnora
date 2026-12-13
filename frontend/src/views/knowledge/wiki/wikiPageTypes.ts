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
