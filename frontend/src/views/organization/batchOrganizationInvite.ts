export const MAX_BATCH_WORKSPACES = 20

export function parseBatchWorkspaceIds(text: string): { ids: number[]; error: 'invalid' | 'limit' | null } {
  const ids = new Set<number>()
  for (const value of text.split(/[\s,，]+/).filter(Boolean)) {
    const id = Number(value)
    if (!/^[1-9]\d*$/.test(value) || !Number.isSafeInteger(id)) {
      return { ids: [], error: 'invalid' }
    }
    ids.add(id)
    if (ids.size > MAX_BATCH_WORKSPACES) return { ids: [], error: 'limit' }
  }
  return { ids: [...ids], error: null }
}

export interface BatchInviteOutcome {
  id: number
  success: boolean
  message?: string
}

export async function inviteWorkspaceBatch(
  ids: readonly number[],
  invite: (id: number) => Promise<{ success: boolean; message?: string }>,
  isActive: () => boolean,
): Promise<BatchInviteOutcome[]> {
  const outcomes: BatchInviteOutcome[] = []
  for (const id of ids) {
    if (!isActive()) break
    try {
      const result = await invite(id)
      outcomes.push({ id, success: result.success, message: result.message })
    } catch (error) {
      outcomes.push({ id, success: false, message: error instanceof Error ? error.message : undefined })
    }
  }
  return outcomes
}
