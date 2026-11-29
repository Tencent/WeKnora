import { computed, onScopeDispose, reactive, watch } from 'vue'

// Keep the creation promise so a remount can reuse even a request that
// resolved after the initiating list unmounted.
export function createResourceChatRetryCache() {
  return new Map<string, Promise<string>>()
}

interface LaunchOptions<T, E extends string> {
  context: () => string
  key: (resource: T) => string
  validate: (resource: T) => Promise<E | undefined>
  create: (resource: T) => Promise<string>
  open: (sessionId: string, resource: T, context: string) => Promise<void | boolean>
  onError: (error: E | 'retry') => void
  single?: boolean
  retryCache?: ReturnType<typeof createResourceChatRetryCache>
}

export function useResourceChatLaunch<T, E extends string>(options: LaunchOptions<T, E>) {
  const pending = reactive(new Set<string>())
  const createdSessions = options.retryCache ?? createResourceChatRetryCache()
  let generation = 0

  function reset() {
    generation++
    if (!options.retryCache) createdSessions.clear()
    pending.clear()
  }

  watch(options.context, reset, { flush: 'sync' })
  onScopeDispose(reset)

  async function start(resource: T) {
    const context = options.context()
    const key = options.key(resource)
    if (!context || !key || pending.has(key) || (options.single && pending.size)) return
    const current = generation
    pending.add(key)
    try {
      const unavailable = await options.validate(resource)
      if (current !== generation) return
      if (unavailable) {
        options.onError(unavailable)
        return
      }
      const cacheKey = JSON.stringify([context, key])
      let creation = createdSessions.get(cacheKey)
      if (!creation) {
        creation = options.create(resource)
        createdSessions.set(cacheKey, creation)
      }
      let sessionId: string
      try {
        sessionId = await creation
      } catch (error) {
        if (createdSessions.get(cacheKey) === creation) createdSessions.delete(cacheKey)
        throw error
      }
      if (current !== generation) return
      const opened = await options.open(sessionId, resource, context)
      if (opened !== false && createdSessions.get(cacheKey) === creation) createdSessions.delete(cacheKey)
    } catch {
      if (current === generation) options.onError('retry')
    } finally {
      if (current === generation) pending.delete(key)
    }
  }

  return {
    firstPending: computed(() => pending.values().next().value ?? ''),
    isPending: (resource: T) => pending.has(options.key(resource)),
    start,
  }
}
