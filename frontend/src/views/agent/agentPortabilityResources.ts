import { listKnowledgeBases } from '../../api/knowledge-base'
import { listModels } from '../../api/model'
import type { AgentResource, AgentResources } from './agentPortability'

export async function loadAgentResources(): Promise<AgentResources> {
  const [models, response] = await Promise.all([listModels(), listKnowledgeBases()])
  const knowledgeBases = (response as { data?: unknown }).data
  if (!Array.isArray(knowledgeBases)) throw new Error('Could not load knowledge bases')
  return {
    models: models.flatMap((model): AgentResource[] => {
      if (!model.id || (model.type !== 'KnowledgeQA' && model.type !== 'Rerank')) return []
      return [{ id: model.id, name: model.name, kind: model.type, label: model.display_name }]
    }),
    knowledgeBases: knowledgeBases.flatMap((kb): AgentResource[] => {
      const kind = kb?.type || 'document'
      if (typeof kb?.id !== 'string' || typeof kb?.name !== 'string'
        || (kind !== 'document' && kind !== 'faq' && kind !== 'wiki')) return []
      return [{ id: kb.id, name: kb.name, kind }]
    }),
  }
}
