import { get, post } from '@/utils/request'
import type { ModelConfig } from '@/api/model'

// Safe display data only. Provider credentials and PKCE attempts stay in Go.
export interface OAuthProvider {
  id: string
  label: string
  name: string
  vendor: string
  context_window: number
  authorization_origin: string
  usage_url?: string
  available: boolean
  registered: boolean
  connected: boolean
  allowed: boolean
  email?: string
  selected?: string
  model_id?: string
  models?: { slug: string; display_name: string }[]
  redirect?: string
  result?: string
}

export type OAuthAction = 'connect' | 'models' | 'test' | 'save' | 'pause' | 'logout' | 'finish'
const endpoint = '/api/v1/model-oauth/providers'
export const oauthChanged = 'weknora:model-oauth-changed'
export const pendingProvider = 'weknora_model_oauth_pending'
export const returnedProvider = 'weknora_model_oauth_returned'
export const oauthResult = 'weknora_model_oauth_result'

export async function listOAuthProviders(): Promise<OAuthProvider[]> {
  const response = await get<{ data: OAuthProvider[] }>(endpoint)
  return response.data.filter(provider => provider.available)
}

export async function manageOAuth(id: string, action: OAuthAction, params: Record<string, string | boolean> = {}) {
  if (!/^[a-z][a-z0-9_]{0,31}$/.test(id)) throw new Error('Invalid OAuth provider')
  const response = await post<{ data: OAuthProvider }>(endpoint + '/' + id, { ...params, action }, { timeout: 115000 })
  if (response.data.id !== id) throw new Error('OAuth provider mismatch')
  return response.data
}

// This list is only for interactive chat. Never publish personal credentials to a
// workspace catalog, a model debugger or a background processing task.
export function personalModels(providers: OAuthProvider[]): ModelConfig[] {
  return providers.filter(p => p.available && p.connected && p.allowed && p.model_id && p.selected)
    .map(p => ({
      id: p.model_id, name: p.name, display_name: p.name + ' · ' + p.selected,
      type: 'KnowledgeQA', source: 'remote', status: 'active',
      parameters: { context_window: p.context_window, provider: p.vendor },
    }))
}
