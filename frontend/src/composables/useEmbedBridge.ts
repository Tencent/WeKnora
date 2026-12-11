import { onMounted, onUnmounted, ref, type Ref } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  createEmbedSession,
  embedChatSessionStorageKey,
  exchangeEmbedSession,
  getEmbedConfig,
  getEmbedMessageList,
  getOrCreateEmbedVisitorId,
  isEmbedSessionToken,
  listEmbedSessions,
  onEmbedHostCancelPendingQueries,
  onEmbedHostContext,
  onEmbedHostLocale,
  onEmbedHostOpenWithQuery,
  onEmbedHostResetIdentity,
  onEmbedHostToken,
  parseEmbedTokenFromLocation,
  postEmbedBootstrapRequest,
  postEmbedReady,
  postEmbedUnloading,
  type EmbedChannelPublicConfig,
  type EmbedVisitorSessionItem,
} from '@/api/embed'
import {
  EMBED_HISTORY_LIMIT,
  readEmbedHistory, saveEmbedHistory, rememberEmbedSession, clearEmbedHistory,
  embedHistoryStorageKey, embedHistoryRevisionKey, readEmbedHistoryRevision, type EmbedHistoryEntry,
} from '@/utils/embedSessionHistory'
import { applyEmbedLocale, readEmbedLocaleFromUrl, syncEmbedLocaleFromUrl } from '@/i18n/embed'
import { createEmbedTokenRefresher, type EmbedTokenRefresher } from '@/utils/embedTokenRefresh'

// Persist the chat session id per channel so a page refresh resumes the same
// conversation (and its history) instead of silently starting a new session.
interface StoredSession {
  id: string
  sig: string
  /** Agent bound when the session was created; mismatch forces a new session. */
  agentId?: string
  visitorId?: string
}

function readStoredSession(channelId: string): StoredSession | null {
  try {
    const raw = window.localStorage.getItem(embedChatSessionStorageKey(channelId))
    if (!raw) return null
    const parsed = JSON.parse(raw)
    if (parsed && typeof parsed.id === 'string' && typeof parsed.sig === 'string' && parsed.id) {
      const agentId = typeof parsed.agentId === 'string' ? parsed.agentId.trim() : ''
      return {
        id: parsed.id,
        sig: parsed.sig,
        ...(agentId ? { agentId } : {}),
        ...(typeof parsed.visitorId === 'string' ? { visitorId: parsed.visitorId } : {}),
      }
    }
  } catch {
    // Malformed / legacy (plain-string) entry: ignore so a fresh signed
    // session is created below.
  }
  return null
}

function writeStoredSession(channelId: string, session: StoredSession | null) {
  try {
    if (session?.id) {
      window.localStorage.setItem(embedChatSessionStorageKey(channelId), JSON.stringify(session))
    } else {
      window.localStorage.removeItem(embedChatSessionStorageKey(channelId))
    }
  } catch {
    // localStorage may be unavailable (private mode / disabled cookies).
    // Persistence is best-effort; the session still works for this load.
  }
}

// A stored session may have been deleted/expired server-side, or its signed
// handle invalidated by a channel token rotation. Probe it cheaply (limit=1)
// with the stored signature before reusing — the backend rejects stale/foreign
// ids and bad signatures with 4xx, which surfaces here as a thrown error.
async function isStoredSessionValid(
  channelId: string,
  apiToken: string,
  session: StoredSession,
): Promise<boolean> {
  try {
    await getEmbedMessageList(channelId, apiToken, session.id, 1, undefined, session.sig)
    return true
  } catch (error) {
    if (isUnavailableSession(error)) return false
    // A temporary outage is not evidence that the signed handle is invalid.
    throw error
  }
}

function httpStatusOf(error: unknown): number | undefined {
  const failure = error as { $httpStatus?: number; status?: number; response?: { status?: number } } | null
  return failure?.$httpStatus ?? failure?.response?.status ?? failure?.status
}

function isUnavailableSession(error: unknown): boolean {
  const status = httpStatusOf(error)
  return status === 403 || status === 404 || status === 410
}

