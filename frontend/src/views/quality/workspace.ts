import { inject, onScopeDispose, ref, type InjectionKey } from 'vue'
import { query, statusOf, submit, type Anchor, type Features, type Incident, type Library, type Page, type Policy, type RecordID, type Scope, type Member, type TestDetail } from '@/api/quality'
import { generateUUID } from '@/api/embed'
import { useLabels } from './useLabels'

export type Tab = 'probe' | 'cases' | 'runs'
export interface Seed {
  question?: string
  scope?: Scope
  anchor?: Anchor
  incident?: Incident
  caseId?: string
  source?: string
  repair?: string
  run?: string
  sub?: 'test' | 'suite' | 'launch' | 'report'
  profile?: string
  mode?: string
  limit?: number
  derived?: TestDetail
  editTest?: string
  requiredTests?: Member[]
  overrides?: Policy
}
export interface Workspace {
  kb: Library
  user: string
  features: Features
  seed: Seed
  docNames: Record<string, string>
  rememberDocs: (items: { id: string; title?: string; file_name?: string; name?: string }[]) => void
  docName: (id?: string) => string
  open: (tab: Tab, seed?: Seed) => void
  syncQuery: (patch: Record<string, string | undefined>) => void
  invalidate: (status: number) => void
}
export const workspace: InjectionKey<Workspace> = Symbol('quality-workspace')
export const pathID = encodeURIComponent

export function useWorkspace() {
  const ws = inject(workspace)!
  const label = useLabels()
  const error = ref('')
  const busy = ref(false)
  const controller = new AbortController()
  const signal = controller.signal
  onScopeDispose(() => controller.abort())

  async function run(action: () => Promise<void>, quiet = false) {
    if (signal.aborted || busy.value) return
    if (!quiet) busy.value = true
    error.value = ''
    try {
      await action()
    } catch (e) {
      if (signal.aborted) return
      const code = statusOf(e)
      if ([401, 403, 404, 410, 412].includes(code)) ws.invalidate(code)
      else if (code === 400) error.value = label('请检查必填项、参数范围或当前模式支持的设置。', 'Check required fields, ranges and supported settings.')
      else if (code === 409) error.value = label('状态或版本不匹配，请刷新后重新确认。', 'State or version changed. Refresh to confirm.')
      else if (code === 429) error.value = label('工作区已达到并发或容量上限，请缩小范围或稍后重试。', 'Workspace limit reached. Narrow the scope or try later.')
      else error.value = label('请求未完成，请稍后重试。', 'Request failed. Please try again.')
    } finally {
      if (!quiet) busy.value = false
    }
  }
  function read<T>(url: string) { return query<T>(url, signal) }
  // An ambiguous network failure may have committed. Retry the identical intent
  // with its original key. Keep this state local to the mounted form.
  let pending: { intent: string; key: string } | undefined
  async function send<T = RecordID>(url: string, payload: unknown, version?: number, method?: 'post' | 'put' | 'patch') {
    const intent = JSON.stringify([method, url, version, payload])
    if (pending?.intent !== intent) pending = { intent, key: generateUUID() }
    const write = pending
    try {
      const response = await submit<T>(url, payload, { version, method, signal, key: write.key })
      if (pending === write) pending = undefined
      return response
    } catch (e) {
      const status = statusOf(e)
      if (pending === write && status >= 400 && status < 500 && status !== 408) pending = undefined
      throw e
    }
  }
  async function list<T>(path: string, filters: Record<string, string> = {}, next = '') {
    const params = new URLSearchParams({ ...filters, kb_id: ws.kb.id, limit: '100', cursor: next })
    return read<Page<T>>(path + '?' + params)
  }
  return { ...ws, label, busy, run, error, read, send, list, signal }
}

export function rowsOf<T>(value: unknown): T[] {
  if (Array.isArray(value)) return value as T[]
  const data = (value as { data?: unknown })?.data
  return Array.isArray(data) ? data as T[] : []
}

export const profiles = ['search_api', 'quick', 'agent_tool']
export const diagnostics = ['scope', 'chunk', 'recall', 'fusion', 'rerank', 'budget', 'citation', 'answer', 'content', 'service', 'permission', 'insufficient']
export const levels = ['low', 'normal', 'high', 'critical']
export function lines(s: string) { return s.split('\n').map(v => v.trim()).filter(Boolean) }
export function percentage(n: number, d = 1) { return d ? (100 * n / d).toFixed(1) + '%' : '—' }
export function shortID(id?: string, len = 8) { return id ? (id.length > len ? id.slice(0, len) : id) : '—' }
