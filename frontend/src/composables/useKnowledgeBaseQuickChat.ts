import { onScopeDispose, ref, watch } from 'vue'

type CheckResult = 'unavailable' | 'unconfigured' | 'noChatModel' | 'agentDisabled'
type LaunchError = CheckResult | 'retry'

interface LaunchOptions {
  context: () => string
  validate: (kbId: string) => Promise<CheckResult | undefined>
  create: () => Promise<string>
  open: (sessionId: string, kbId: string, context: string) => Promise<void>
  onError: (error: LaunchError) => void
}

export function useKnowledgeBaseQuickChat(options: LaunchOptions) {
  const pendingKbId = ref('')
  const createdSessions = new Map<string, string>()
  let attempt = 0

  function reset() {
    attempt++
    createdSessions.clear()
    pendingKbId.value = ''
  }

  watch(options.context, reset, { flush: 'sync' })
  onScopeDispose(reset)

  async function start(kbId: string) {
    const context = options.context()
    if (!context || pendingKbId.value) return

    const currentAttempt = ++attempt
    pendingKbId.value = kbId
    try {
      const unavailable = await options.validate(kbId)
      if (currentAttempt !== attempt) return
      if (unavailable) {
        options.onError(unavailable)
        return
      }

      let sessionId = createdSessions.get(kbId)
      if (!sessionId) {
        sessionId = await options.create()
        if (currentAttempt !== attempt) return
        createdSessions.set(kbId, sessionId)
      }

      await options.open(sessionId, kbId, context)
      if (currentAttempt === attempt) createdSessions.delete(kbId)
    } catch {
      if (currentAttempt === attempt) options.onError('retry')
    } finally {
      if (currentAttempt === attempt) pendingKbId.value = ''
    }
  }

  return { pendingKbId, start }
}

const entryKey = (sessionId: string, context: string) =>
  'weknora:kb-quick-chat:' + context + ':' + sessionId

// Retain the initial selection on reload or when reopening the empty session.
// Once the server has a last request, regular session hydration takes over.
const memoryEntries = new Map<string, string>()

export function rememberKnowledgeBaseQuickChat(sessionId: string, context: string, kbId: string) {
  const key = entryKey(sessionId, context)
  try {
    sessionStorage.setItem(key, kbId)
  } catch {
    memoryEntries.set(key, kbId)
  }
}

export function readKnowledgeBaseQuickChat(sessionId: string, context: string): string | null {
  if (!sessionId || !context) return null
  const key = entryKey(sessionId, context)
  try {
    return sessionStorage.getItem(key) ?? memoryEntries.get(key) ?? null
  } catch {
    return memoryEntries.get(key) ?? null
  }
}

export function forgetKnowledgeBaseQuickChat(sessionId: string, context: string) {
  const key = entryKey(sessionId, context)
  memoryEntries.delete(key)
  try {
    sessionStorage.removeItem(key)
  } catch {
    // Storage can be unavailable in private or restricted browser contexts.
  }
}

export function knowledgeBaseQuickChatContext(userId: string | undefined, tenantId: number | string | null | undefined) {
  return userId && tenantId != null ? JSON.stringify([userId, tenantId]) : ''
}
