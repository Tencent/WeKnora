import { useResourceChatLaunch } from './useResourceChatLaunch'

type CheckResult = 'unavailable' | 'unconfigured' | 'noChatModel' | 'agentDisabled'

interface LaunchOptions {
  context: () => string
  validate: (kbId: string) => Promise<CheckResult | undefined>
  create: (kbId: string) => Promise<string>
  open: (sessionId: string, kbId: string, context: string) => Promise<void>
  onError: (error: CheckResult | 'retry') => void
}

export function useKnowledgeBaseQuickChat(options: LaunchOptions) {
  const { firstPending, start } = useResourceChatLaunch({ ...options, key: id => id, single: true })
  return { pendingKbId: firstPending, start }
}

export function knowledgeBaseQuickChatContext(userId: string | undefined, tenantId: number | string | null | undefined) {
  return userId && tenantId != null ? JSON.stringify([userId, tenantId]) : ''
}
