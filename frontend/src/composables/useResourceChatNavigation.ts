import { createSessions } from '@/api/chat/index'
import { useMenuStore } from '@/stores/menu'
import { useI18n } from 'vue-i18n'
import { useRouter, type LocationQueryRaw } from 'vue-router'

export function useResourceChatNavigation(context: () => string) {
  const router = useRouter()
  const menuStore = useMenuStore()
  const { t } = useI18n()

  async function create(data?: Parameters<typeof createSessions>[0]) {
    const response = await createSessions(data)
    const id = response?.data?.id
    if (typeof id !== 'string' || !id) throw new Error('Missing session ID')
    return id
  }

  async function open(sessionId: string, expectedContext: string, query?: LocationQueryRaw) {
    if (context() !== expectedContext) return false
    const stopGuard = router.beforeResolve(to => {
      if (to.name !== 'chat' || to.params.chatid !== sessionId) return
      if (context() !== expectedContext ||
          Object.entries(query ?? {}).some(([key, value]) => to.query[key] !== value)) return false

      // Publish before the route changes so the sidebar can add the session
      // to its visible bucket. A canceled navigation may retry the same ID.
      const now = new Date().toISOString()
      menuStore.updatemenuArr({
        title: t('createChat.newSessionTitle'),
        path: 'chat/' + sessionId,
        id: sessionId,
        isMore: false,
        isNoTitle: true,
        created_at: now,
        updated_at: now,
      })
    })
    const failure = await router.push({ name: 'chat', params: { chatid: sessionId }, query }).finally(stopGuard)
    if (context() !== expectedContext) return false
    const current = router.currentRoute.value
    if (failure || current.name !== 'chat' || current.params.chatid !== sessionId ||
        Object.entries(query ?? {}).some(([key, value]) => current.query[key] !== value)) {
      throw new Error('Session navigation failed')
    }

    menuStore.changeIsFirstSession(false)
    return true
  }

  return { create, open }
}
