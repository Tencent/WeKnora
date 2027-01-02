import type { AgentUseAccess, AgentUseAccessRole } from '@/api/agent'

// Shared, UI-only helpers for the administrator-managed agent usage allowlist.
// The server remains the source of truth for authorization and validation.
export const AGENT_USE_ACCESS_ROLES: readonly AgentUseAccessRole[] = ['viewer', 'contributor']
export const AGENT_USE_ACCESS_MAX_USERS = 200

export interface AgentUseAccessFormState {
  mode: 'workspace' | 'restricted'
  userIds: string[]
  roles: AgentUseAccessRole[]
}

export type AgentUseAccessErrorKey = 'forbidden' | 'notFound' | 'invalid' | 'unknown'

const ROLE_SET = new Set<string>(AGENT_USE_ACCESS_ROLES)

export function normalizeUseAccessPolicy(policy?: AgentUseAccess | null): AgentUseAccessFormState {
  const mode = policy?.mode === 'restricted' ? 'restricted' : 'workspace'
  const userIds = mode === 'restricted' && Array.isArray(policy?.user_ids)
    ? [...new Set(policy!.user_ids.filter((id): id is string => typeof id === 'string' && id.trim() !== ''))]
      .slice(0, AGENT_USE_ACCESS_MAX_USERS)
    : []
  const roles = mode === 'restricted' && Array.isArray(policy?.roles)
    ? [...new Set(policy!.roles.filter((role): role is AgentUseAccessRole => ROLE_SET.has(role)))]
    : []
  return { mode, userIds, roles }
}

export function buildUseAccessPayload(state: AgentUseAccessFormState): AgentUseAccess {
  if (state.mode !== 'restricted') {
    return { mode: 'workspace' }
  }
  const userIds = [...new Set(state.userIds.map((id) => id.trim()).filter(Boolean))]
    .slice(0, AGENT_USE_ACCESS_MAX_USERS)
  const roles = AGENT_USE_ACCESS_ROLES.filter((role) => state.roles.includes(role))
  const payload: AgentUseAccess = { mode: 'restricted' }
  if (userIds.length > 0) payload.user_ids = userIds
  if (roles.length > 0) payload.roles = [...roles]
  return payload
}

export function useAccessErrorKey(error: unknown): AgentUseAccessErrorKey {
  const e = error as { status?: unknown; response?: { status?: unknown }; message?: unknown; error?: unknown } | null
  const status = Number(e?.status ?? e?.response?.status ?? 0)
  const raw = e?.message ?? (typeof e?.error === 'string' ? e.error : (e?.error as { message?: unknown } | undefined)?.message)
  const message = String(raw ?? '')
  if (status === 403 || /administrator required|forbidden/i.test(message)) return 'forbidden'
  if (status === 404 || /agent not found|not found/i.test(message)) return 'notFound'
  if (status === 400 || /invalid usage policy/i.test(message)) return 'invalid'
  return 'unknown'
}
