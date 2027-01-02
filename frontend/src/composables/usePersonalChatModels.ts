import { computed, ref, watch } from 'vue'
import { BUILTIN_QUICK_ANSWER_ID } from '@/api/agent'
import type { ModelConfig } from '@/api/model'
import { listOAuthProviders, oauthChanged, personalModels, type OAuthProvider } from '@/api/modelOAuth'
import { useAuthStore } from '@/stores/auth'
import { safeGetItem, safeRemoveItem, safeSetItem } from './preferenceStorage'

const preferenceChanged = 'weknora:personal-chat-preference-changed'

function ownerKey(auth: ReturnType<typeof useAuthStore>) {
  if (!auth.user?.id || !auth.effectiveTenantId) return ''
  return `WeKnora_${auth.user.id}_quick_answer_oauth_${auth.effectiveTenantId}`
}

function agentKey(owner: string, agentId: string) {
  // Preserve existing Quick Answer selections without applying them to other agents.
  return agentId === BUILTIN_QUICK_ANSWER_ID ? owner : owner + ':' + agentId
}

// A grant can be paused or replaced while an agent is closed.
export function reconcilePersonalModels(auth: ReturnType<typeof useAuthStore>, providers: OAuthProvider[]) {
  const owner = ownerKey(auth)
  if (!owner) return
  const active = new Set(personalModels(providers).map(model => model.id))
  let keys = [owner]
  try {
    keys = keys.concat(Object.keys(window.localStorage).filter(key => key.startsWith(owner + ':')))
  } catch { /* Storage may be blocked. The live catalog is still checked below. */ }
  let changed = false
  for (const key of keys) {
    const id = safeGetItem(key)
    if (id && !active.has(id)) {
      safeRemoveItem(key)
      changed = true
    }
  }
  if (changed) window.dispatchEvent(new Event(preferenceChanged))
}

// A new agent can pick a model before it has an ID. Bind it only after creation.
// Never add personal models to chatResources or serialize them on the agent.
export function usePersonalChatModels(active: () => boolean, agentId: () => string) {
  const auth = useAuthStore()
  const models = ref<ModelConfig[]>([])
  const owner = computed(() => active() ? ownerKey(auth) : '')
  const scope = computed(() => owner.value ? agentKey(owner.value, agentId()) : '')
  const revision = ref(0)
  const has = (id: string) => !!id && models.value.some(model => model.id === id)
  const preferred = computed(() => {
    // Re-read both changes from this tab and storage events from other tabs.
    void revision.value
    const id = scope.value && agentId() ? safeGetItem(scope.value) || '' : ''
    return has(id) ? id : ''
  })

  watch(owner, (key, _, onCleanup) => {
    models.value = []
    if (!key) return
    let generation = 0
    const read = () => { revision.value++ }
    const refresh = async () => {
      const current = ++generation
      try {
        const providers = await listOAuthProviders()
        if (current !== generation) return
        models.value = personalModels(providers)
        reconcilePersonalModels(auth, providers)
      } catch {
        if (current === generation) models.value = []
      }
    }
    void refresh()
    window.addEventListener(oauthChanged, refresh)
    window.addEventListener(preferenceChanged, read)
    window.addEventListener('storage', read)
    onCleanup(() => {
      ++generation
      window.removeEventListener(oauthChanged, refresh)
      window.removeEventListener(preferenceChanged, read)
      window.removeEventListener('storage', read)
    })
  }, { immediate: true, flush: 'sync' })

  function savePreference(scopeAtSubmit: string, id: string, createdId?: string) {
    if (!scopeAtSubmit || scope.value !== scopeAtSubmit || (id && !has(id))) return false
    if (createdId && agentId()) return false
    const target = agentId() || createdId
    if (!target) return false
    const key = agentKey(owner.value, target)
    if (id) safeSetItem(key, id)
    else safeRemoveItem(key)
    if ((safeGetItem(key) || '') !== id) return false
    window.dispatchEvent(new Event(preferenceChanged))
    return true
  }
  return { models, preferred, scope, has, savePreference }
}
