export interface AutoTagAPIConfig {
  enabled: boolean
  model_id?: string
  max_tags?: number
  skip_if_tagged?: boolean
  min_confidence?: number
  require_confidence?: boolean
}

export interface AutoTagFormConfig {
  enabled: boolean
  modelId: string
  maxTags: number
  skipIfTagged: boolean
  minConfidence: number
  requireConfidence: boolean
}

export function autoTagFromAPI(config?: AutoTagAPIConfig): AutoTagFormConfig {
  return {
    enabled: config?.enabled ?? false,
    modelId: config?.model_id ?? '',
    maxTags: config?.max_tags || 3,
    skipIfTagged: config?.skip_if_tagged ?? true,
    minConfidence: config?.min_confidence ?? 0.75,
    requireConfidence: config?.require_confidence ?? false,
  }
}

export function autoTagToAPI(config?: AutoTagFormConfig): AutoTagAPIConfig {
  const value = config ?? autoTagFromAPI()
  return {
    enabled: value.enabled, model_id: value.modelId,
    max_tags: value.maxTags, skip_if_tagged: value.skipIfTagged,
    min_confidence: value.minConfidence, require_confidence: value.requireConfidence,
  }
}
