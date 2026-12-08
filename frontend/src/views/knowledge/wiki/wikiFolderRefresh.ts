export function wikiFolderCount(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) {
    throw new Error('Invalid Wiki folder count')
  }
  return value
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
