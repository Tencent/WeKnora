import type { CustomAgent, CustomAgentConfig } from '@/api/agent'

const settingKeys = [
  'agent_mode', 'agent_type', 'temperature', 'max_completion_tokens', 'thinking', 'reasoning_effort',
  'citation_enabled', 'max_iterations', 'llm_call_timeout', 'reflection_enabled', 'mcp_selection_mode',
  'mcp_auth_wait_timeout', 'access_level', 'skills_selection_mode', 'kb_selection_mode',
  'retrieve_kb_only_when_mentioned', 'image_upload_enabled', 'audio_upload_enabled',
  'attachment_image_understanding', 'attachment_ocr_max_pages', 'attachment_parse_wait_timeout_sec',
  'web_search_enabled', 'web_search_max_results', 'multi_turn_enabled', 'history_turns', 'memory_enabled',
  'embedding_top_k', 'keyword_threshold', 'vector_threshold', 'rerank_top_k', 'rerank_threshold',
  'enable_query_expansion', 'enable_rewrite', 'fallback_strategy',
] as const satisfies readonly (keyof CustomAgentConfig)[]

const dependencyKeys = [
  'model_id', 'rerank_model_id', 'vlm_model_id', 'asr_model_id', 'image_storage_provider',
  'web_search_provider_id', 'sandbox_config_id', 'system_prompt_id', 'context_template_id',
] as const satisfies readonly (keyof CustomAgentConfig)[]

/** Limit the format to known settings and dependency references. Source
 * prompts, provider records, credentials and workspace/user IDs stay in the instance. */
export function createAgentSettingsSnapshot(agent: Pick<CustomAgent, 'name' | 'config'>) {
  const config = agent.config || {}
  const settings: Record<string, string | number | boolean | string[] | null> = {}
  for (const key of settingKeys) {
    const value = config[key]
    if (typeof value === 'string' || typeof value === 'boolean' ||
      (typeof value === 'number' && Number.isFinite(value))) settings[key] = value
  }
  for (const key of ['allowed_tools', 'supported_file_types'] as const) {
    const value = config[key]
    if (Array.isArray(value)) settings[key] = value.filter(item => typeof item === 'string')
    else if (value === null) settings[key] = null
  }
  const dependencies: Record<string, string | string[]> = {}
  for (const key of dependencyKeys) {
    const value = config[key]
    if (typeof value === 'string' && value.trim()) dependencies[key] = value
  }
  for (const key of ['knowledge_bases', 'mcp_services', 'selected_skills'] as const) {
    const value = config[key]
    if (Array.isArray(value)) dependencies[key] = value.filter(item => typeof item === 'string')
  }
  return { format: 'weknora-agent-settings', version: 1, name: agent.name, settings, dependencies }
}

export function agentSnapshotFilename(name: string): string {
  const safe = name.trim().replace(/[^\p{L}\p{N}._-]+/gu, '-').replace(/^[._-]+|[._-]+$/g, '')
  return `agent-${Array.from(safe).slice(0, 80).join('') || 'settings'}.json`
}
