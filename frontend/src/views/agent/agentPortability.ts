import type { CreateAgentRequest, CustomAgent, CustomAgentConfig } from '../../api/agent'

export const maxAgentFileBytes = 1024 * 1024
const format = 'weknora.agent'

type ModelType = 'KnowledgeQA' | 'Rerank'
type KnowledgeType = 'document' | 'faq' | 'wiki'
type ResourceKind = ModelType | KnowledgeType

export interface AgentResource {
  id: string
  name: string
  kind: ResourceKind
  label?: string
}

export interface AgentResources {
  models: AgentResource[]
  knowledgeBases: AgentResource[]
}

interface KnowledgeReference {
  name: string
  kind: KnowledgeType | null
}

type JsonRecord = Record<string, unknown>
const object = (value: unknown): value is JsonRecord =>
  value !== null && typeof value === 'object' && !Array.isArray(value)
const strings = (value: unknown): value is string[] =>
  Array.isArray(value) && value.every(item => typeof item === 'string')
const knowledgeType = (value: unknown): value is KnowledgeType =>
  value === 'document' || value === 'faq' || value === 'wiki'

// Keep the wire format independent of the API response. New API fields are
// excluded until explicitly supported, including identifiers and credentials.
const textFields = [
  'system_prompt', 'context_template', 'rewrite_prompt_system', 'rewrite_prompt_user',
  'fallback_prompt', 'fallback_response',
] as const satisfies readonly (keyof CustomAgentConfig)[]
const booleanFields = [
  'thinking', 'citation_enabled', 'multi_turn_enabled', 'enable_rewrite',
  'enable_query_expansion', 'retain_retrieval_history', 'retrieve_kb_only_when_mentioned',
] as const satisfies readonly (keyof CustomAgentConfig)[]
const integerFields = [
  'max_completion_tokens', 'max_iterations', 'llm_call_timeout',
  'history_turns', 'embedding_top_k', 'rerank_top_k',
] as const satisfies readonly (keyof CustomAgentConfig)[]
const numberFields = ['temperature', 'keyword_threshold', 'vector_threshold', 'rerank_threshold'] as const

