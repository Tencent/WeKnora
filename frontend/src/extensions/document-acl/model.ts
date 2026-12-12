export type ACLMode = 'inherit' | 'restricted' | 'external'
export type ACLSubjectType = 'user' | 'external_user' | 'external_group' | 'external_org' | 'api_key' | 'mcp_endpoint'
export interface ACLSubject {
  type: ACLSubjectType
  id: string
  identity_namespace?: string
}
export interface ACLState {
  mode: ACLMode
  status: string
  version: number
  subjects: ACLSubject[]
  source_id?: string
  source_revision?: string
  expires_at?: string | null
}
export interface ACLUpdate {
  mode: 'inherit' | 'restricted'
  expected_version: number
  subjects: ACLSubject[]
}

export function subjectKey(subject: ACLSubject): string {
  return JSON.stringify([subject.type, subject.identity_namespace ?? '', subject.id])
}

export function buildUpdate(state: ACLState, mode: ACLUpdate['mode'], subjects: ACLSubject[]): ACLUpdate {
  if ((state.mode !== 'inherit' && state.mode !== 'restricted') || !Number.isSafeInteger(state.version) || state.version < 0 || !['inherit', 'restricted'].includes(mode)) {
    throw new Error('invalid ACL update')
  }
  if (mode === 'inherit') return { mode, expected_version: state.version, subjects: [] }
  const seen = new Set<string>()
  for (const subject of subjects) {
    const external = ['external_user', 'external_group', 'external_org'].includes(subject.type)
    if (!['user', 'api_key', 'mcp_endpoint', 'external_user', 'external_group', 'external_org'].includes(subject.type)
      || !subject.id || subject.id.trim() !== subject.id
      || (external ? !subject.identity_namespace || subject.identity_namespace.trim() !== subject.identity_namespace : !!subject.identity_namespace)
      || seen.has(subjectKey(subject))) throw new Error('invalid ACL subject')
    seen.add(subjectKey(subject))
  }
  return { mode, expected_version: state.version, subjects: subjects.map(subject => ({ ...subject })) }
}

export interface ACLListStatus extends Pick<ACLState, 'mode' | 'status' | 'expires_at'> {
  tenant_id: number
  can_manage: boolean
}

export function aclErrorKey(error: unknown, fallback: 'loadFailed' | 'saveFailed') {
  const failure = error as { status?: number; message?: string } | null
  if (failure?.status === 403) return 'forbidden'
  if (failure?.status === 404) return 'gone'
  if (failure?.status !== 409) return fallback
  return failure.message === 'knowledge base copy in progress' || failure.message === 'document move in progress'
    ? 'busy' : 'conflict'
}

export function accessWarning(mode: ACLUpdate['mode'], subjects: ACLSubject[], userId: string) {
  if (mode === 'inherit') return 'restoreWarning'
  if (!subjects.length) return 'emptyWarning'
  return subjects.some(s => s.type === 'user' && s.id === userId) ? '' : 'selfWarning'
}

export function hasChanges(state: ACLState, mode: ACLUpdate['mode'], subjects: ACLSubject[]) {
  if (state.mode === 'external') return false
  if (state.mode !== mode) return true
  if (mode === 'inherit') return false
  const previous = new Set(state.subjects.map(subjectKey))
  return subjects.length !== previous.size || subjects.some(s => !previous.has(subjectKey(s)))
}

export interface BatchTarget { id: string; title: string; skip?: 'externalHint' | 'forbidden' }
export type BatchAction = 'add' | 'remove' | 'replace' | 'inherit'
export function difference(before: ACLSubject[], after: ACLSubject[]) {
  const oldKeys = new Set(before.map(subjectKey))
  const newKeys = new Set(after.map(subjectKey))
  return {
    added: after.filter(s => !oldKeys.has(subjectKey(s))),
    removed: before.filter(s => !newKeys.has(subjectKey(s))),
  }
}

type PlannedChange =
  | { skip: 'externalHint' | 'skipInherited' | 'selectFirst' | 'unchanged'; update?: never; added?: never; removed?: never }
  | { skip?: never; update: ACLUpdate; added: ACLSubject[]; removed: ACLSubject[] }

export function planChange(state: ACLState, action: BatchAction, chosen: ACLSubject[]): PlannedChange {
  if (state.mode === 'external') return { skip: 'externalHint' } as const
  if ((action === 'add' || action === 'remove') && state.mode === 'inherit') return { skip: 'skipInherited' } as const
  if (action !== 'inherit' && !chosen.length) return { skip: 'selectFirst' } as const
  const before = state.subjects
  const selected = new Set(chosen.map(subjectKey))
  const next = action === 'add' ? [...before, ...difference(before, chosen).added]
    : action === 'remove' ? before.filter(s => !selected.has(subjectKey(s)))
    : action === 'replace' ? chosen : []
  const mode = action === 'inherit' ? 'inherit' : 'restricted'
  if (!hasChanges(state, mode, next)) return { skip: 'unchanged' } as const
  return { update: buildUpdate(state, mode, next), ...difference(before, next) }
}
