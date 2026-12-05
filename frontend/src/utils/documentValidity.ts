/** The metadata date is inclusive and interpreted as a browser-local calendar day. */
export function documentValidity(value: unknown, now = new Date()): { date: string; expired: boolean } | null {
  if (typeof value !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(value)) return null
  const parsed = new Date(value + 'T00:00:00.000Z')
  if (!Number.isFinite(parsed.getTime()) || parsed.toISOString().slice(0, 10) !== value) return null
  const year = String(now.getFullYear()).padStart(4, '0')
  const month = String(now.getMonth() + 1).padStart(2, '0')
  const day = String(now.getDate()).padStart(2, '0')
  return { date: value, expired: value < `${year}-${month}-${day}` }
}
