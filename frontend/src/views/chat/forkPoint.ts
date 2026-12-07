/**
 * Fork affordance rules, kept as a pure function so they can be tested without
 * mounting the chat view.
 *
 * The backend re-derives all of this; this is purely so the UI can show the
 * right button state without an extra round trip.
 *
 * User messages fork *at* the question (history excludes it, composer prefills
 * it). Assistant messages fork *after* the answer (history includes it).
 */

export interface ForkCandidateMessage {
  id?: unknown
  role?: unknown
  is_completed?: unknown
}

export interface ForkAffordance {
  /** Whether the fork button should be offered on this message at all. */
  canFork: boolean
}

const REFUSED: ForkAffordance = { canFork: false }

export function resolveForkAffordance(
  messages: ForkCandidateMessage[],
  messageId: string,
): ForkAffordance {
  const index = messages.findIndex((m) => m.id === messageId)
  if (index < 0) {
    return REFUSED
  }

  // A turn still streaming means the source session holds an active sandbox
  // lease. The backend would answer 409, so do not offer the button.
  if (messages.some((m) => m.role === 'assistant' && m.is_completed === false)) {
    return REFUSED
  }

  const target = messages[index]
  if (target.role === 'assistant' || target.role === 'user') {
    return { canFork: true }
  }
  return REFUSED
}

/**
 * Every id `resolveForkAffordance` would accept, derived in one pass.
 *
 * The chat template asks for fork affordance once per rendered row, so the
 * per-id form costs two transcript scans per row and re-runs on every streamed
 * token. This computes the same answer for the whole transcript at once.
 */
export function forkableMessageIds(messages: ForkCandidateMessage[]): Set<unknown> {
  const ids = new Set<unknown>()
  // A turn still streaming means the source session holds an active sandbox
  // lease. The backend would answer 409, so do not offer the button.
  if (messages.some((m) => m.role === 'assistant' && m.is_completed === false)) {
    return ids
  }
  // `findIndex` resolves an id to the first row carrying it; keep that when a
  // transcript ever repeats one.
  const seen = new Set<unknown>()
  for (const message of messages) {
    if (seen.has(message.id)) continue
    seen.add(message.id)
    if (message.role === 'assistant' || message.role === 'user') ids.add(message.id)
  }
  return ids
}