function portableConfig(source: JsonRecord, validate = false): CustomAgentConfig {
  const config: CustomAgentConfig = {}
  function copy(key: keyof CustomAgentConfig, accepts: (value: unknown) => boolean) {
    if (!Object.hasOwn(source, key)) return
    const value = source[key]
    if (accepts(value)) Object.assign(config, { [key]: value })
    else if (validate) throw new Error('invalid')
  }
  for (const key of textFields) copy(key, value => typeof value === 'string')
  for (const key of booleanFields) {
    // Go emits null for an unspecified boolean pointer. Keep it unspecified.
    if (source[key] !== null || validate) copy(key, value => typeof value === 'boolean')
  }
  for (const key of integerFields) {
    copy(key, value => typeof value === 'number' && Number.isSafeInteger(value)
      && value >= (key === 'max_iterations' ? -1 : 0))
  }
  for (const key of numberFields) copy(key, value => typeof value === 'number' && Number.isFinite(value))
  copy('agent_mode', value => value === 'quick-answer' || value === 'smart-reasoning')
  copy('agent_type', value => typeof value === 'string'
    && ['rag-qa', 'wiki-qa', 'hybrid-rag-wiki', 'data-analysis', 'custom'].includes(value))
  copy('fallback_strategy', value => value === 'fixed' || value === 'model')
  copy('reasoning_effort', value => typeof value === 'string'
    && ['', 'off', 'auto', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'].includes(value))
  if (source.allowed_tools !== null || validate) copy('allowed_tools', strings)
  if (source.supported_file_types !== null || validate) copy('supported_file_types', strings)
  return config
}

export interface AgentFile {
  format: typeof format
  version: 1
  name: string
  description: string
  config: CustomAgentConfig
  model: string
  rerankModel: string | null
  knowledgeBases: KnowledgeReference[]
  usesAllKnowledgeBases: boolean
}

function modelName(resources: AgentResources, id: string | undefined, kind: ModelType) {
  return resources.models.find(model => model.id === id && model.kind === kind)?.name ?? ''
}

export function exportAgentFile(agent: CustomAgent, resources: AgentResources): AgentFile {
  if (agent.is_builtin) throw new Error('invalid')
  const source = agent.config
  const usesAllKnowledgeBases = source.kb_selection_mode === 'all'
  const selected = source.kb_selection_mode === 'selected' || !source.kb_selection_mode
  const knowledgeBases = selected ? [...new Set(source.knowledge_bases ?? [])].map(id => {
    const kb = resources.knowledgeBases.find(item => item.id === id)
    return kb && knowledgeType(kb.kind) ? { name: kb.name, kind: kb.kind } : { name: '', kind: null }
  }) : []
  return {
    format, version: 1, name: agent.name, description: agent.description ?? '',
    config: portableConfig({ ...source }),
    model: modelName(resources, source.model_id, 'KnowledgeQA'),
    rerankModel: source.rerank_model_id ? modelName(resources, source.rerank_model_id, 'Rerank') : null,
    knowledgeBases, usesAllKnowledgeBases,
  }
}

export function validAgentName(name: string) {
  return !!name.trim() && Array.from(name.trim()).length <= 255
}

export function parseAgentFile(json: string): AgentFile {
  const data: unknown = JSON.parse(json)
  if (!object(data) || data.format !== format) throw new Error('invalid')
  if (data.version !== 1) throw new Error('version')
  if (typeof data.name !== 'string' || !validAgentName(data.name) || typeof data.description !== 'string'
    || !object(data.config) || typeof data.model !== 'string'
    || (data.rerankModel !== null && typeof data.rerankModel !== 'string')
    || typeof data.usesAllKnowledgeBases !== 'boolean' || !Array.isArray(data.knowledgeBases)) {
    throw new Error('invalid')
  }
  const knowledgeBases = data.knowledgeBases.map((ref: unknown): KnowledgeReference => {
    if (!object(ref) || typeof ref.name !== 'string' || (ref.kind !== null && !knowledgeType(ref.kind))) {
      throw new Error('invalid')
    }
    return { name: ref.name, kind: ref.kind }
  })
  if (data.usesAllKnowledgeBases && knowledgeBases.length) throw new Error('invalid')
  return {
    format, version: 1, name: data.name, description: data.description, config: portableConfig(data.config, true),
    model: data.model, rerankModel: data.rerankModel, knowledgeBases, usesAllKnowledgeBases: data.usesAllKnowledgeBases,
  }
}

export function matchingResources(resources: AgentResource[], kind: ResourceKind | null) {
  return resources.filter(resource => kind === null || resource.kind === kind)
}

function uniqueMatch(resources: AgentResource[], name: string, kind: ResourceKind | null) {
  if (!name || !kind) return ''
  const matches = matchingResources(resources, kind).filter(resource => resource.name === name)
  return matches.length === 1 ? matches[0]!.id : ''
}

export interface AgentResourceMapping {
  model: string
  rerankModel: string
  knowledgeBases: string[]
  useAllKnowledgeBases: boolean
}

export function suggestAgentMapping(file: AgentFile, resources: AgentResources): AgentResourceMapping {
  const kbMatches = file.knowledgeBases.map(kb => uniqueMatch(resources.knowledgeBases, kb.name, kb.kind))
  return {
    model: uniqueMatch(resources.models, file.model, 'KnowledgeQA'),
    rerankModel: uniqueMatch(resources.models, file.rerankModel ?? '', 'Rerank'),
    knowledgeBases: kbMatches.map(id => kbMatches.indexOf(id) === kbMatches.lastIndexOf(id) ? id : ''),
    useAllKnowledgeBases: false,
  }
}

export function createImportedAgentRequest(
  file: AgentFile, name: string, mapping: AgentResourceMapping, resources: AgentResources,
): CreateAgentRequest | null {
  const has = (options: AgentResource[], id: string, kind: ResourceKind | null) =>
    !!id && matchingResources(options, kind).some(resource => resource.id === id)
  if (!validAgentName(name) || !has(resources.models, mapping.model, 'KnowledgeQA')
    || (file.rerankModel !== null && !has(resources.models, mapping.rerankModel, 'Rerank'))
    || (mapping.useAllKnowledgeBases && !file.usesAllKnowledgeBases)
    || file.knowledgeBases.length !== mapping.knowledgeBases.length
    || new Set(mapping.knowledgeBases).size !== mapping.knowledgeBases.length
    || !file.knowledgeBases.every((kb, index) => has(resources.knowledgeBases, mapping.knowledgeBases[index] ?? '', kb.kind))) {
    return null
  }
  return {
    name: name.trim(),
    description: file.description,
    config: {
      ...portableConfig({ ...file.config }, true),
      model_id: mapping.model,
      rerank_model_id: file.rerankModel === null ? '' : mapping.rerankModel,
      kb_selection_mode: mapping.useAllKnowledgeBases ? 'all' : mapping.knowledgeBases.length ? 'selected' : 'none',
      knowledge_bases: [...mapping.knowledgeBases],
      mcp_selection_mode: 'none',
      skills_selection_mode: 'none',
      access_level: 'read_only',
    },
  }
}
