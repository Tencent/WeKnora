import Papa from 'papaparse'
import type { WikiSynonymGroup } from '@/api/knowledge-base'

export const wikiSynonymCsvMaxBytes = 4 * 1024 * 1024

export type WikiSynonymCsvResult =
  | { groups: WikiSynonymGroup[] }
  | { error: 'header' | 'empty' }
  | { error: 'row' | 'conflict'; row: number }

function nameKey(name: string) {
  // Match Go's simple lowercase mapping, including dotted I and final sigma.
  return Array.from(name, char => char === 'İ' ? 'i' : char.toLowerCase()).join('')
}

export function parseWikiSynonymCsv(text: string): WikiSynonymCsvResult {
  const { data, errors } = Papa.parse<string[]>(text.replace(/^\uFEFF/, ''), { delimiter: ',' })
  const [header, ...rows] = data
  const columns = header?.map(column => column.trim().toLowerCase()).join(',')
  if (header?.length !== 2 || !['canonical,alias', '标准名称,别名', '標準名稱,別名'].includes(columns ?? '')) {
    return { error: 'header' }
  }
  if (errors.length) return { error: 'row', row: (errors[0].row ?? 0) + 1 }

  const groups = new Map<string, WikiSynonymGroup>()
  const aliases = new Map<string, string>()
  for (const [index, fields] of rows.entries()) {
    if (fields.length === 1 && fields[0].trim() === '') continue
    const row = index + 2
    const [canonical, alias] = fields.map(field => field.trim())
    if (fields.length !== 2 || [canonical, alias].some(name =>
      !name || /[\r\n]/.test(name) || Array.from(name).length > 512
    )) {
      return { error: 'row', row }
    }

    const titleKey = nameKey(canonical)
    const aliasKey = nameKey(alias)
    const existingTitle = aliases.get(aliasKey)
    if (titleKey === aliasKey || aliases.has(titleKey) || groups.has(aliasKey) ||
      (existingTitle !== undefined && existingTitle !== titleKey)) {
      return { error: 'conflict', row }
    }
    if (existingTitle === titleKey) continue
    let group = groups.get(titleKey)
    if (!group) {
      group = { canonical, aliases: [] }
      groups.set(titleKey, group)
    }
    group.aliases.push(alias)
    aliases.set(aliasKey, titleKey)
  }
  return groups.size ? { groups: Array.from(groups.values()) } : { error: 'empty' }
}
