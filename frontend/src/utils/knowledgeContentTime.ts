export interface KnowledgeContentTime {
  type?: string
  content_updated_at?: string | null
  content_updated_at_source?: string
  created_at?: string
  knowledge_count?: number
  chunk_count?: number
}

export function formatKnowledgeTime(value?: string | null): string {
  if (!value) return ''
  const date = new Date(value)
  if (!Number.isFinite(date.getTime())) return ''
  const parts = new Intl.DateTimeFormat('sv-SE', {
    timeZone: 'Asia/Shanghai', year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
  }).formatToParts(date)
  const get = (type: Intl.DateTimeFormatPartTypes) => parts.find(p => p.type === type)?.value || ''
  return `${get('year')}-${get('month')}-${get('day')} ${get('hour')}:${get('minute')}`
}

export function knowledgeContentTimeLabel(kb: KnowledgeContentTime): string {
  const count = kb.type === 'faq' ? kb.chunk_count : kb.knowledge_count
  if (count === 0) return '暂无文档'
  const time = formatKnowledgeTime(kb.content_updated_at)
  return time ? `更新于 ${time}` : '内容更新时间未知'
}

export function knowledgeContentTimeHint(kb: KnowledgeContentTime): string {
  const created = formatKnowledgeTime(kb.created_at)
  return [created ? `创建于 ${created}（北京时间）` : '创建时间未知',
    kb.content_updated_at_source === 'document_added' ? '按最近文档添加时间计算' : '',
  ].filter(Boolean).join('；')
}
