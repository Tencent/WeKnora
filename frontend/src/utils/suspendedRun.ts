import type { InjectionKey } from 'vue'

/**
 * Provided by a chat view: re-attaches to a suspended run after its prompt was
 * answered and the server resumed it. Takes the prompt's pending id.
 */
export const resumeSuspendedRunKey: InjectionKey<(pendingId: string) => void> = Symbol('resumeSuspendedRun')

/** The history API returns pages oldest first. The requested turn can be on
 * an earlier page after the user has steered a long-running conversation. */
export async function findPromptHistoryRow<T extends { id?: unknown; created_at?: unknown }>(
  messageId: string,
  pageSize: number,
  loadPage: (before: string) => Promise<T[]>,
  isCurrent: () => boolean,
): Promise<T | undefined> {
  let before = ''
  while (isCurrent()) {
    const rows = await loadPage(before)
    if (!isCurrent()) return
    const target = rows.find(row => row.id === messageId)
    if (target) return target
    const next = String(rows[0]?.created_at || '')
    if (rows.length < pageSize || !next || next === before) return
    before = next
  }
}
