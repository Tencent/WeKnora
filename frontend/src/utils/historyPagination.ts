import { toRaw } from 'vue'

export interface MessageHistoryPosition {
  beforeTime: string
  cursor?: string
  seenCursors: ReadonlySet<string>
}

export function createMessageHistoryPosition(beforeTime = ''): MessageHistoryPosition {
  return { beforeTime, seenCursors: new Set() }
}

// Keep the server token opaque. Once advertised, losing it is a failed page,
// not an invitation to fall back to the lossy timestamp-only protocol.
export function advanceMessageHistoryPosition(
  previous: MessageHistoryPosition,
  response: { next_cursor?: unknown },
  messages: readonly { created_at?: unknown }[],
  pageSize: number,
): { position: MessageHistoryPosition; hasMore: boolean; cursorAdvanced: boolean } {
  const cursor = response.next_cursor
  if (cursor !== undefined) {
    if (typeof cursor !== 'string'
      || (cursor !== '' && (messages.length === 0 || previous.seenCursors.has(cursor)))) {
      throw new Error('Session history cursor did not advance')
    }
    const seenCursors = new Set(previous.seenCursors)
    if (cursor) seenCursors.add(cursor)
    return {
      position: { beforeTime: '', cursor, seenCursors },
      hasMore: cursor !== '',
      cursorAdvanced: true,
    }
  }
  if (previous.cursor !== undefined) throw new Error('Session history cursor is missing')

  const oldestTime = messages[0]?.created_at
  const beforeTime = typeof oldestTime === 'string' ? oldestTime : ''
  const cursorAdvanced = messages.length < pageSize || (!!beforeTime && beforeTime !== previous.beforeTime)
  return {
    position: { ...previous, beforeTime },
    hasMore: messages.length >= pageSize && cursorAdvanced,
    cursorAdvanced,
  }
}


type HistoryMessage = {
  id?: unknown
  role?: unknown
  request_id?: unknown
  assistant_message_id?: unknown
  is_completed?: unknown
}

// Only known, inactive server rows belong to the requested snapshot. Local
// placeholders and the live turn remain owned by the writer, even before IDs bind.
export function captureHistorySnapshot<T extends HistoryMessage>(
  messages: readonly T[],
  activeStream?: { assistantId: string },
): Set<T> {
  const owned = new Set<T>()
  for (const message of messages) {
    if (typeof message.id === 'string' && message.id) owned.add(toRaw(message))
  }
  if (activeStream) {
    const reverse = [...messages].reverse()
    const assistant = reverse.find(message => message.role === 'assistant' && activeStream.assistantId
      && [message.id, message.request_id, message.assistant_message_id].includes(activeStream.assistantId))
      || reverse.find(message => message.role === 'assistant' && message.is_completed === false)
    const user = reverse.find(message => message.role === 'user')
    if (assistant) owned.delete(toRaw(assistant))
    if (user) owned.delete(toRaw(user))
  }
  return owned
}

export function replaceHistorySnapshot<T extends HistoryMessage>(messages: T[], owned: ReadonlySet<T>): T[] {
  const retained = messages.filter(message => !owned.has(toRaw(message)))
  messages.splice(0, messages.length, ...retained)
  return retained
}

// A late server-ID binding can reveal that a normalized history row is the
// same message as a live object. Keep that object at the ID's first known slot.
export function dedupeHistoryMessages<T extends HistoryMessage>(
  messages: T[],
  live: WeakSet<T>,
  snapshot?: readonly HistoryMessage[],
): void {
  const byId = new Map<string, T>()
  for (const message of messages) {
    if (typeof message.id !== 'string' || !message.id) continue
    const previous = byId.get(message.id)
    if (!previous || (!live.has(toRaw(previous)) && live.has(toRaw(message)))) byId.set(message.id, message)
  }
  const seen = new Set<string>()
  let unique: T[] = []
  for (const message of messages) {
    if (typeof message.id !== 'string' || !message.id) {
      unique.push(message)
    } else if (!seen.has(message.id)) {
      seen.add(message.id)
      unique.push(byId.get(message.id) ?? message)
    }
  }
  if (snapshot) {
    const ids = snapshot.map(message => message.id).filter((id): id is string => typeof id === 'string' && !!id)
    const snapshotIds = new Set(ids)
    if (unique.some(message => live.has(toRaw(message)) && typeof message.id === 'string' && snapshotIds.has(message.id))) {
      const placed = new Set<string>()
      const ordered: T[] = []
      for (const id of ids) {
        const message = byId.get(id)
        if (message && !placed.has(id)) { ordered.push(message); placed.add(id) }
      }
      unique = ordered.concat(unique.filter(message => typeof message.id !== 'string' || !placed.has(message.id)))
    }
  }
  if (unique.length !== messages.length || unique.some((message, index) => message !== messages[index])) {
    messages.splice(0, messages.length, ...unique)
  }
}
