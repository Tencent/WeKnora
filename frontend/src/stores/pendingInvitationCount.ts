/**
 * Orders every writer of the pending-invitation badge (count endpoint poll,
 * the inbox dialog's list GET and accept/decline) on ONE shared sequence, so
 * a late response can never roll the badge back to a value older than what is
 * already on screen, while a genuinely newer snapshot always wins.
 *
 * Pure and framework-free: the store injects how to read / write / fetch the
 * count (see stores/sequencedRefresh.ts for the same style).
 */
export interface PendingInvitationCounterOptions {
  /** Reads the current badge value. */
  getCount: () => number
  /** Writes the badge value (the store's normalising setter). */
  setCount: (n: number) => void
  /** Fetches the authoritative count; `null` = failure / no data, keep the last value. */
  fetchCount: () => Promise<number | null>
}

export interface PendingInvitationCounter {
  /** Take a sequence number when a count / list request is SENT. */
  beginRequest: () => number
  /**
   * Apply a response issued at `seq`; returns whether it became the badge base.
   * Pass `countedIds` for a list snapshot that the caller already filtered by
   * the rows it handled; omit it for a count-only response.
   */
  applySnapshot: (seq: number, count: number, countedIds?: Iterable<number>) => boolean
  /** Take a sequence number when an accept / decline request is SENT. */
  beginAction: () => number
  /** Record a successful accept / decline of invitation `id`. */
  commitHandled: (id: number, actionStartSeq: number) => void
  /** Fetch the authoritative count and apply it in order; never throws. */
  refresh: () => Promise<void>
  /** Drop every in-flight request (count-only AND list) and the current base (logout / user change). */
  invalidate: () => void
}

export function createPendingInvitationCounter(
  options: PendingInvitationCounterOptions,
): PendingInvitationCounter {
  const { getCount, setCount, fetchCount } = options

  // Monotonic; shared by requests and actions so they are totally ordered.
  let issueSeq = 0
  // Seq of the server snapshot currently forming the badge base.
  let serverAppliedSeq = 0
  // Ids counted by that snapshot when it came from the list GET; null when it
  // came from the count endpoint (membership of a given row is then unknown).
  let serverCountedIds: Set<number> | null = null
  // Floor 1, set by invalidate() (logout / user change): responses of EITHER
  // kind whose request seq is below it belong to an old session and are dropped.
  let invalidatedBelow = 0
  // Floor 2, set by commitHandled(): COUNT-ONLY responses below it may still
  // count the row that was just handled and cannot be filtered, so they are
  // dropped. List snapshots ignore this floor: the dialog removes every
  // handled id before offering them, so they cannot re-count a handled row.
  let discardBelow = 0

  /** Ordering rule: every send takes the next seq. */
  const beginRequest = (): number => ++issueSeq

  /**
   * Ordering rule: apply only a response newer than the current base and not
   * issued before the last invalidation. A count-only response (no
   * `countedIds`) must also not predate the last committed action; a list
   * snapshot (`countedIds` given, already filtered by handled ids) may.
   */
  const applySnapshot = (seq: number, count: number, countedIds?: Iterable<number>): boolean => {
    if (seq <= serverAppliedSeq || seq < invalidatedBelow) return false
    if (!countedIds && seq < discardBelow) return false
    serverAppliedSeq = seq
    serverCountedIds = countedIds ? new Set(countedIds) : null
    setCount(count)
    return true
  }

  /** Same sequence as requests: lets commitHandled tell "before" from "after" the action. */
  const beginAction = (): number => ++issueSeq

  /**
   * Ordering rule: decrement only when the current base certainly still counts
   * the row (base older than the action, or its id list contains the row).
   * Ambiguous bases are left alone; the authoritative refresh below settles them.
   */
  const commitHandled = (id: number, actionStartSeq: number): void => {
    const successSeq = ++issueSeq
    const stillCounted = serverAppliedSeq < actionStartSeq || (serverCountedIds?.has(id) ?? false)
    if (stillCounted) {
      setCount(Math.max(0, getCount() - 1))
      // A repeated commit for the same row must not decrement again.
      serverCountedIds?.delete(id)
    }
    // Anything sent before the server committed this action may predate it.
    discardBelow = Math.max(discardBelow, successSeq)
    void refresh()
  }

  /** Ordering rule: the request is issued now, so it is newer than everything before it. */
  const refresh = async (): Promise<void> => {
    const seq = beginRequest()
    try {
      const count = await fetchCount()
      if (count != null) applySnapshot(seq, count)
    } catch {
      // best-effort; keep the last known value
    }
  }

  /** Every in-flight request becomes stale and the next fresh snapshot applies. */
  const invalidate = (): void => {
    invalidatedBelow = ++issueSeq
    serverAppliedSeq = 0
    serverCountedIds = null
  }

  return { beginRequest, applySnapshot, beginAction, commitHandled, refresh, invalidate }
}
