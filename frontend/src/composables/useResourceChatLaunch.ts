import { computed, onScopeDispose, reactive, watch } from 'vue'

interface LaunchOptions<T, E extends string> {
  context: () => string
  key: (resource: T) => string
  validate: (resource: T) => Promise<E | undefined>
  create: (resource: T) => Promise<string>
  open: (sessionId: string, resource: T, context: string) => Promise<void>
  onError: (error: E | 'retry') => void
  single?: boolean
}

export function useResourceChatLaunch<T, E extends string>(options: LaunchOptions<T, E>) {
  const pending = reactive(new Set<string>())
  const createdSessions = new Map<string, string>()
  let generation = 0

  function reset() {
    generation++
    createdSessions.clear()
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
      let sessionId = createdSessions.get(key)
      if (!sessionId) {
        sessionId = await options.create(resource)
        if (current !== generation) return
        createdSessions.set(key, sessionId)
      }
      await options.open(sessionId, resource, context)
      if (current === generation) createdSessions.delete(key)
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