function mergeInMemoryHistory(entries: EmbedHistoryEntry[], entry: EmbedHistoryEntry): EmbedHistoryEntry[] {
  const others = entries.filter(item => item.id !== entry.id)
  return [entry, ...others].sort((a, b) => b.updatedAt - a.updatedAt).slice(0, EMBED_HISTORY_LIMIT)
}

function serverSessionsToHistory(sessions: EmbedVisitorSessionItem[]): EmbedHistoryEntry[] {
  const seen = new Set<string>()
  const entries: EmbedHistoryEntry[] = []
  for (const item of sessions) {
    const id = String(item?.id || '').trim()
    if (!id || !item.has_messages || seen.has(id)) continue
    seen.add(id)
    const parsedUpdated = Date.parse(item.updated_at || item.created_at || '')
    entries.push({
      id,
      sig: String(item.sig || ''),
      title: String(item.title || '').trim().slice(0, 160),
      updatedAt: Number.isFinite(parsedUpdated) ? parsedUpdated : 0,
    })
  }
  return entries.sort((a, b) => b.updatedAt - a.updatedAt).slice(0, EMBED_HISTORY_LIMIT)
}

export interface PendingHostQuery {
  query: string
  context: Record<string, unknown>
}

export function useEmbedBridge(channelId: Ref<string>) {
  const { locale: activeLocale, t } = useI18n()
  const route = useRoute()

  const token = ref('')
  const config = ref<EmbedChannelPublicConfig | null>(null)
  const sessionId = ref('')
  const sessionSig = ref('')
  const visitorId = ref('')
  const isVisitorBound = ref(false)
  const loadError = ref('')
  const awaitingToken = ref(false)
  const bootstrapping = ref(false)
  const hostContext = ref<Record<string, unknown>>({})
  const pendingHostQueries = ref<PendingHostQuery[]>([])
  const sessionHistory = ref<EmbedHistoryEntry[]>([])
  const sessionBusy = ref(false)
  const historyError = ref('')
  const sessionHasMessages = ref(false)
  let operation = 0
  const historyScope = () => ({
    channelId: channelId.value, agentId: config.value?.agent_id || '', visitorId: visitorId.value,
  })
  let historyRevision = ''
  let suppressedSessionId = ''
  const syncHistoryClear = () => {
    if (isVisitorBound.value) return
    const revision = readEmbedHistoryRevision(historyScope())
    if (revision !== historyRevision) {
      historyRevision = revision
      operation++
      sessionBusy.value = false
      sessionHistory.value = readEmbedHistory(historyScope())
      // Keep the open chat usable, but do not resurrect its cleared handle.
      suppressedSessionId = sessionId.value
    }
  }
  const onHistoryStorage = (event: StorageEvent) => {
    if (isVisitorBound.value) return
    try {
      if (event.storageArea && event.storageArea !== window.localStorage) return
    } catch { return }
    if (event.key === null) {
      operation++
      sessionBusy.value = false
      suppressedSessionId = sessionId.value
    }
    if (event.key === null || event.key === embedHistoryRevisionKey(historyScope())
      || event.key === embedHistoryStorageKey(historyScope())) {
      syncHistoryClear()
      sessionHistory.value = readEmbedHistory(historyScope())
    }
  }
  const rememberCurrentSession = (title?: string) => {
    syncHistoryClear()
    if (!sessionHasMessages.value || !sessionId.value || suppressedSessionId === sessionId.value) return
    const previous = sessionHistory.value.find(item => item.id === sessionId.value)
    const entry: EmbedHistoryEntry = {
      id: sessionId.value, sig: sessionSig.value, title: title?.trim() || previous?.title || '', updatedAt: Date.now(),
    }
    if (isVisitorBound.value) {
      sessionHistory.value = mergeInMemoryHistory(sessionHistory.value, entry)
      return
    }
    sessionHistory.value = rememberEmbedSession(historyScope(), entry, sessionHistory.value)
    writeStoredSession(channelId.value, {
      id: sessionId.value, sig: sessionSig.value, agentId: config.value?.agent_id || '', visitorId: visitorId.value,
    })
  }
  const setSessionHasMessages = (hasMessages: boolean) => {
    sessionHasMessages.value = hasMessages
    if (hasMessages) rememberCurrentSession()
  }

  let removeHostListener: (() => void) | null = null
  let removeLocaleListener: (() => void) | null = null
  let removeOpenQueryListener: (() => void) | null = null
  let removeCancelPendingListener: (() => void) | null = null
  let removeTokenListener: (() => void) | null = null
  let removeResetListener: (() => void) | null = null
  let bootstrapped = false
  let secureHostChannel = ''
  let hostBootstrap: Promise<void> | undefined
  let hostTokenEpoch: number | undefined
  let pendingVisitorSwitchReady = false
  let rotation = 0
  let identityEpoch = 0
  let hostLocalePinned = false

  // A plain (`data-token`) integration hands the widget the long-lived publish
  // token, and the exchange endpoint is the only one that accepts it — the
  // session token it returns cannot mint a replacement for itself. That token
  // also expires after 30 idle minutes, so the widget renews on the same
  // 80%-of-lifetime cadence weknora-widget.js already uses for secure mode,
  // and the streaming handshake retries once with the result (#5174).
  let publishToken = ''
  let tokenRefresher: EmbedTokenRefresher | null = null
  const stopSessionRefresh = () => {
    tokenRefresher?.stop()
    tokenRefresher = null
    publishToken = ''
  }
  const armSessionRefresh = (expiresIn: number) => {
    if (!publishToken) return
    if (!tokenRefresher) {
      const channel = channelId.value
      const source = publishToken
      tokenRefresher = createEmbedTokenRefresher({
        mint: async () => {
          const res = await exchangeEmbedSession(channel, source)
          const minted = String(res?.data?.session_token || '')
          if (!minted) throw new Error('embed session exchange returned no token')
          return { token: minted, expiresIn: Number(res?.data?.expires_in) || 0 }
        },
        apply: (next) => { token.value = next },
      })
    }
    tokenRefresher.arm(expiresIn)
  }
  const renewSessionToken = async (): Promise<string> => {
    if (!tokenRefresher) throw new Error('embed token refresh unavailable')
    return tokenRefresher.renew()
  }

  if (typeof window !== 'undefined') {
    hostLocalePinned = Boolean(readEmbedLocaleFromUrl())
    if (hostLocalePinned) {
      syncEmbedLocaleFromUrl(activeLocale)
    }
  }

  const isStaleSwitch = (id: string, expectedRotation: number | undefined, startIdentity: number) =>
    id !== channelId.value
    || startIdentity !== identityEpoch
    || (expectedRotation !== undefined && expectedRotation !== rotation)

  const shiftPendingHostQuery = (): PendingHostQuery | null => {
    if (!pendingHostQueries.value.length) return null
    const [next, ...rest] = pendingHostQueries.value
    pendingHostQueries.value = rest
    return next
  }

  const clearPendingHostQueries = () => {
    if (pendingHostQueries.value.length) {
      pendingHostQueries.value = []
    }
  }

  const bootstrap = async (
    embedToken: string,
    preloadedConfig?: EmbedChannelPublicConfig,
    expectedRotation?: number,
    providedEpoch?: number,
    visitorSwitched = false,
  ) => {
    const id = channelId.value
    if (!id || !embedToken) return
    if (!preloadedConfig && bootstrapped) return
    const startIdentity = identityEpoch
    const readyEpoch = typeof providedEpoch === 'number' ? providedEpoch : hostTokenEpoch
    bootstrapped = true
    loadError.value = ''
    awaitingToken.value = false
    bootstrapping.value = true
    token.value = embedToken

    try {
      let apiToken = embedToken
      let sessionExpiresIn = 0
      // Secure mode: the host already handed us a short-lived session token
      // (minted server-side from the publish token). Use it directly — the
      // exchange endpoint only accepts publish tokens and would reject this.
      if (!preloadedConfig && !isEmbedSessionToken(embedToken)) {
        // Only this branch holds a publish token, so only it can renew.
        publishToken = embedToken
        try {
          const exchangeRes = await exchangeEmbedSession(id, embedToken)
          if (exchangeRes?.data?.session_token) {
            apiToken = exchangeRes.data.session_token
            sessionExpiresIn = Number(exchangeRes.data.expires_in) || 0
          } else if (!import.meta.env.DEV) {
            // Fail closed in production: a missing session token must not silently
            // fall back to the long-lived publish token.
            throw new Error('embed session exchange returned no token')
          }
        } catch (exchangeErr) {
          // In production we refuse to downgrade to the publish token; only the
          // dev build keeps the convenience fallback for local testing.
          if (!import.meta.env.DEV) {
            throw exchangeErr
          }
        }
      }

      let cfg = preloadedConfig
      if (!cfg) {
        const res = await getEmbedConfig(id, apiToken)
        if (isStaleSwitch(id, expectedRotation, startIdentity)) return
        if (!res?.success || !res.data) {
          loadError.value = t('embedPublish.invalidChannel')
          bootstrapped = false
          return
        }
        cfg = res.data
      }
      if (isStaleSwitch(id, expectedRotation, startIdentity)) return

      config.value = cfg
      if (cfg.default_locale && !hostLocalePinned) {
        void applyEmbedLocale(cfg.default_locale, activeLocale).catch((err) => {
          console.warn('[WeKnora] Failed to apply channel embed locale:', err)
        })
      }

      const configAgentId = String(cfg.agent_id || '').trim()
      const serverVisitorId = String(cfg.visitor_id || '').trim()
      let resolved: StoredSession | null = null

      if (serverVisitorId) {
        // Host-bound visitor mode: server is the sole authority for visitor
        // identity and session recovery. Never read or write localStorage so
        // switching business users on a shared browser leaves zero residue.
        isVisitorBound.value = true
        visitorId.value = serverVisitorId
        const listRes = await listEmbedSessions(id, apiToken, EMBED_HISTORY_LIMIT)
        if (isStaleSwitch(id, expectedRotation, startIdentity)) return
        const serverSessions = Array.isArray(listRes?.data?.sessions) ? listRes.data.sessions : []
        const historyEntries = serverSessionsToHistory(serverSessions)
        const preferred = serverSessions.find(s => s?.id && s.has_messages) || serverSessions.find(s => s?.id)
        if (preferred) {
          resolved = {
            id: preferred.id,
            sig: preferred.sig || '',
            agentId: configAgentId,
            visitorId: serverVisitorId,
          }
        } else {
          const sessionRes = await createEmbedSession(id, apiToken)
          if (isStaleSwitch(id, expectedRotation, startIdentity)) return
          const newId = sessionRes?.data?.id || ''
          if (newId) {
            resolved = {
              id: newId,
              sig: sessionRes?.data?.sig || '',
              agentId: configAgentId,
              visitorId: serverVisitorId,
            }
          }
        }
        if (!resolved) {
          loadError.value = t('embedPublish.sessionFailed')
          bootstrapped = false
          return
        }
        suppressedSessionId = ''
        sessionHasMessages.value = false
        sessionHistory.value = historyEntries
        sessionId.value = resolved.id
        sessionSig.value = resolved.sig
        token.value = apiToken
        const switched = visitorSwitched || pendingVisitorSwitchReady
        pendingVisitorSwitchReady = false
        armSessionRefresh(sessionExpiresIn)
        postEmbedReady(id, readyEpoch, switched ? { visitorSwitched: true } : undefined)
        return
      }

      // Anonymous mode: keep per-browser random visitor id and localStorage history.
      isVisitorBound.value = false
      visitorId.value = getOrCreateEmbedVisitorId(id)

      // Resume a persisted session when still valid and still bound to the same
      // agent; otherwise create a fresh one (e.g. after rebinding the channel).
      const stored = readStoredSession(id)
      const revisionBeforeValidation = readEmbedHistoryRevision(historyScope())
      const agentMatches = !stored?.agentId || !configAgentId || stored.agentId === configAgentId
      if (stored && agentMatches && (!stored.visitorId || stored.visitorId === visitorId.value)
        && (await isStoredSessionValid(id, apiToken, stored))
        && revisionBeforeValidation === readEmbedHistoryRevision(historyScope())) {
        resolved = { ...stored, agentId: configAgentId || stored.agentId }
      } else {
        const sessionRes = await createEmbedSession(id, apiToken)
        const newId = sessionRes?.data?.id || ''
        if (newId) {
          resolved = { id: newId, sig: sessionRes?.data?.sig || '', agentId: configAgentId }
        }
      }
      if (isStaleSwitch(id, expectedRotation, startIdentity)) return
      if (!resolved) {
        loadError.value = t('embedPublish.sessionFailed')
        bootstrapped = false
        return
      }
      resolved.visitorId = visitorId.value
      suppressedSessionId = ''
      sessionHasMessages.value = false
      historyRevision = readEmbedHistoryRevision(historyScope())
      sessionHistory.value = readEmbedHistory(historyScope())
      sessionId.value = resolved.id
      sessionSig.value = resolved.sig
      writeStoredSession(id, resolved)
      token.value = apiToken
      const switched = visitorSwitched || pendingVisitorSwitchReady
      pendingVisitorSwitchReady = false
      armSessionRefresh(sessionExpiresIn)
      postEmbedReady(id, readyEpoch, switched ? { visitorSwitched: true } : undefined)
    } catch (e: unknown) {
      if (startIdentity !== identityEpoch || (expectedRotation !== undefined && expectedRotation !== rotation)) return
      bootstrapped = false
      const msg = String((e as { message?: string })?.message || '')
      if (msg.includes('disabled')) {
        loadError.value = t('embedPublish.channelDisabled')
      } else if (msg.includes('failed to create session')) {
        loadError.value = t('embedPublish.sessionFailed')
      } else {
        loadError.value = msg || t('embedPublish.loadError')
      }
    } finally {
      if (startIdentity === identityEpoch && (expectedRotation === undefined || expectedRotation === rotation)) {
        bootstrapping.value = false
      }
    }
  }

  // Serialize navigation, and only replace the active signed handle after a
  // successful response. Failed or stale requests must leave the current chat intact.
  const startNewSession = async (): Promise<boolean> => {
    const id = channelId.value
    const apiToken = token.value
    if (!id || !apiToken || sessionBusy.value) return false
    syncHistoryClear()
    const currentOperation = ++operation
    sessionBusy.value = true
    historyError.value = ''
    try {
      const sessionRes = await createEmbedSession(id, apiToken)
      const newId = sessionRes?.data?.id || ''
      if (!newId) throw new Error('missing session')
      syncHistoryClear()
      if (currentOperation !== operation || id !== channelId.value) return false
      const next: StoredSession = {
        id: newId, sig: sessionRes?.data?.sig || '',
        agentId: config.value?.agent_id || '', visitorId: visitorId.value,
      }
      sessionHasMessages.value = false
      clearPendingHostQueries()
      sessionSig.value = next.sig
      sessionId.value = next.id
      if (!isVisitorBound.value) writeStoredSession(id, next)
      return true
    } catch {
      if (currentOperation === operation) historyError.value = t('embedPublish.historyLoadFailed')
      return false
    } finally {
      if (currentOperation === operation) sessionBusy.value = false
    }
  }

  const switchHistorySession = async (targetId: string): Promise<boolean> => {
    if (sessionBusy.value) return false
    syncHistoryClear()
    const entry = sessionHistory.value.find(item => item.id === targetId)
    if (!entry) return false
    if (targetId === sessionId.value) return true
    const id = channelId.value
    const apiToken = token.value
    const currentOperation = ++operation
    sessionBusy.value = true
    historyError.value = ''
    try {
      await getEmbedMessageList(id, apiToken, entry.id, 1, undefined, entry.sig)
      syncHistoryClear()
      if (currentOperation !== operation || id !== channelId.value) return false
      sessionHasMessages.value = false
      clearPendingHostQueries()
      sessionSig.value = entry.sig
      sessionId.value = entry.id
      if (!isVisitorBound.value) {
        writeStoredSession(id, { ...entry, agentId: config.value?.agent_id || '', visitorId: visitorId.value })
      }
      return true
    } catch (error: unknown) {
      syncHistoryClear()
      if (currentOperation !== operation || id !== channelId.value) return false
      // A timeout or server error proves nothing about the saved session.
      if (isUnavailableSession(error)) {
        const remaining = sessionHistory.value.filter(item => item.id !== entry.id)
        sessionHistory.value = isVisitorBound.value ? remaining : saveEmbedHistory(historyScope(), remaining)
        historyError.value = t('embedPublish.historyUnavailable')
      } else {
        historyError.value = t('embedPublish.historyLoadFailed')
      }
      return false
    } finally {
      if (currentOperation === operation) sessionBusy.value = false
    }
  }

  const clearSessionHistory = async (): Promise<boolean> => {
    if (isVisitorBound.value) return false
    // Preserve handles if creating the fresh replacement fails.
    if (!await startNewSession()) return false
    sessionHistory.value = clearEmbedHistory(historyScope())
    historyRevision = readEmbedHistoryRevision(historyScope())
    writeStoredSession(channelId.value, null)
    return true
  }

  const start = async () => {
    removeHostListener = onEmbedHostContext((payload) => {
      hostContext.value = { ...hostContext.value, ...payload }
    })

    removeLocaleListener = onEmbedHostLocale((locale) => {
      hostLocalePinned = true
      void applyEmbedLocale(locale, activeLocale).catch((err) => {
        console.warn('[WeKnora] Failed to apply host embed locale:', err)
      })
    })

    if (typeof onEmbedHostOpenWithQuery === 'function') {
      removeOpenQueryListener = onEmbedHostOpenWithQuery((query) => {
        if (!token.value || !sessionId.value) return
        pendingHostQueries.value = [
          ...pendingHostQueries.value,
          { query, context: { ...hostContext.value } },
        ]
      })
    }

    if (typeof onEmbedHostCancelPendingQueries === 'function') {
      removeCancelPendingListener = onEmbedHostCancelPendingQueries((providedChannelId) => {
        if (!channelId.value || (providedChannelId && providedChannelId !== channelId.value)) return
        clearPendingHostQueries()
      })
    }

    removeResetListener = onEmbedHostResetIdentity((providedChannelId) => {
      const id = channelId.value
      if (!id || (providedChannelId && providedChannelId !== id)) return
      // Synchronously tear down the previous user's chat state before the host
      // finishes minting the next user's token (or stays logged out).
      operation++
      rotation++
      identityEpoch++
      hostTokenEpoch = undefined
      pendingVisitorSwitchReady = false
      bootstrapped = false
      bootstrapping.value = false
      awaitingToken.value = true
      sessionBusy.value = false
      loadError.value = ''
      historyError.value = ''
      sessionHasMessages.value = false
      suppressedSessionId = ''
      config.value = null
      sessionHistory.value = []
      sessionId.value = ''
      sessionSig.value = ''
      token.value = ''
      stopSessionRefresh()
      visitorId.value = ''
      isVisitorBound.value = false
      hostContext.value = {}
      clearPendingHostQueries()
      hostBootstrap = undefined
    })

    removeTokenListener = onEmbedHostToken(async (providedToken, providedChannelId, providedEpoch) => {
      const id = channelId.value
      if (!id || (providedChannelId && providedChannelId !== id)) return
      if (typeof providedEpoch === 'number') {
        hostTokenEpoch = providedEpoch
      }
      if (!bootstrapped) {
        secureHostChannel = isEmbedSessionToken(providedToken) ? id : ''
        hostBootstrap = bootstrap(providedToken, undefined, undefined, providedEpoch)
        return
      }
      // Only rotate short-lived credentials supplied by this channel's host.
      // Static publish tokens and tokens supplied in a direct URL keep their original flow.
      if (secureHostChannel !== id || providedChannelId !== id
        || !isEmbedSessionToken(providedToken) || providedToken === token.value) return
      const attempt = ++rotation
      const startIdentity = identityEpoch
      await hostBootstrap
      if (attempt !== rotation || startIdentity !== identityEpoch || id !== channelId.value) return

      const switchVisitorIfNeeded = async (forceRebootstrap: boolean) => {
        const cfgRes = await getEmbedConfig(id, providedToken)
        if (attempt !== rotation || startIdentity !== identityEpoch
          || id !== channelId.value || !cfgRes?.success || !cfgRes.data) return
        const nextBoundVisitor = String(cfgRes.data.visitor_id || '').trim()
        const currentBoundVisitor = isVisitorBound.value ? visitorId.value : ''
        if (!forceRebootstrap && nextBoundVisitor === currentBoundVisitor) return
        // Immediately drop the previous visitor's session, history, and injected
        // host context before async lookup so the new user never sees stale data.
        operation++
        sessionBusy.value = false
        historyError.value = ''
        sessionHasMessages.value = false
        sessionHistory.value = []
        sessionId.value = ''
        sessionSig.value = ''
        hostContext.value = {}
        clearPendingHostQueries()
        pendingVisitorSwitchReady = true
        hostBootstrap = bootstrap(providedToken, cfgRes.data, attempt, providedEpoch, true)
        await hostBootstrap
      }

      if (!sessionId.value || !sessionSig.value) {
        try {
          await switchVisitorIfNeeded(true)
        } catch {
          // Keep loadError/retry path intact.
        }
        return
      }
      try {
        // Confirm the candidate authorizes this channel and signed chat before
        // replacing a working token. Same-visitor refreshes succeed here with
        // zero extra requests.
        const res = await getEmbedMessageList(id, providedToken, sessionId.value, 1, undefined, sessionSig.value)
        if (res?.success && attempt === rotation && startIdentity === identityEpoch && id === channelId.value) {
          token.value = providedToken
        }
      } catch (error: unknown) {
        // 403/404 indicates the candidate token cannot access the open session
        // (e.g. host switched from user A to user B in a SPA, or the prior
        // session was deleted before switching).
        const status = httpStatusOf(error)
        if (attempt === rotation && startIdentity === identityEpoch
          && id === channelId.value && (status === 403 || status === 404)) {
          try {
            await switchVisitorIfNeeded(false)
          } catch {
            // Do not tear down a working chat if /config failed before switch.
          }
        }
      }
    })

    if (!channelId.value) {
      loadError.value = t('embedPublish.missingChannel')
      return
    }

    const initialToken = String(route.query.token || '') || parseEmbedTokenFromLocation()
    if (initialToken) {
      await bootstrap(initialToken)
      return
    }

    if (window.parent !== window) {
      awaitingToken.value = true
      postEmbedBootstrapRequest(channelId.value)
      return
    }

    loadError.value = t('embedPublish.missingChannel')
  }

  const onPageHide = (e: PageTransitionEvent) => {
    // bfcache-persisted pages are frozen, not unloaded; Vue will not remount
    // on restore so we must keep the host handshake intact.
    if (e.persisted) return
    if (channelId.value && typeof postEmbedUnloading === 'function') {
      postEmbedUnloading(channelId.value)
    }
  }

  onMounted(() => {
    window.addEventListener('storage', onHistoryStorage)
    window.addEventListener('pagehide', onPageHide)
    start()
  })

  onUnmounted(() => {
    operation++
    rotation++
    identityEpoch++
    stopSessionRefresh()
    window.removeEventListener('storage', onHistoryStorage)
    window.removeEventListener('pagehide', onPageHide)
    removeHostListener?.()
    removeLocaleListener?.()
    removeOpenQueryListener?.()
    removeCancelPendingListener?.()
    removeResetListener?.()
    removeTokenListener?.()
    clearPendingHostQueries()
  })

  return {
    token,
    renewToken: renewSessionToken,
    config,
    sessionId,
    sessionSig,
    visitorId,
    isVisitorBound,
    loadError,
    awaitingToken,
    bootstrapping,
    hostContext,
    pendingHostQueries,
    shiftPendingHostQuery,
    clearPendingHostQueries,
    startNewSession,
    retryBootstrap: () => bootstrap(token.value, undefined, undefined, hostTokenEpoch),
    sessionHistory,
    sessionBusy,
    historyError,
    switchHistorySession,
    clearSessionHistory,
    rememberCurrentSession,
    setSessionHasMessages,
  }
}
