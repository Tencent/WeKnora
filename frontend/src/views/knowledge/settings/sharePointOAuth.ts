export const SHAREPOINT_OAUTH_CANCELLED = 'sharepoint-oauth-cancelled'

// Keep popup listeners and timers scoped to one authorization request.
export function waitForSharePointCode(
  opener: Window & typeof globalThis,
  popup: Window,
  flow: { state: string; url: string },
  signal: AbortSignal,
): Promise<string> {
  if (signal.aborted || popup.closed) return Promise.reject(new Error(SHAREPOINT_OAUTH_CANCELLED))
  return new Promise<string>((resolve, reject) => {
    const channel = typeof opener.BroadcastChannel === 'undefined'
      ? undefined
      : new opener.BroadcastChannel('weknora-sharepoint-' + flow.state)
    const cleanup = () => {
      signal.removeEventListener('abort', abort)
      channel?.close()
      opener.removeEventListener('message', receive)
      opener.clearInterval(closed)
      opener.clearTimeout(timeout)
      popup.close()
    }
    const cancel = (reason: string = SHAREPOINT_OAUTH_CANCELLED) => {
      cleanup()
      reject(new Error(reason))
    }
    const abort = () => cancel()
    const accept = (data: { type?: string; state?: string; code?: string; error?: boolean } | null) => {
      if (data?.type !== 'weknora-sharepoint-oauth' || data.state !== flow.state) return
      cleanup()
      if (!data.error && typeof data.code === 'string' && data.code) resolve(data.code)
      else reject(new Error('Microsoft did not authorize SharePoint'))
    }
    const receive = (event: MessageEvent) => {
      if (event.origin === opener.location.origin && event.source === popup) accept(event.data)
    }
    if (channel) channel.onmessage = event => accept(event.data)
    // Detect a manually closed popup regardless of BroadcastChannel support:
    // otherwise the promise (and the auth spinner) would hang until the timeout.
    const closed = opener.setInterval(() => { if (popup.closed) cancel() }, 500)
    const timeout = opener.setTimeout(() => cancel('SharePoint authorization timed out'), 10 * 60 * 1000)
    signal.addEventListener('abort', abort, { once: true })
    opener.addEventListener('message', receive)
    try {
      popup.location.href = flow.url
    } catch (error) {
      cleanup()
      reject(error)
    }
  })
}
