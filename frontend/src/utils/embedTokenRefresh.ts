/**
 * Keeps a static-mode embed widget's short-lived session token alive.
 *
 * The widget trades its publish token for an `ems_` session token, and the
 * exchange endpoint is the only one that accepts a publish token — the backend
 * refuses to mint a session token from a session token, so that a holder of one
 * cannot renew it indefinitely (see ExchangeEmbedSession). Nothing else in the
 * page can mint a replacement either, which means an open widget is stuck with
 * whatever it exchanged at load time. The session token carries a 30-minute
 * idle TTL, so the first message sent after a longer pause 401s (#5174).
 *
 * Secure-mode integrations already solve this in weknora-widget.js: refresh at
 * 80% of the lifetime and hand the new token to the iframe. The iframe is the
 * only place that holds the publish token in the plain (`data-token`) case, so
 * the same cadence has to happen here.
 */

/** Refresh once this fraction of the lifetime has elapsed. */
export const EMBED_TOKEN_REFRESH_RATIO = 0.8

/** Never refresh sooner than this, however short the advertised lifetime. */
export const EMBED_TOKEN_MIN_REFRESH_DELAY_MS = 30_000

/** Assumed lifetime when the server does not report one. Matches the backend TTL. */
export const EMBED_TOKEN_DEFAULT_TTL_SECONDS = 30 * 60

export interface EmbedTokenMintResult {
  token: string
  expiresIn: number
}

export interface EmbedTokenRefresherOptions {
  /** Mint a fresh session token. Called at most once per refresh, however many callers ask. */
  mint: () => Promise<EmbedTokenMintResult>
  /** Store the minted token where requests read it from. */
  apply: (token: string) => void
  /** Observe refresh failures. The refresher keeps the previous token; the caller's 401 path retries. */
  onError?: (error: unknown) => void
  schedule?: (callback: () => void, delayMs: number) => unknown
  cancel?: (handle: unknown) => void
}

export interface EmbedTokenRefresher {
  /** (Re)start the timer for a token that expires in `expiresInSec` seconds. */
  arm: (expiresInSec: number) => void
  /** Renew now. Concurrent callers share one mint. */
  renew: () => Promise<string>
  /** Cancel the timer and reject further renewals. */
  stop: () => void
}

export function createEmbedTokenRefresher(options: EmbedTokenRefresherOptions): EmbedTokenRefresher {
  const schedule = options.schedule ?? ((callback, delayMs) => setTimeout(callback, delayMs))
  const cancel = options.cancel ?? ((handle) => clearTimeout(handle as ReturnType<typeof setTimeout>))
  let timer: unknown = null
  let inflight: Promise<string> | null = null
  let stopped = false

  const clearTimer = () => {
    if (timer === null) return
    cancel(timer)
    timer = null
  }

  const arm = (expiresInSec: number) => {
    clearTimer()
    if (stopped) return
    const seconds = Number(expiresInSec) > 0 ? Number(expiresInSec) : EMBED_TOKEN_DEFAULT_TTL_SECONDS
    const delayMs = Math.max(
      Math.floor(seconds * EMBED_TOKEN_REFRESH_RATIO),
      EMBED_TOKEN_MIN_REFRESH_DELAY_MS / 1000,
    ) * 1000
    timer = schedule(() => {
      timer = null
      // A failed refresh keeps the old token; the next 401 renews again.
      renew().catch(() => undefined)
    }, delayMs)
  }

  const renew = (): Promise<string> => {
    if (stopped) return Promise.reject(new Error('embed token refresher stopped'))
    if (inflight) return inflight
    inflight = (async () => {
      try {
        const minted = await options.mint()
        if (!minted?.token) throw new Error('embed token refresh returned no token')
        if (stopped) throw new Error('embed token refresher stopped')
        options.apply(minted.token)
        arm(minted.expiresIn)
        return minted.token
      } catch (error) {
        options.onError?.(error)
        throw error
      } finally {
        inflight = null
      }
    })()
    return inflight
  }

  const stop = () => {
    stopped = true
    clearTimer()
  }

  return { arm, renew, stop }
}
