/** Exact comparison works on HTTP intranet sites where Web Crypto is unavailable. */
export async function filesHaveSameContents(left: Blob, right: Blob): Promise<boolean> {
  if (left.size !== right.size) return false
  const chunkSize = 1024 * 1024
  for (let offset = 0; offset < left.size; offset += chunkSize) {
    const [a, b] = await Promise.all([
      left.slice(offset, offset + chunkSize).arrayBuffer(),
      right.slice(offset, offset + chunkSize).arrayBuffer(),
    ])
    const first = new Uint8Array(a), second = new Uint8Array(b)
    for (let i = 0; i < first.length; i++) if (first[i] !== second[i]) return false
  }
  return true
}
