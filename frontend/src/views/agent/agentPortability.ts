import type {
  CreateAgentRequest,
  CustomAgent,
  CustomAgentConfig,
  QuestionSuggestionConfig,
} from '../../api/agent'
import type { AssistantAccessLevel } from '../../api/assistant'
import { normalizeLegacyToolNames } from '../../utils/legacy-tool-names'

export const AGENT_ACCESS_LEVELS: readonly AssistantAccessLevel[] = ['read_only', 'confirm', 'auto_write']
const isAccessLevel = (value: unknown): value is AssistantAccessLevel =>
  typeof value === 'string' && (AGENT_ACCESS_LEVELS as readonly string[]).includes(value)

export const maxAgentFileBytes = 1024 * 1024
export const maxAgentAvatarLength = 64
const format = 'weknora.agent'

type ModelType = 'KnowledgeQA' | 'Rerank'
type KnowledgeType = 'document' | 'faq' | 'wiki'
type ResourceKind = ModelType | KnowledgeType
type ParserEngineRule = NonNullable<CustomAgentConfig['chat_parser_engine_rules']>[number]

export interface AgentResource {
  id: string
  name: string
  kind: ResourceKind
  label?: string
  ragCapable?: boolean
}

export interface AgentResources {
  models: AgentResource[]
  knowledgeBases: AgentResource[]
  availableTools?: string[]
  switchManagedTools?: string[]
}

