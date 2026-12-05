import { isKnowledgeParseInFlight } from './wikiStatusRefresh'

export const MAX_BATCH_CANCEL_PARSE = 20

export function selectedActiveParses(
  rows: readonly { id: string; parse_status?: string }[],
  selected: ReadonlySet<string>,
): string[] {
  return [...new Set(rows.filter(row => selected.has(row.id) && isKnowledgeParseInFlight(row.parse_status))
    .map(row => row.id))]
}

export async function cancelParseRequests(
  ids: readonly string[],
  cancel: (id: string) => Promise<{ success?: boolean }>,
  isCurrent: () => boolean,
) {
  const cancelled: string[] = []
  const failed: string[] = []
  for (const id of ids) {
    if (!isCurrent()) break
    try {
      const results = (await cancel(id))?.success ? cancelled : failed
      results.push(id)
    } catch {
      failed.push(id)
    }
  }
  return { cancelled, failed }
}
