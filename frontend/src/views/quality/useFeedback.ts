import { onScopeDispose, provide, reactive, ref, watch, type InjectionKey } from 'vue'
import { expired, query, statusOf, submit, web, type Channel, type Features, type Feedback, type SharePreview, type Share } from '@/api/quality'

interface Context {
  session: string
  identity: string
  embed?: Channel
  withdrawOnly?: boolean
}
type Row = { role?: string; id?: unknown; assistant_message_id?: unknown; is_completed?: boolean; steerForked?: boolean; run_state?: string; persistence_error?: string }

export function feedbackID(m: Row) {
  const id = m.assistant_message_id || m.id
  return typeof id === 'string' && id.length <= 36 && m.role === 'assistant' && m.is_completed && !m.steerForked && !m.run_state && !m.persistence_error ? id : ''
}

export const answerFeedback: InjectionKey<ReturnType<typeof provideFeedback>> = Symbol('answerFeedback')

// One controller per mounted conversation. No transcript or vote cache is
// shared between sessions. Increment the generation before any identity swap.
export function provideFeedback(messages: Row[], context: () => Context | null) {
  const states = reactive(new Map<string, Feedback>())
  const saving = reactive(new Set<string>())
  const pending = new Set<string>()
  const generation = ref(0)
  const enabled = ref(false)
  let abort = new AbortController()
  let base = ''
  let channel = web
  let withdrawOnly = false
  let visible = new Set<string>()

  function clear() {
    abort.abort()
    abort = new AbortController()
    generation.value++
    enabled.value = false
    states.clear()
    pending.clear()
    saving.clear()
    channel = web
    withdrawOnly = false
    visible.clear()
    base = ''
  }

  async function load(ids: string[]) {
    const current = generation.value
    ids.forEach(id => pending.add(id))
    for (let i = 0; i < ids.length; i += 50) {
      const batch = ids.slice(i, i + 50)
      try {
        const rows = await submit<Feedback[]>(base + '/feedback-query', { message_ids: batch }, { channel, signal: abort.signal })
        if (current !== generation.value) return
        for (const row of rows) {
          if (visible.has(row.message_id) && batch.includes(row.message_id) && row.version >= (states.get(row.message_id)?.version ?? 0)) {
            states.set(row.message_id, withdrawOnly ? { ...row, withdraw_only: true } : row)
          }
        }
      } catch (e) {
        if (current !== generation.value) return
        if (expired(e)) {
          if (statusOf(e) === 404) {
            batch.forEach(id => states.delete(id))
            continue
          }
          clear()
          return
        }
      } finally {
        if (current === generation.value) batch.forEach(id => pending.delete(id))
      }
    }
  }

  watch(context, async value => {
    clear()
    if (!value?.session || !value.identity) return
    const current = generation.value
    channel = value.embed ?? web
    base = '/sessions/' + encodeURIComponent(value.session)
    try {
      const flags = value.embed ? undefined : await query<Features>('/features', abort.signal)
      if (current !== generation.value) return
      withdrawOnly = value.embed ? Boolean(value.withdrawOnly) : !flags?.feedback
      enabled.value = Boolean(value.embed || flags?.feedback || flags?.withdrawal)
    } catch {
      if (current === generation.value) clear()
    }
  }, { immediate: true, flush: 'sync' })

  watch(() => enabled.value ? messages.map(feedbackID).filter(Boolean) : [], ids => {
    visible = new Set(ids)
    for (const id of states.keys()) if (!visible.has(id)) states.delete(id)
    if (enabled.value) void load([...visible].filter(id => !states.has(id) && !pending.has(id)))
  }, { immediate: true })

  function path(id: string) { return base + '/messages/' + encodeURIComponent(id) }
  function preview(id: string) { return query<SharePreview>(path(id) + '/share-preview', abort.signal) }
  async function save(id: string, vote: Feedback['vote'], reasons: string[], share: Share) {
    const old = states.get(id)
    if (!old || saving.has(id) || (old.withdraw_only && vote)) return
    saving.add(id)
    const current = generation.value
    try {
      const r = await submit(path(id) + '/feedback', vote ? { vote, reasons, share } : {}, {
        channel, version: old.version, method: vote ? 'put' : 'delete', signal: abort.signal,
      })
      if (current !== generation.value || !visible.has(id)) return
      states.set(id, { message_id: id, version: r.version, vote, reasons, withdraw_only: old.withdraw_only,
        share_state: share.enabled ? 'shared' : 'private' })
    } catch (e) {
      if (current !== generation.value) return
      if (expired(e)) clear()
      else if ([409, 412].includes(statusOf(e))) await load([id])
      throw e
    } finally {
      if (current === generation.value) saving.delete(id)
    }
  }
  onScopeDispose(clear)
  const api = { generation, states, saving, save, preview, clear }
  provide(answerFeedback, api)
  return api
}
