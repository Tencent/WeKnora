import { getAgentTools } from '../../api/agent'
import { listKnowledgeBases } from '../../api/knowledge-base'
import { listModels } from '../../api/model'
import { listSharedKnowledgeBases } from '../../api/organization'
import type { AgentResource, AgentResources } from './agentPortability'

export interface LoadAgentResourcesOptions {
  includeTools?: boolean
}

function isRagCapableKB(kb: any, kind: 'document' | 'faq' | 'wiki'): boolean {
  const caps = kb?.capabilities
  if (caps && typeof caps === 'object') {
    return Boolean(caps.vector || caps.keyword)
  }
  const strategy = kb?.indexing_strategy
  if (strategy && typeof strategy === 'object') {
    return Boolean(strategy.vector_enabled || strategy.keyword_enabled)
  }
  return kind !== 'wiki'
}

export async function loadAgentResources(options: LoadAgentResourcesOptions = {}): Promise<AgentResources> {
  const [models, response, sharedResponse, toolsResponse] = await Promise.all([
    listModels(),
    listKnowledgeBases(),
    listSharedKnowledgeBases(),
    options.includeTools ? getAgentTools().catch(() => null) : Promise.resolve(null),
  ])
  const knowledgeBases = (response as { data?: unknown }).data
  if (!Array.isArray(knowledgeBases)) throw new Error('Could not load knowledge bases')
  const seenKnowledgeBaseIds = new Set<string>()
  const resolvedKnowledgeBases: AgentResource[] = []
  for (const kb of knowledgeBases) {
    const kind = kb?.type || 'document'
    if (typeof kb?.id !== 'string' || typeof kb?.name !== 'string'
      || (kind !== 'document' && kind !== 'faq' && kind !== 'wiki')
      || seenKnowledgeBaseIds.has(kb.id)) continue
    seenKnowledgeBaseIds.add(kb.id)
    resolvedKnowledgeBases.push({ id: kb.id, name: kb.name, kind, ragCapable: isRagCapableKB(kb, kind) })
  }
  if (!sharedResponse?.success || !Array.isArray(sharedResponse.data)) {
    throw new Error(sharedResponse?.message || 'Could not load shared knowledge bases')
  }
  for (const shared of sharedResponse.data) {
    const kb = shared?.knowledge_base
    const kind = kb?.type || 'document'
    if (typeof kb?.id !== 'string' || typeof kb?.name !== 'string'
      || (kind !== 'document' && kind !== 'faq' && kind !== 'wiki')
      || seenKnowledgeBaseIds.has(kb.id)) continue
    seenKnowledgeBaseIds.add(kb.id)
    const label = shared.org_name ? `${kb.name} (${shared.org_name})` : kb.name
    resolvedKnowledgeBases.push({ id: kb.id, name: kb.name, kind, label, ragCapable: isRagCapableKB(kb, kind) })
  }
  const catalog = toolsResponse?.data
  return {
    models: models.flatMap((model): AgentResource[] => {
      if (!model.id || (model.type !== 'KnowledgeQA' && model.type !== 'Rerank')) return []
      return [{ id: model.id, name: model.name, kind: model.type, label: model.display_name }]
    }),
    knowledgeBases: resolvedKnowledgeBases,
    ...(catalog && Array.isArray(catalog.tools)
      ? {
          availableTools: catalog.tools.map(tool => tool.name),
          switchManagedTools: Array.isArray(catalog.switch_managed_tools) ? catalog.switch_managed_tools : [],
        }
      : {}),
  }
}
