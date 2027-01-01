const DEFAULT_TTL_SECONDS = 30 * 60
const REFRESH_LEEWAY_MS = 30_000

interface EmbedTokenMintResult {
  token: string
  expiresIn: number
}

interface EmbedTokenRefresherOptions {
  initial: EmbedTokenMintResult & { receivedAt: number }
  mint: () => Promise<EmbedTokenMintResult>
  apply: (token: string) => void
  now?: () => number
}

// A failed `/exchange` rejects with the interceptor's plain `{ status, message }`
// object; normalize it so callers that display or log the Error keep the reason.
function toError(error: unknown): Error {
  if (error instanceof Error) return error
  if (error && typeof error === 'object' && 'message' in error) {
    const message = (error as { message?: unknown }).message
    if (typeof message === 'string' && message) return new Error(message)
  }
  return new Error(String(error))
}

function expiresAt(expiresIn: number, receivedAt: number): number {
  const seconds = Number.isFinite(expiresIn) && expiresIn > 0 ? expiresIn : DEFAULT_TTL_SECONDS
  return receivedAt + seconds * 1000
}

export function createEmbedTokenRefresher({ initial, mint, apply, now = Date.now }: EmbedTokenRefresherOptions) {
  let token = initial.token
  let deadline = expiresAt(initial.expiresIn, initial.receivedAt)
  let inflight: Promise<string> | null = null
  let stopped = false

  const getToken = async (rejectedToken?: string): Promise<string> => {
    if (stopped) throw new Error('embed token refresher stopped')

    if (token === rejectedToken) deadline = 0
    const minimumLifetime = rejectedToken === undefined ? REFRESH_LEEWAY_MS : 0
    if (deadline - now() > minimumLifetime) return token

    if (!inflight) {
      inflight = (async () => {
        let next: EmbedTokenMintResult
        try {
          next = await mint()
        } catch (error) {
          throw toError(error)
        }
        if (stopped) throw new Error('embed token refresher stopped')
        if (!next.token) throw new Error('embed token refresh returned no token')
        token = next.token
        deadline = expiresAt(next.expiresIn, now())
        apply(token)
        return token
      })().finally(() => { inflight = null })
    }

    try {
      return await inflight
    } catch (error) {
      // A proactive exchange can fail while the current credential is still usable.
      if (!stopped && rejectedToken === undefined && now() < deadline) return token
      throw error
    }
  }

  return {
    getToken,
    stop() { stopped = true },
  }
}
