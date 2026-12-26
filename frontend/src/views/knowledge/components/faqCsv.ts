import Papa from 'papaparse'

export interface FAQEntryPayload {
  standard_question: string
  similar_questions: string[]
  negative_questions: string[]
  answers: string[]
  tag_id?: number
  tag_name?: string
  is_enabled?: boolean
  is_recommended?: boolean
  answer_strategy?: 'all' | 'random'
}

export const multiFields = ['answers', 'similar_questions', 'negative_questions'] as const
type MultiField = typeof multiFields[number]
export interface CsvRisk {
  index: number
  field: MultiField
  raw: string
  split: string[]
  empty: number
  trimmed: number
  choice?: 'split' | 'keep'
}

const columns = {
  answers: 'weknora_faq_v2_answers_json',
  similar_questions: 'weknora_faq_v2_similar_questions_json',
  negative_questions: 'weknora_faq_v2_negative_questions_json',
}
const labels = { answers: '机器人回答', similar_questions: '相似问题', negative_questions: '反例问题' }
const header = [
  '分类', '问题', columns.similar_questions + '(相似问题)', columns.negative_questions + '(反例问题)',
  columns.answers + '(机器人回答)', '是否全部回复', '是否停用', '是否禁止被推荐',
]
const normalizeKey = (name: string) => name.replace(/\([^)]*\)/g, '').trim().toLowerCase()
const headers = header.map(normalizeKey)
const legacyFields = [
  ['分类', '标签', 'tag_name'], ['tag_id'], ['问题', 'standard_question', 'question'],
  ...multiFields.map(field => [labels[field], field]),
  ['是否全部回复'], ['是否停用'], ['是否禁止被推荐'],
]

const isStringArray = (value: unknown): value is string[] =>
  Array.isArray(value) && value.every(item => typeof item === 'string')

export function readFAQExport(text: string): FAQEntryPayload[] {
  const data: unknown = JSON.parse(text)
  if (!Array.isArray(data)) throw new Error('Invalid FAQ export')
  return data.map((entry: unknown): FAQEntryPayload => {
    if (!entry || typeof entry !== 'object') throw new Error('Invalid FAQ entry')
    const {
      standard_question, answers, similar_questions = [], negative_questions = [],
      tag_name, answer_strategy, is_enabled, is_recommended,
    } = entry as Record<string, unknown>
    if (typeof standard_question !== 'string' || !standard_question.trim()
      || !isStringArray(answers) || !answers.some(answer => answer.trim())
      || !isStringArray(similar_questions) || !isStringArray(negative_questions)
      || (tag_name !== undefined && typeof tag_name !== 'string')
      || (answer_strategy !== undefined && answer_strategy !== 'all' && answer_strategy !== 'random')
      || typeof is_enabled !== 'boolean' || typeof is_recommended !== 'boolean') {
      throw new Error('Invalid FAQ entry')
    }
    return { standard_question, answers, similar_questions, negative_questions, tag_name, answer_strategy, is_enabled, is_recommended }
  })
}

export function encodeFAQCsv(entries: FAQEntryPayload[]): string {
  const flag = (value?: boolean) => value === undefined ? '' : value ? 'TRUE' : 'FALSE'
  const invert = (value?: boolean) => value === undefined ? undefined : !value
  const rows = entries.map(entry => [
    entry.tag_name ?? '', entry.standard_question, JSON.stringify(entry.similar_questions),
    JSON.stringify(entry.negative_questions), JSON.stringify(entry.answers),
    flag(entry.answer_strategy === undefined ? undefined : entry.answer_strategy === 'all'),
    flag(invert(entry.is_enabled)), flag(invert(entry.is_recommended)),
  ])
  return '\ufeff' + Papa.unparse([header, ...rows])
}

// 解析布尔字段（支持多种格式：TRUE/FALSE, true/false, 是/否, 1/0等）
export const parseBooleanField = (value?: string, defaultValue: boolean = true): boolean | undefined => {
  if (!value) return undefined
  const normalized = value.trim().toUpperCase()
  if (normalized === 'TRUE' || normalized === '1' || normalized === '是' || normalized === 'YES') {
    return true
  }
  if (normalized === 'FALSE' || normalized === '0' || normalized === '否' || normalized === 'NO') {
    return false
  }
  return defaultValue
}

export const splitByDelimiter = (value = '') => value.split('##').map(item => item.trim()).filter(Boolean)

