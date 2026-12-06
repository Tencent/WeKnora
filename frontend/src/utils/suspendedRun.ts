import type { InjectionKey, Ref } from 'vue'
import type { useChatStreamHandler, UseChatStreamHandlerOptions } from '../composables/useChatStreamHandler'
import { persistedAssistantId, type ChatMessage } from './steerStreamFork'

/**
 * Provided by a chat view: re-attaches to a suspended run after its prompt was
 * answered and the server resumed it. Takes the prompt's pending id.
 */
export const resumeSuspendedRunKey: InjectionKey<(pendingId: string) => void> = Symbol('resumeSuspendedRun')

/** The history API returns pages oldest first. The requested turn can be on
 * an earlier page after the user has steered a long-running conversation. */
export async function findPromptHistoryRow<T extends { id?: unknown; created_at?: unknown }>(
  messageId: string,
  pageSize: number,
  loadPage: (before: string) => Promise<T[]>,
  isCurrent: () => boolean,
): Promise<T | undefined> {
  let before = ''
  while (isCurrent()) {
    const rows = await loadPage(before)
    if (!isCurrent()) return
    const target = rows.find(row => row.id === messageId)
    if (target) return target
    const next = String(rows[0]?.created_at || '')
    if (rows.length < pageSize || !next || next === before) return
    before = next
  }
}

type FollowOptions = Pick<UseChatStreamHandlerOptions, 'messagesList' | 'isReplying' | 'loading' | 'currentAssistantMessageId'> &
  Pick<ReturnType<typeof useChatStreamHandler>, 'findResumablePrompt' | 'prepareResumedMessage' | 'restorePromptHistory'> & {
    getSessionId: () => string
    getVersion: () => number
    isStreaming: Ref<boolean>
    error: Ref<string | null>
    drainStream: (timeoutMs: number) => Promise<boolean>
    closeStream: () => void
    pageSize: () => number
    loadPage: (sessionId: string, before: string) => Promise<ChatMessage[]>
    attach: (sessionId: string, messageId: string, pendingId: string) => Promise<void>
    onFailure: (reason: string | null) => void
    /** How long a history-capable client can still follow a run after SSE becomes unavailable. */
    historyFallbackMs?: number
    isPermanentHistoryError?: (err: unknown) => boolean
    onSettledHistory?: (message: ChatMessage) => void
  }

/** A successful answer POST may arrive before the previous SSE reaches EOF.
 * The views supply their authenticated endpoints and use the same handoff. */
export function createSuspendedRunFollow(o: FollowOptions) {
  const followed = new Set<string>()
  let owner: { sessionId: string; version: number } | undefined
  const isFollowing = () => !!owner && owner.sessionId === o.getSessionId() && owner.version === o.getVersion()
  const cancel = () => { owner = undefined }
  const reset = () => { cancel(); followed.clear() }
  const settle = () => {
    o.isReplying.value = false
    o.loading.value = false
    o.currentAssistantMessageId.value = ''
  }

  const follow = async (pendingId: string) => {
    const sessionId = o.getSessionId()
    const messageId = persistedAssistantId(o.findResumablePrompt(pendingId, sessionId))
    if (!sessionId || !messageId || followed.has(pendingId)) return
    if (o.isStreaming.value && !o.isReplying.value) {
      const lastAssistant = o.messagesList.filter(row => row.role === 'assistant').at(-1)
      if (persistedAssistantId(lastAssistant) !== messageId) return
    }

    followed.add(pendingId)
    const run = { sessionId, version: o.getVersion() }
    owner = run
    const isCurrent = () => owner === run && isFollowing()
    const historyDeadline = Date.now() + (o.historyFallbackMs ?? 0)
    const displayedPrompts = new Set<string>()
    let followingHistory = false
    const recover = async (prepareReplay: boolean, useVisitorHistory = false) => {
      let row
      try {
        row = await findPromptHistoryRow(messageId, o.pageSize(), before => o.loadPage(sessionId, before), isCurrent)
      } catch (err) {
        if (isCurrent() && o.isPermanentHistoryError?.(err)) {
          settle()
          o.onFailure(null)
          return true
        }
        console.warn('[Continue Stream] Could not reload the resumed message', err)
        return false
      }
      if (!isCurrent()) return false
      if (!row) {
        if (!useVisitorHistory) return false
        settle()
        o.onFailure(null)
        return true
      }
      const pending = row.pending_prompt as { id?: string } | undefined
      const awaiting = row.run_state === 'awaiting_input'
      if (awaiting ? pending?.id && pending.id !== pendingId : row.is_completed) {
        const restored = o.restorePromptHistory(row, pendingId, false)
        if (!restored) return false
        settle()
        o.onSettledHistory?.(restored)
        return true
      }
      // A new question can already accept an answer while the run is still
      // live. If the GET failed, display it without waiting for suspension.
      // A hot answer has resumed:false, so this same follow must stay alive.
      if (useVisitorHistory && !awaiting && Array.isArray(row.prompt_history)) {
        const open = row.prompt_history.filter(p => p?.id && p.id !== pendingId &&
          p.status === 'pending' && !displayedPrompts.has(p.id))
        if (open.length && o.restorePromptHistory(row, pendingId, false)) {
          open.forEach(p => displayedPrompts.add(p.id))
          followingHistory = true
          return false
        }
      }
      if (prepareReplay) o.restorePromptHistory(row, pendingId, true)
      return false
    }

    try {
      // Keep a late title or tool result; a stuck old connection cannot hold up the answer.
      const clean = await o.drainStream(5000)
      if (!isCurrent()) return
      const current = o.findResumablePrompt(pendingId, sessionId)
      if (!current) return
      if (!clean) o.closeStream()
      o.prepareResumedMessage(current, pendingId)
      if (!clean && await recover(true)) return

      const deadline = Date.now() + 30_000
      for (let attempt = 0; isCurrent(); attempt++) {
        o.isReplying.value = true
        o.currentAssistantMessageId.value = messageId
        await o.attach(sessionId, messageId, pendingId)
        if (!isCurrent()) return
        if (!o.error.value) {
          if (!clean) await recover(false)
          return
        }
        // The buffer can still belong to the old segment or expire after the reply is saved.
        const exhausted = Date.now() >= deadline
        if (attempt % 5 === 0 || exhausted) {
          if (await recover(true, !!o.historyFallbackMs) || !isCurrent()) return
        }
        if (exhausted || followingHistory) break
        await new Promise(resolve => setTimeout(resolve, 500))
      }
      // The attachment deadline bounds reconnect attempts, not server generation.
      // The visitor's signed history can still supply a long-running reply.
      while (isCurrent() && Date.now() < historyDeadline) {
        await new Promise(resolve => setTimeout(resolve, 2000))
        if (!isCurrent() || await recover(false, true)) return
      }
      if (isCurrent()) {
        settle()
        o.onFailure(o.error.value)
      }
    } finally {
      if (owner === run) cancel()
    }
  }
  return { follow, cancel, reset, isFollowing }
}
