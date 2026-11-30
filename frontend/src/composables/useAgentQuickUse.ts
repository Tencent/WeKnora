import { listSharedAgents } from '@/api/organization'
import { useChatResourcesStore } from '@/stores/chatResources'
import { resolveAgentChat, type AgentChatCheck, type AgentChatIdentity } from '@/utils/agentQuickUse'

import { createResourceChatRetryCache } from './useResourceChatLaunch'

export const agentChatRetryCache = createResourceChatRetryCache()

export function useAgentQuickUse() {
  const resources = useChatResourcesStore()

  return async function validate(identity: AgentChatIdentity): Promise<AgentChatCheck> {
    if (identity.sourceTenantId) {
      const response = await listSharedAgents()
      if (!response.success || !response.data) throw new Error('Could not refresh shared agents')
      return resolveAgentChat(identity, [], [], response.data, [])
    }
    await Promise.all([resources.ensureAgents(true), resources.ensureModels(true)])
    return resolveAgentChat(identity, resources.agents, resources.disabledOwnAgentIds, [], resources.allModels)
  }
}