export class CsvError extends Error {
  constructor(readonly column: string, readonly record = 0, readonly question = '', readonly conflict = '') {
    super('Invalid FAQ CSV')
  }
}

function parseArray(raw: string, field: MultiField, index: number, question: string): string[] {
  let value: unknown
  try {
    value = JSON.parse(raw)
  } catch {
    // JSON.parse errors can include user content. Only expose the location.
    throw new CsvError(columns[field], index + 1, question)
  }
  if (!isStringArray(value)) throw new CsvError(columns[field], index + 1, question)
  return value
}

export function parseFAQCsv(text: string) {
  // Read the raw header before Papa can rename duplicate keys. A quoted newline is part of a cell.
  const result = Papa.parse<string[]>(text, { header: false, skipEmptyLines: 'greedy' })
  const [first = [], ...rows] = result.data
  const keys = first.map(normalizeKey)
  const v2 = keys.some(name => name.startsWith('weknora_faq_') || /(?:similar_questions|negative_questions|answers)_json$/.test(name))
  if (v2) {
    const extra = keys.find((name, i) => !headers.includes(name) || keys.indexOf(name) !== i)
    if (extra !== undefined) throw new CsvError(extra || String(keys.indexOf(extra) + 1))
    const missing = headers.find(name => !keys.includes(name))
    if (missing) throw new CsvError(missing)
    const error = result.errors.find(e => e.type === 'Quotes') ?? result.errors[0]
    if (error?.type === 'Quotes' && error.index !== undefined) {
      // Papa counts skipped rows in error.row. Parse up to the opening quote with the
      // same CSV rules. Mark the bad field so an otherwise empty row isn't skipped.
      const prefix = text.replace(/^\uFEFF/, '').slice(0, error.index - 1)
      const { delimiter, linebreak } = result.meta
      const before = Papa.parse<string[]>(prefix + '?', {
        delimiter, skipEmptyLines: 'greedy', newline: linebreak === '\r\n' || linebreak === '\r' ? linebreak : '\n',
      }).data
      const record = before.length - 1
      const column = keys[before[record].length - 1]
      throw new CsvError(column || error.code, record, rows[record - 1]?.[keys.indexOf('问题')] ?? '')
    }
    if (error) throw new CsvError(error.code)
  } else {
    // A second spelling of the same field would mask an earlier cell before risk review.
    for (const aliases of legacyFields) {
      const matches = keys.flatMap((name, i) => aliases.includes(name) ? [`${i + 1} · ${first[i].trim()}`] : [])
      if (matches.length > 1) throw new CsvError(matches[1], 0, '', matches[0])
    }
  }

  const risks: CsvRisk[] = []
  const entries = rows.map((row, index): FAQEntryPayload => {
    const cells: Record<string, string> = Object.fromEntries(keys.map((key, i) => [key, row[i] ?? '']))
    const question = cells['问题']?.trim() || cells.standard_question?.trim() || cells.question?.trim() || ''
    if (v2 && row.length !== keys.length) {
      throw new CsvError(keys[row.length] ?? String(keys.length + 1), index + 1, question)
    }
    const list = (field: MultiField) => {
      if (v2) return parseArray(cells[columns[field]], field, index, question)
      const zh = cells[labels[field]]
      const raw = zh?.trim() ? zh : cells[field] ?? ''
      if (!raw.includes('##')) return splitByDelimiter(raw)
      const parts = raw.split('##')
      const split = splitByDelimiter(raw)
      risks.push({
        index, field, raw, split, empty: parts.length - split.length,
        trimmed: parts.filter(part => part !== part.trim()).length,
      })
      return [] // Neither interpretation is selected yet.
    }
    const disabled = parseBooleanField(cells['是否停用']?.trim(), false)
    const all = parseBooleanField(cells['是否全部回复']?.trim(), false)
    const hidden = parseBooleanField(cells['是否禁止被推荐']?.trim(), false)
    return {
      standard_question: question, answers: list('answers'), similar_questions: list('similar_questions'),
      negative_questions: list('negative_questions'),
      tag_id: Number(cells.tag_id) || undefined,
      tag_name: cells['标签']?.trim() || cells['分类']?.trim() || cells.tag_name?.trim() || '',
      is_enabled: disabled === undefined ? undefined : !disabled,
      answer_strategy: all === undefined ? undefined : all ? 'all' : 'random',
      is_recommended: hidden === undefined ? undefined : !hidden,
    }
  })
  return { format: v2 ? 'v2' as const : 'legacy' as const, entries, risks }
}
