// A document's remaining enrichment work can be deliberately parked for the
// deployment's execution window (an off-peak range such as 22:00-04:00). The
// server reports that as `deferred_until` (when the work resumes) plus the
// configured `execution_window` spec; these pure helpers interpret the pair
// so the list, card and trace views describe it the same way.

// While a row waits for its window nothing changes, so screens polling it
// can back off to this cadence instead of the normal 2s refresh.
export const DEFERRED_POLL_INTERVAL_MS = 15 * 1000

export type DeferredWindowWork = {
  deferred_until?: string | null
  execution_window?: string
}

export type DeferredWindow = {
  /** When the parked work resumes, formatted for the viewer's local time. */
  resume: string
  /** Configured window spec, e.g. "22:00-04:00". May be empty. */
  window: string
}

function pad2(value: number): string {
  return String(value).padStart(2, '0')
}

function parseInstant(raw?: string | null): Date | null {
  if (!raw) return null
  const date = new Date(raw)
  return Number.isNaN(date.getTime()) ? null : date
}

// formatDeferredResume renders "22:00" when the resume instant falls on the
// viewer's current day, otherwise "12-18 06:00".
export function formatDeferredResume(until: Date, now: Date = new Date()): string {
  const clock = `${pad2(until.getHours())}:${pad2(until.getMinutes())}`
  const sameDay = until.getFullYear() === now.getFullYear()
    && until.getMonth() === now.getMonth()
    && until.getDate() === now.getDate()
  if (sameDay) return clock
  return `${pad2(until.getMonth() + 1)}-${pad2(until.getDate())} ${clock}`
}

// deferredWindow returns the wait descriptor while the row has work parked
// for the execution window, or null otherwise. A malformed deferred_until is
// ignored so a bad payload never pins a row as "waiting".
export function deferredWindow(item: DeferredWindowWork, now: Date = new Date()): DeferredWindow | null {
  const until = parseInstant(item.deferred_until)
  if (!until) return null
  return {
    resume: formatDeferredResume(until, now),
    window: (item.execution_window || '').trim(),
  }
}

export type Translate = (key: string, params?: Record<string, string | number>) => string

// deferredStatusLabel returns the localized "waiting for the execution window"
// label, including the configured window spec when the server sent it.
export function deferredStatusLabel(t: Translate, deferred: DeferredWindow): string {
  return deferred.window
    ? t('knowledgeBase.statusDeferredWithWindow', { window: deferred.window })
    : t('knowledgeBase.statusDeferred')
}
