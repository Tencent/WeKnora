import { marked } from 'marked'

import { KB_WEB_TAG_RE } from './citationMarkdown'

export interface SessionExportAttachment {
  file_name?: string
}

export interface SessionExportReference {
  knowledge_title?: string
  knowledge_filename?: string
  knowledge_source?: string
  chunk_type?: string
  metadata?: Record<string, string>
}

export interface SessionExportMessage {
  id?: string
  role?: string
  content?: string
  created_at?: string
  attachments?: SessionExportAttachment[]
  knowledge_references?: SessionExportReference[]
}

export interface SessionMarkdownLabels {
  sessionId: string
  exportedAt: string
  user: string
  assistant: string
  attachments: string
  references: string
}

export interface SessionMessagePageFetcher {
  (beforeTime: string, limit: number): Promise<SessionExportMessage[]>
}

export class SessionHistoryExportLimitError extends Error {
  constructor() {
    super('Session history exceeds the Markdown export limit')
    this.name = 'SessionHistoryExportLimitError'
  }
}

const roleOrder = (role?: string): number => {
  if (role === 'user') return 0
  if (role === 'assistant') return 1
  return 2
}

function compareMessageTimes(left: string, right: string): number {
  const a = Date.parse(left), b = Date.parse(right)
  const validA = Number.isFinite(a), validB = Number.isFinite(b)
  if (!validA || !validB) {
    if (validA !== validB) return validA ? 1 : -1
    return left.localeCompare(right)
  }
  // Go's RFC3339Nano timestamps may carry precision below Date's milliseconds.
  const remainder = (value: string) => Number(
    (value.match(/\.(\d+)(?:Z|[+-]\d{2}:\d{2})$/i)?.[1] || '').padEnd(9, '0').slice(3, 9),
  )
  return a - b || remainder(left) - remainder(right)
}

export async function collectAllSessionMessages(
  fetchPage: SessionMessagePageFetcher,
  pageSize = 100,
  maxPages = 500,
): Promise<SessionExportMessage[]> {
  const pages: SessionExportMessage[][] = []
  let beforeTime = ''

  for (let pageIndex = 0; pageIndex < maxPages; pageIndex += 1) {
    const page = await fetchPage(beforeTime, pageSize)
    if (!Array.isArray(page) || page.length === 0) break
    pages.unshift(page)

    const oldestTime = page[0]?.created_at || ''
    if (page.length < pageSize) break
    if (!oldestTime || oldestTime === beforeTime) {
      throw new Error('Session history cursor did not advance')
    }
    beforeTime = oldestTime

    // A full final page can be an exact fit. Check for one older message
    // without adding it to the export or exceeding the collection cap.
    if (pageIndex + 1 === maxPages && (await fetchPage(beforeTime, 1)).length > 0) {
      throw new SessionHistoryExportLimitError()
    }
  }

  const seen = new Set<string>()
  return pages
    .flat()
    .filter((message) => {
      const key = message.id
        || `${message.role || ''}:${message.created_at || ''}:${message.content || ''}`
      if (seen.has(key)) return false
      seen.add(key)
      return true
    })
    .sort((a, b) => {
      const timeCompare = compareMessageTimes(a.created_at || '', b.created_at || '')
      return timeCompare || roleOrder(a.role) - roleOrder(b.role)
    })
}

function cleanMessageContent(content?: string): string {
  const source = String(content || '')
  if (!source.includes('<kb') && !source.includes('<web')) return source.trim()

  // Mark each occurrence on a copy so identical prose and code tags can be distinguished.
  let marker = 'weknoraexportcitation'
  while (source.includes(marker)) marker += 'x'
  let index = 0
  const markedSource = source.replace(KB_WEB_TAG_RE, tag =>
    tag.replace(/^<(?:kb|web)/, name => name + ' data-export-id="' + marker + index++ + 'x"'),
  )
  if (index === 0) return source.trim()

  const literal = new Set<number>()
  const markerPattern = new RegExp(marker + '(\\d+)x', 'g')
  marked.walkTokens(marked.lexer(markedSource), token => {
    if (token.type !== 'code' && token.type !== 'codespan') return
    for (const match of token.raw.matchAll(markerPattern)) literal.add(Number(match[1]))
  })

  index = 0
  return source.replace(KB_WEB_TAG_RE, tag => literal.has(index++) ? tag : '').trim()
}

function markdownListText(value: string): string {
  return value.replace(/\s+/g, ' ').replace(/([\\`*_[\]<>])/g, '\\$1').trim()
}

function isHttpUrl(value: string): boolean {
  return /^https?:\/\//i.test(value)
}

function referenceLine(reference: SessionExportReference): string {
  const title = reference.knowledge_title
    || reference.knowledge_filename
    || reference.metadata?.title
    || reference.knowledge_source
    || ''
  if (!title) return ''

  const source = reference.metadata?.url || reference.knowledge_source || ''
  const safeTitle = markdownListText(title)
  return isHttpUrl(source) ? `- [${safeTitle}](${source})` : `- ${safeTitle}`
}

export function buildSessionMarkdown(options: {
  sessionId: string
  title: string
  messages: SessionExportMessage[]
  labels: SessionMarkdownLabels
  exportedAt?: string
}): string {
  const { sessionId, labels } = options
  const title = options.title.replace(/\s+/g, ' ').trim() || sessionId
  const exportedAt = options.exportedAt || new Date().toISOString()
  const blocks = [
    `# ${title.replace(/^#+\s*/, '')}`,
    `> ${labels.sessionId}: ${sessionId}  `,
    `> ${labels.exportedAt}: ${exportedAt}`,
  ]

  for (const message of options.messages) {
    if (message.role !== 'user' && message.role !== 'assistant') continue
    const content = message.role === 'assistant'
      ? cleanMessageContent(message.content)
      : (message.content || '').trim()
    const attachments = (message.attachments || [])
      .map((attachment) => attachment.file_name?.trim() || '')
      .filter(Boolean)
    const references = [...new Set(
      (message.knowledge_references || []).map(referenceLine).filter(Boolean),
    )]
    if (!content && attachments.length === 0 && references.length === 0) continue

    blocks.push(`## ${message.role === 'user' ? labels.user : labels.assistant}`)
    if (content) blocks.push(content)
    if (attachments.length > 0) {
      blocks.push(`### ${labels.attachments}`, ...attachments.map((name) => `- ${markdownListText(name)}`))
    }
    if (references.length > 0) {
      blocks.push(`### ${labels.references}`, ...references)
    }
  }

  return `${blocks.join('\n\n')}\n`
}
