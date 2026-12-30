export interface UsageTrendPointInput {
  date: string
  retrieve_requests: number
  retrieve_chunk_hits?: number
  cited_answers: number
  cited_chunks?: number
}

export interface FilledUsageTrendPoint {
  date: string
  retrieve_requests: number
  retrieve_chunk_hits: number
  cited_answers: number
  cited_chunks: number
}

const MAX_TREND_DAYS = 366

function parseUsageDate(raw: string): Date | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(String(raw || '').trim())
  if (!match) return null
  const year = Number(match[1])
  const month = Number(match[2])
  const day = Number(match[3])
  const date = new Date(Date.UTC(year, month - 1, day))
  if (date.getUTCFullYear() !== year || date.getUTCMonth() !== month - 1 || date.getUTCDate() !== day) {
    return null
  }
  return date
}

function formatUsageDate(date: Date): string {
  const year = date.getUTCFullYear()
  const month = String(date.getUTCMonth() + 1).padStart(2, '0')
  const day = String(date.getUTCDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

/**
 * Turns the sparse backend trend into one point per calendar day so the chart
 * axis reflects quiet days as zero instead of compressing them away.
 */
export function fillUsageTrend(
  from: string,
  to: string,
  trend?: UsageTrendPointInput[] | null,
): FilledUsageTrendPoint[] {
  const start = parseUsageDate(from)
  const end = parseUsageDate(to)
  if (!start || !end || start.getTime() > end.getTime()) return []

  const byDate = new Map<string, FilledUsageTrendPoint>()
  for (const point of trend || []) {
    if (!point || typeof point.date !== 'string') continue
    byDate.set(point.date, {
      date: point.date,
      retrieve_requests: Number(point.retrieve_requests) || 0,
      retrieve_chunk_hits: Number(point.retrieve_chunk_hits) || 0,
      cited_answers: Number(point.cited_answers) || 0,
      cited_chunks: Number(point.cited_chunks) || 0,
    })
  }

  const out: FilledUsageTrendPoint[] = []
  const cursor = new Date(start.getTime())
  while (cursor.getTime() <= end.getTime() && out.length < MAX_TREND_DAYS) {
    const date = formatUsageDate(cursor)
    out.push(byDate.get(date) || {
      date,
      retrieve_requests: 0,
      retrieve_chunk_hits: 0,
      cited_answers: 0,
      cited_chunks: 0,
    })
    cursor.setUTCDate(cursor.getUTCDate() + 1)
  }
  return out
}

export function formatUsageTimestamp(
  value: string | null | undefined,
  timezone: string | undefined,
  locale: string,
): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  try {
    return new Intl.DateTimeFormat(locale || 'en-US', {
      timeZone: timezone || 'UTC',
      dateStyle: 'medium',
      timeStyle: 'short',
    }).format(date)
  } catch {
    try {
      return new Intl.DateTimeFormat(locale || 'en-US', {
        timeZone: 'UTC',
        dateStyle: 'medium',
        timeStyle: 'short',
      }).format(date)
    } catch {
      return '—'
    }
  }
}
