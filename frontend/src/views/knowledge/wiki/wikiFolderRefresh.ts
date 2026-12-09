export function wikiFolderCount(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) {
    throw new Error('Invalid Wiki folder count')
  }
  return value
}

// A zero count is a folder whose subtree has no pages of this tab. Summary
// hides every such folder. The knowledge tab keeps a zero only when a person
// or the model created it; historical unknown folders stay stored but are not
// drawn, because there is nothing underneath them to open.
export function wikiFolderListed(tab: string, count: number, origin: string): boolean {
  if (count > 0) return true
  return tab !== 'summary' && (origin === 'ai' || origin === 'manual')
}

// Unknown historical folders have no provenance icon. The help mark is not a
// failed count; the number beside the name is the count.
export function wikiFolderOriginIcon(origin: string | undefined): 'robot' | 'user' | null {
  if (origin === 'ai') return 'robot'
  if (origin === 'manual') return 'user'
  return null
}

/** Replace one loaded level, retaining descendants only under surviving children. */
export function mergeWikiFolderLevel<T extends { path: string[] }>(
  previous: T[], incoming: T[], parent: string[],
): T[] {
  const childNames = new Set(incoming.map(entry => entry.path[parent.length]))
  const kept = previous.filter(entry => {
    if (!parent.every((part, index) => entry.path[index] === part) || entry.path.length <= parent.length) return true
    return entry.path.length > parent.length + 1 && childNames.has(entry.path[parent.length])
  })
  const byPath = new Map(kept.map(entry => [entry.path.join('/'), entry]))
  for (const entry of incoming) byPath.set(entry.path.join('/'), entry)
  return [...byPath.values()]
}
