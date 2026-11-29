import { onScopeDispose, ref, watch } from 'vue'

type CheckResult = 'unavailable' | 'unconfigured' | 'noChatModel' | 'agentDisabled'
type LaunchError = CheckResult | 'retry'

interface LaunchOptions {
  context: () => string
  validate: (kbId: string) => Promise<CheckResult | undefined>
  create: (kbId: string) => Promise<string>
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
        sessionId = await options.create(kbId)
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

export function knowledgeBaseQuickChatContext(userId: string | undefined, tenantId: number | string | null | undefined) {
  return userId && tenantId != null ? JSON.stringify([userId, tenantId]) : ''
}
