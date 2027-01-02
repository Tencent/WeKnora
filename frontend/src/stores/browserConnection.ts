import { defineStore } from 'pinia'
import { get } from '@/utils/request'

export type BrowserAccountStatus = {
  enabled: boolean
  connected: boolean
  device?: { id: string; label: string; last_seen_at: string }
  extension_available: boolean
}

type BrowserConnectionState = BrowserAccountStatus & {
  loaded: boolean
  subscribers: number
}

let pollTimer: ReturnType<typeof setTimeout> | undefined
let pollController: AbortController | undefined
let visibilityHandler: (() => void) | undefined
let pollInFlight = false

export const useBrowserConnectionStore = defineStore('browserConnection', {
  state: (): BrowserConnectionState => ({
    enabled: false,
    connected: false,
    extension_available: false,
    loaded: false,
    subscribers: 0,
  }),
  getters: {
    online: (state) => state.enabled && state.connected,
    knownOffline: (state) => state.loaded && !(state.enabled && state.connected),
  },
  actions: {
    apply(data: BrowserAccountStatus) {
      this.enabled = data.enabled === true
      this.connected = data.connected === true
      this.device = data.device
      this.extension_available = data.extension_available === true
      this.loaded = true
    },
    async refresh() {
      const result = await get<{ data: BrowserAccountStatus }>('/api/v1/me/browser', {
        signal: pollController?.signal,
      })
      this.apply(result.data)
    },
    watchStatus() {
      this.subscribers += 1
      if (this.subscribers !== 1) return
      pollController = new AbortController()
      // A hidden tab stays completely silent: leaving it drops the poll that
      // was still waiting. Coming back restarts polling, unless a poll chain
      // is already alive (a poll in flight, or one waiting on its timer): that
      // chain reschedules itself. Starting a new chain on every return stacked
      // one on top of the last, so the request rate grew with the number of
      // tab switches.
      visibilityHandler = () => {
        if (document.hidden) {
          clearTimeout(pollTimer)
          pollTimer = undefined
        } else if (!pollTimer && !pollInFlight) {
          void this.poll()
        }
      }
      document.addEventListener('visibilitychange', visibilityHandler)
      void this.poll()
    },
    unwatchStatus() {
      this.subscribers = Math.max(0, this.subscribers - 1)
      if (this.subscribers !== 0) return
      if (visibilityHandler) {
        document.removeEventListener('visibilitychange', visibilityHandler)
        visibilityHandler = undefined
      }
      pollController?.abort()
      pollController = undefined
      clearTimeout(pollTimer)
      pollTimer = undefined
    },
    async poll() {
      // pollController identifies the watch session this poll belongs to: it
      // is dropped when the last listener leaves and replaced when the page is
      // entered again.
      const controller = pollController
      pollTimer = undefined
      pollInFlight = true
      try {
        if (!document.hidden) await this.refresh()
      } catch {
        // Keep the last known status; the composer stays conservative once loaded.
      } finally {
        if (controller === pollController) pollInFlight = false
      }
      // Not while hidden: the visibilitychange handler restarts polling as
      // soon as the tab is visible again, so connection changes are still
      // noticed promptly. A background tab used to wake every few seconds and
      // do nothing but schedule the next wakeup.
      // A poll that outlived its session (the page was left and entered again
      // while the request was running) stops here too: the new session runs its
      // own chain.
      if (controller === pollController && !document.hidden) {
        pollTimer = setTimeout(() => { void this.poll() }, this.online ? 5000 : 3000)
      }
    },
  },
})
