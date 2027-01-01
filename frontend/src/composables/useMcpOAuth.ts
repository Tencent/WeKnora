import { getCurrentInstance, onBeforeUnmount, reactive } from 'vue'
import { getApiBaseUrl } from '@/utils/api-base'
import {
  getMCPOAuthAuthorizeURL,
  getMCPOAuthAuthorizationStatus,
  getMCPOAuthStatus,
  revokeMCPOAuthToken,
  MCP_OAUTH_CALLBACK_PATH,
  type MCPOAuthTokenState,
} from '@/api/mcp-service'

// Per-user OAuth state of one MCP service card. 'unknown' until the first
// status request answers.
export interface McpOAuthEntry {
  state: MCPOAuthTokenState | 'unknown'
  busy: boolean
}

export interface UseMcpOAuthOptions {
  pollIntervalMs?: number
  onAuthorized?: (serviceId: string) => void
  onError?: (action: 'authorize' | 'revoke', error: unknown) => void
}

// useMcpOAuth runs the current user's OAuth authorization for MCP services
// outside the edit drawer: the Settings list shows Authorize, Reconnect and
// Revoke on each OAuth card, for every role. It uses the same Viewer+ endpoints
// and popup flow as McpServiceDialog: the backend's authorize-url returns an
// attempt ID, and polling that attempt (not just "has a token") decides
// success, so an older stored token cannot pass for fresh consent. Each
// service has its own attempt; starting a new one, revoking, or unmounting
// discards the previous poll.
export function useMcpOAuth(options: UseMcpOAuthOptions = {}) {
  const pollIntervalMs = options.pollIntervalMs ?? 1500
  const entries = reactive<Record<string, McpOAuthEntry>>({})
  const generations = new Map<string, number>()
  const timers = new Map<string, number>()

  const entry = (serviceId: string): McpOAuthEntry => {
    if (!entries[serviceId]) entries[serviceId] = { state: 'unknown', busy: false }
    return entries[serviceId]
  }

  const stop = (serviceId: string) => {
    generations.set(serviceId, (generations.get(serviceId) ?? 0) + 1)
    const timer = timers.get(serviceId)
    if (timer !== undefined) window.clearInterval(timer)
    timers.delete(serviceId)
    entry(serviceId).busy = false
  }
  const isCurrent = (serviceId: string, generation: number) => generations.get(serviceId) === generation

  async function refresh(serviceId: string) {
    const generation = generations.get(serviceId) ?? 0
    try {
      const status = await getMCPOAuthAuthorizationStatus(serviceId)
      if ((generations.get(serviceId) ?? 0) === generation) entry(serviceId).state = status.state
    } catch (error) {
      console.error('Failed to query MCP OAuth status:', error)
    }
  }

  async function authorize(serviceId: string) {
    stop(serviceId)
    const generation = generations.get(serviceId) ?? 0
    const current = entry(serviceId)
    current.busy = true
    try {
      // Same callback and bounce target as the edit drawer (sub-path aware).
      const authorization = await getMCPOAuthAuthorizeURL(serviceId, {
        redirect_uri: window.location.origin + getApiBaseUrl() + MCP_OAUTH_CALLBACK_PATH,
        frontend_redirect: `${getApiBaseUrl()}/`,
      })
      if (!isCurrent(serviceId, generation)) return
      if (!authorization.authorizationUrl || !authorization.authorizationAttempt) {
        current.busy = false
        options.onError?.('authorize', new Error('empty authorization URL'))
        return
      }
      const popup = window.open(authorization.authorizationUrl, 'mcp_oauth', 'width=600,height=720')
      timers.set(serviceId, window.setInterval(async () => {
        if (!isCurrent(serviceId, generation)) return
        const closed = !popup || popup.closed
        let authorized: boolean | undefined
        try {
          authorized = await getMCPOAuthStatus(serviceId, authorization.authorizationAttempt)
        } catch { /* keep polling */ }
        if (!isCurrent(serviceId, generation)) return
        if (!authorized && !closed) return
        stop(serviceId)
        if (authorized) {
          current.state = 'authorized'
          try { popup?.close() } catch { /* cross-origin close may throw */ }
          options.onAuthorized?.(serviceId)
        } else {
          void refresh(serviceId)
        }
      }, pollIntervalMs))
    } catch (error) {
      if (!isCurrent(serviceId, generation)) return
      current.busy = false
      options.onError?.('authorize', error)
    }
  }

  async function revoke(serviceId: string) {
    stop(serviceId)
    const generation = generations.get(serviceId) ?? 0
    const current = entry(serviceId)
    current.busy = true
    try {
      await revokeMCPOAuthToken(serviceId)
      if (isCurrent(serviceId, generation)) current.state = 'reauth_required'
    } catch (error) {
      options.onError?.('revoke', error)
    } finally {
      if (isCurrent(serviceId, generation)) current.busy = false
    }
  }

  function dispose() {
    for (const serviceId of [...timers.keys()]) stop(serviceId)
  }
  if (getCurrentInstance()) onBeforeUnmount(dispose)

  return { entries, entry, refresh, authorize, revoke, dispose }
}