export interface KnowledgeReference {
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
const runeLength = (value: string) => Array.from(value).length

// Keep the wire format explicit and independent of the raw API response.
// Every Go CustomAgentConfig field must appear in exactly one of the lists
// below (verified by agentPortability.test.ts against internal/types/custom_agent.go).
const textFields = [
  'system_prompt', 'context_template', 'rewrite_prompt_system', 'rewrite_prompt_user',
  'fallback_prompt', 'fallback_response',
] as const satisfies readonly (keyof CustomAgentConfig)[]
const booleanFields = [
  'thinking', 'citation_enabled', 'multi_turn_enabled', 'enable_rewrite',
  'enable_query_expansion', 'retain_retrieval_history', 'retrieve_kb_only_when_mentioned',
  'memory_enabled', 'faq_priority_enabled', 'data_analysis_enabled',
] as const satisfies readonly (keyof CustomAgentConfig)[]
const integerFields = [
  'max_completion_tokens', 'max_iterations', 'llm_call_timeout',
  'history_turns', 'embedding_top_k', 'rerank_top_k',
  'attachment_ocr_max_pages', 'attachment_parse_wait_timeout_sec',
] as const satisfies readonly (keyof CustomAgentConfig)[]
const numberFields = [
  'temperature', 'keyword_threshold', 'vector_threshold', 'rerank_threshold',
  'faq_direct_answer_threshold', 'faq_score_boost',
] as const satisfies readonly (keyof CustomAgentConfig)[]
const structuredPortableFields = [
  'agent_mode', 'agent_type', 'fallback_strategy', 'reasoning_effort', 'access_level',
  'allowed_tools', 'supported_file_types', 'intent_prompts', 'chat_parser_engine_rules',
  'question_suggestions',
] as const satisfies readonly (keyof CustomAgentConfig)[]

export const PORTABLE_CONFIG_FIELDS = [
  ...textFields,
  ...booleanFields,
  ...integerFields,
  ...numberFields,
  ...structuredPortableFields,
] as const satisfies readonly (keyof CustomAgentConfig)[]

export const MAPPED_CONFIG_FIELDS = [
  'model_id', 'rerank_model_id', 'kb_selection_mode', 'knowledge_bases',
] as const satisfies readonly (keyof CustomAgentConfig)[]

export const EXCLUDED_CONFIG_FIELDS = [
  // Prompt template IDs are hydrated into portable text on export.
  'system_prompt_id', 'context_template_id',
  // Instance-bound MCP, skills, sandbox, web search, multimodal, and secondary model refs.
  'mcp_selection_mode', 'mcp_services', 'mcp_auth_wait_timeout',
  'skills_selection_mode', 'selected_skills', 'sandbox_config_id',
  'image_upload_enabled', 'vlm_model_id', 'audio_upload_enabled', 'asr_model_id',
  'image_storage_provider', 'attachment_image_understanding',
  'web_search_enabled', 'web_search_max_results', 'web_search_provider_id',
  'web_fetch_enabled', 'web_fetch_top_n',
  'query_understand_model_id',
] as const satisfies readonly (keyof CustomAgentConfig)[]

const starterModes = new Set(['curated', 'knowledge', 'hybrid'])
const followUpModes = new Set(['generated', 'knowledge', 'hybrid'])
const suggestionCategories = new Set(['clarify', 'deepen', 'action'])

function sanitizeIntentPrompts(value: unknown, validate: boolean): Record<string, string> | undefined {
  if (value === null || value === undefined) {
    if (validate && value === null) throw new Error('invalid')
    return undefined
  }
  if (!object(value)) {
    if (validate) throw new Error('invalid')
    return undefined
  }
  const result: Record<string, string> = {}
  for (const [key, entry] of Object.entries(value)) {
    if (typeof entry !== 'string') {
      if (validate) throw new Error('invalid')
      return undefined
    }
    if (key === '__proto__' || key === 'constructor' || key === 'prototype') continue
    if (key.trim() && entry) result[key] = entry
  }
  return Object.keys(result).length > 0 ? result : undefined
}

function sanitizeParserEngineRules(value: unknown, validate: boolean): ParserEngineRule[] | undefined {
  if (value === null || value === undefined) {
    if (validate && value === null) throw new Error('invalid')
    return undefined
  }
  if (!Array.isArray(value)) {
    if (validate) throw new Error('invalid')
    return undefined
  }
  const rules: ParserEngineRule[] = []
  for (const item of value) {
    if (!object(item) || !strings(item.file_types) || typeof item.engine !== 'string') {
      if (validate) throw new Error('invalid')
      return undefined
    }
    const rule: ParserEngineRule = {
      file_types: [...item.file_types],
      engine: item.engine,
    }
    if (Object.hasOwn(item, 'xlsx_first_row_as_header') && item.xlsx_first_row_as_header !== undefined) {
      if (typeof item.xlsx_first_row_as_header === 'boolean') {
        rule.xlsx_first_row_as_header = item.xlsx_first_row_as_header
      } else if (item.xlsx_first_row_as_header !== null || validate) {
        if (validate) throw new Error('invalid')
        return undefined
      }
    }
    rules.push(rule)
  }
  return rules
}

function sanitizeQuestionSuggestions(value: unknown, validate: boolean): QuestionSuggestionConfig | undefined {
  if (value === null || value === undefined) {
    if (validate && value === null) throw new Error('invalid')
    return undefined
  }
  if (!object(value) || !object(value.starters) || !object(value.follow_ups)) {
    if (validate) throw new Error('invalid')
    return undefined
  }
  const s = value.starters
  const f = value.follow_ups
  if (
    typeof s.enabled !== 'boolean'
    || typeof s.mode !== 'string' || !starterModes.has(s.mode)
    || typeof s.count !== 'number' || !Number.isSafeInteger(s.count) || s.count < 1 || s.count > 8
    || (s.items !== undefined && s.items !== null && !strings(s.items))
  ) {
    if (validate) throw new Error('invalid')
    return undefined
  }
  const rawItems = Array.isArray(s.items) ? s.items : []
  const items: string[] = []
  for (const raw of rawItems) {
    const trimmed = raw.trim()
    if (!trimmed) {
      if (validate) throw new Error('invalid')
      continue
    }
    if (runeLength(trimmed) > 200) {
      if (validate) throw new Error('invalid')
      return undefined
    }
    items.push(trimmed)
  }
  const rawCategories = f.categories === undefined || f.categories === null ? [] : f.categories
  if (
    typeof f.enabled !== 'boolean'
    || typeof f.mode !== 'string' || !followUpModes.has(f.mode)
    || typeof f.count !== 'number' || !Number.isSafeInteger(f.count) || f.count < 1 || f.count > 5
    || typeof f.max_context_turns !== 'number' || !Number.isSafeInteger(f.max_context_turns)
    || f.max_context_turns < 1 || f.max_context_turns > 5
    || typeof f.suppress_on_fallback !== 'boolean'
    || typeof f.suppress_when_answer_asks_question !== 'boolean'
    || typeof f.knowledge_fallback !== 'boolean'
    || typeof f.allow_regenerate !== 'boolean'
    || !strings(rawCategories)
    || !rawCategories.every(cat => suggestionCategories.has(cat))
  ) {
    if (validate) throw new Error('invalid')
    return undefined
  }
  let additionalInstruction: string | undefined
  if (Object.hasOwn(f, 'additional_instruction') && f.additional_instruction !== undefined) {
    if (typeof f.additional_instruction !== 'string' || runeLength(f.additional_instruction.trim()) > 2000) {
      if (validate) throw new Error('invalid')
      return undefined
    }
    if (f.additional_instruction) additionalInstruction = f.additional_instruction
  }
  // Never export or import follow_ups.model_id (instance-specific model ID).
  return {
    starters: {
      enabled: s.enabled,
      mode: s.mode as QuestionSuggestionConfig['starters']['mode'],
      items,
      count: s.count,
    },
    follow_ups: {
      enabled: f.enabled,
      mode: f.mode as QuestionSuggestionConfig['follow_ups']['mode'],
      count: f.count,
      ...(additionalInstruction !== undefined ? { additional_instruction: additionalInstruction } : {}),
      categories: rawCategories as QuestionSuggestionConfig['follow_ups']['categories'],
      max_context_turns: f.max_context_turns,
      suppress_on_fallback: f.suppress_on_fallback,
      suppress_when_answer_asks_question: f.suppress_when_answer_asks_question,
      knowledge_fallback: f.knowledge_fallback,
      allow_regenerate: f.allow_regenerate,
    },
  }
}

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
  for (const key of numberFields) {
    copy(key, value => typeof value === 'number' && Number.isFinite(value)
      && (key === 'rerank_threshold' ? value >= -10 && value <= 10 : value >= 0))
  }
  copy('agent_mode', value => value === 'quick-answer' || value === 'smart-reasoning')
  copy('agent_type', value => typeof value === 'string'
    && ['rag-qa', 'wiki-qa', 'hybrid-rag-wiki', 'data-analysis', 'custom'].includes(value))
  copy('fallback_strategy', value => value === 'fixed' || value === 'model')
  copy('reasoning_effort', value => typeof value === 'string'
    && ['', 'off', 'auto', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'].includes(value))
  if (Object.hasOwn(source, 'access_level')) {
    const level = source.access_level
    if (isAccessLevel(level)) config.access_level = level
    else if (validate && level !== '' && level !== undefined) throw new Error('invalid')
  }
  if (source.allowed_tools !== null || validate) copy('allowed_tools', strings)
  if (source.supported_file_types !== null || validate) copy('supported_file_types', strings)
  if (Object.hasOwn(source, 'intent_prompts')) {
    const prompts = sanitizeIntentPrompts(source.intent_prompts, validate)
    if (prompts) config.intent_prompts = prompts
  }
  if (Object.hasOwn(source, 'chat_parser_engine_rules')) {
    const rules = sanitizeParserEngineRules(source.chat_parser_engine_rules, validate)
    if (rules) config.chat_parser_engine_rules = rules
  }
  if (Object.hasOwn(source, 'question_suggestions')) {
    const suggestions = sanitizeQuestionSuggestions(source.question_suggestions, validate)
    if (suggestions) config.question_suggestions = suggestions
  }
  return config
}

export interface AgentFile {
  format: typeof format
  version: 1
  name: string
  description: string
  avatar?: string
  config: CustomAgentConfig
  model: string
  rerankModel: string | null
  knowledgeBases: KnowledgeReference[]
  usesAllKnowledgeBases: boolean
}

function modelName(resources: AgentResources, id: string | undefined, kind: ModelType) {
  return resources.models.find(model => model.id === id && model.kind === kind)?.name ?? ''
}

export function validAgentName(name: string) {
  const trimmed = name.trim()
  return !!trimmed && runeLength(trimmed) <= 255
}

export function validAgentAvatar(avatar: string) {
  return runeLength(avatar) <= maxAgentAvatarLength
}

export function exportAgentFilename(name: string): string {
  const safe = name
    .trim()
    .replace(/[<>:"/\\|?*\u0000-\u001f]+/g, '-')
    .replace(/\s+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^[.-]+|[.-]+$/g, '')
  const truncated = Array.from(safe).slice(0, 64).join('').replace(/[.-]+$/g, '')
  return truncated ? `weknora-agent-${truncated}.json` : 'weknora-agent.json'
}

export function extractErrorMessage(cause: unknown): string {
  if (!cause) return ''
  if (typeof cause === 'string') return cause.trim()
  if (typeof cause === 'object') {
    const record = cause as Record<string, unknown>
    if (typeof record.message === 'string' && record.message.trim()) return record.message.trim()
    if (typeof record.error === 'string' && record.error.trim()) return record.error.trim()
    if (object(record.error) && typeof record.error.message === 'string' && record.error.message.trim()) {
      return record.error.message.trim()
    }
  }
  return ''
}

export function effectiveAgentMode(mode?: string): 'quick-answer' | 'smart-reasoning' {
  return mode === 'smart-reasoning' ? 'smart-reasoning' : 'quick-answer'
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
  const avatar = typeof agent.avatar === 'string' && agent.avatar && validAgentAvatar(agent.avatar)
    ? agent.avatar : undefined
  const config = portableConfig({ ...source })
  config.agent_mode = effectiveAgentMode(source.agent_mode)
  return {
    format,
    version: 1,
    name: agent.name,
    description: agent.description ?? '',
    ...(avatar ? { avatar } : {}),
    config,
    model: modelName(resources, source.model_id, 'KnowledgeQA'),
    rerankModel: source.rerank_model_id ? modelName(resources, source.rerank_model_id, 'Rerank') : null,
    knowledgeBases,
    usesAllKnowledgeBases,
  }
}

export function parseAgentFile(json: string): AgentFile {
  const data: unknown = JSON.parse(json)
  if (!object(data) || data.format !== format) throw new Error('invalid')
  if (data.version !== 1) throw new Error('version')
  if (typeof data.name !== 'string' || !validAgentName(data.name) || typeof data.description !== 'string'
    || (data.avatar !== undefined && (typeof data.avatar !== 'string' || !validAgentAvatar(data.avatar)))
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
    format,
    version: 1,
    name: data.name,
    description: data.description,
    ...(data.avatar ? { avatar: data.avatar } : {}),
    config: portableConfig(data.config, true),
    model: data.model,
    rerankModel: data.rerankModel,
    knowledgeBases,
    usesAllKnowledgeBases: data.usesAllKnowledgeBases,
  }
}

export function matchingResources(resources: AgentResource[], kind: ResourceKind | null) {
  return resources.filter(resource => kind === null || resource.kind === kind)
}

export function matchingKnowledgeBases(
  resources: AgentResource[],
  kind: KnowledgeType | null,
  agentMode: 'quick-answer' | 'smart-reasoning',
) {
  return matchingResources(resources, kind).filter(
    resource => agentMode !== 'quick-answer' || resource.ragCapable !== false,
  )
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
  accessLevel: AssistantAccessLevel
}

export function defaultImportAccessLevel(file: AgentFile): AssistantAccessLevel {
  return file.config.access_level === 'read_only' ? 'read_only' : 'confirm'
}

export function suggestAgentMapping(file: AgentFile, resources: AgentResources): AgentResourceMapping {
  const mode = effectiveAgentMode(file.config.agent_mode)
  const kbMatches = file.knowledgeBases.map(kb =>
    uniqueMatch(matchingKnowledgeBases(resources.knowledgeBases, kb.kind, mode), kb.name, kb.kind))
  return {
    model: uniqueMatch(resources.models, file.model, 'KnowledgeQA'),
    rerankModel: uniqueMatch(resources.models, file.rerankModel ?? '', 'Rerank'),
    knowledgeBases: kbMatches.map(id => kbMatches.indexOf(id) === kbMatches.lastIndexOf(id) ? id : ''),
    useAllKnowledgeBases: false,
    accessLevel: defaultImportAccessLevel(file),
  }
}

export function resolveImportedAllowedTools(
  allowedTools: string[] | null | undefined,
  availableTools?: string[],
  switchManagedTools?: string[],
): { allowedTools: string[] | undefined; omittedTools: string[] } {
  if (allowedTools === undefined || allowedTools === null) {
    return { allowedTools: undefined, omittedTools: [] }
  }
  const normalized = normalizeLegacyToolNames(allowedTools)
  if (availableTools === undefined) {
    return { allowedTools: normalized, omittedTools: [] }
  }
  const selectable = new Set(availableTools)
  const switchManaged = new Set(switchManagedTools ?? [])
  const kept: string[] = []
  const omitted: string[] = []
  for (const name of normalized) {
    if (selectable.has(name)) {
      kept.push(name)
    } else if (!switchManaged.has(name)) {
      omitted.push(name)
    }
  }
  return { allowedTools: kept, omittedTools: omitted }
}

function hasMatchingResource(options: AgentResource[], id: string, kind: ResourceKind | null) {
  return !!id && matchingResources(options, kind).some(resource => resource.id === id)
}

function hasCompatibleKnowledgeBase(
  options: AgentResource[],
  id: string,
  kind: KnowledgeType | null,
  agentMode: 'quick-answer' | 'smart-reasoning',
) {
  return !!id && matchingKnowledgeBases(options, kind, agentMode).some(resource => resource.id === id)
}

export function pruneUnavailableMapping(
  file: AgentFile,
  mapping: AgentResourceMapping,
  resources: AgentResources,
): { mapping: AgentResourceMapping; changed: boolean } {
  let changed = false
  const mode = effectiveAgentMode(file.config.agent_mode)
  const model = hasMatchingResource(resources.models, mapping.model, 'KnowledgeQA') ? mapping.model : ''
  if (model !== mapping.model) changed = true
  const rerankModel = file.rerankModel !== null
    && hasMatchingResource(resources.models, mapping.rerankModel, 'Rerank')
    ? mapping.rerankModel : ''
  if (rerankModel !== mapping.rerankModel) changed = true
  const knowledgeBases = file.knowledgeBases.map((kb, index) => {
    const id = mapping.knowledgeBases[index] ?? ''
    if (!id) return ''
    if (hasCompatibleKnowledgeBase(resources.knowledgeBases, id, kb.kind, mode)) return id
    changed = true
    return ''
  })
  return {
    mapping: { ...mapping, model, rerankModel, knowledgeBases },
    changed,
  }
}

export function createImportedAgentRequest(
  file: AgentFile, name: string, mapping: AgentResourceMapping, resources: AgentResources,
): CreateAgentRequest | null {
  if (!validAgentName(name) || !hasMatchingResource(resources.models, mapping.model, 'KnowledgeQA')
    || !isAccessLevel(mapping.accessLevel)
    || typeof mapping.useAllKnowledgeBases !== 'boolean'
    || (mapping.useAllKnowledgeBases && !file.usesAllKnowledgeBases)
    || file.knowledgeBases.length !== mapping.knowledgeBases.length) {
    return null
  }
  const rerankModelId = file.rerankModel === null ? '' : mapping.rerankModel
  if (rerankModelId && !hasMatchingResource(resources.models, rerankModelId, 'Rerank')) {
    return null
  }
  const mode = effectiveAgentMode(file.config.agent_mode)
  const selectedKnowledgeBases: string[] = []
  for (let index = 0; index < file.knowledgeBases.length; index++) {
    const id = mapping.knowledgeBases[index] ?? ''
    if (!id) continue
    if (!hasCompatibleKnowledgeBase(resources.knowledgeBases, id, file.knowledgeBases[index]!.kind, mode)) return null
    selectedKnowledgeBases.push(id)
  }
  if (new Set(selectedKnowledgeBases).size !== selectedKnowledgeBases.length) {
    return null
  }
  const baseConfig = portableConfig({ ...file.config }, true)
  const { allowedTools } = resolveImportedAllowedTools(
    baseConfig.allowed_tools,
    resources.availableTools,
    resources.switchManagedTools,
  )
  const config: CustomAgentConfig = {
    ...baseConfig,
    agent_mode: mode,
    model_id: mapping.model,
    rerank_model_id: rerankModelId,
    kb_selection_mode: mapping.useAllKnowledgeBases
      ? 'all'
      : selectedKnowledgeBases.length ? 'selected' : 'none',
    knowledge_bases: mapping.useAllKnowledgeBases ? [] : selectedKnowledgeBases,
    mcp_selection_mode: 'none',
    skills_selection_mode: 'none',
    access_level: mapping.accessLevel,
  }
  if (allowedTools !== undefined) {
    config.allowed_tools = allowedTools
  } else {
    delete config.allowed_tools
  }
  return {
    name: name.trim(),
    description: file.description,
    ...(file.avatar ? { avatar: file.avatar } : {}),
    config,
  }
}
