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
