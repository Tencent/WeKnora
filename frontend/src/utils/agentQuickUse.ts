import type { CustomAgent } from '@/api/agent'
import type { SharedAgentInfo } from '@/api/organization'
import type { ModelConfig } from '@/api/model'
import { getAgentNotReadyReasonKeys } from './agent-readiness'

export interface AgentChatIdentity {
  id: string
  sourceTenantId: string | null
}

export type AgentChatProblem = 'disabled' | 'unavailable' | 'unconfigured'
export type AgentChatCheck = { agent: CustomAgent; problem?: never } | { agent?: never; problem: AgentChatProblem }

export function agentChatKey({ id, sourceTenantId }: AgentChatIdentity) {
  return id ? JSON.stringify([id, sourceTenantId]) : ''
}

export function agentChatRoute(query: { agent_id?: unknown; source_tenant_id?: unknown } = {}): AgentChatIdentity | null {
  const id = query.agent_id
  const source = query.source_tenant_id
  if (typeof id !== 'string' || !id) return null
  // A malformed explicit source must fail closed instead of selecting a local Agent.
  return { id, sourceTenantId: source === undefined ? null : typeof source === 'string' && source ? source : 'invalid' }
}

export function agentChatProblem(
  agent: CustomAgent,
  disabled: boolean | undefined,
  sourceTenantId: string | null,
  models?: ModelConfig[],
): AgentChatProblem | undefined {
  if (disabled) return 'disabled'
  if (models || sourceTenantId) {
    const isAgentMode = agent.config?.agent_mode === 'smart-reasoning'
    if (getAgentNotReadyReasonKeys(agent.config, models ?? [], {
      isAgentMode, isSharedAgent: !!sourceTenantId,
    }).length) return 'unconfigured'
  }
}

export function resolveAgentChat(
  { id, sourceTenantId }: AgentChatIdentity,
  own: CustomAgent[],
  disabledOwn: string[],
  shared: SharedAgentInfo[],
  models: ModelConfig[],
): AgentChatCheck {
  const share = sourceTenantId ? shared.find(row => row.agent?.id === id && String(row.source_tenant_id) === sourceTenantId) : undefined
  const agent = sourceTenantId ? share?.agent : own.find(row => row.id === id)
  if (!agent) return { problem: 'unavailable' }
  const problem = agentChatProblem(agent, sourceTenantId ? share?.disabled_by_me : disabledOwn.includes(id), sourceTenantId, models)
  return problem ? { problem } : { agent }
}
