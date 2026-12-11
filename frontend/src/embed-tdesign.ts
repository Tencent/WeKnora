import type { App } from 'vue'
import 'tdesign-vue-next/es/style/index.css'
import Alert from 'tdesign-vue-next/es/alert'
import Button from 'tdesign-vue-next/es/button'
import Drawer from 'tdesign-vue-next/es/drawer'
import Popconfirm from 'tdesign-vue-next/es/popconfirm'
import { EmbedTIcon } from '@/components/EmbedTIcon'

/**
 * Register only the minimal TDesign shell components needed by EmbedPage and
 * ProtectedResourcePreview on initial bootstrap. Chat and preview components
 * are loaded lazily via `ensureEmbedChatTDesign`.
 */
export function registerEmbedShellTDesign(app: App): void {
  app.use(Alert)
  app.use(Button)
  app.use(Drawer)
  app.use(Popconfirm)
  app.component('TIcon', EmbedTIcon)
}

const chatTDesignReadyByApp = new WeakMap<App, Promise<void>>()

/**
 * Lazily load and register TDesign components, icons, and code highlight styles
 * needed by EmbedChatCore, AgentStreamDisplay, PendingPromptDock, and DocumentPreview.
 */
export function ensureEmbedChatTDesign(app: App | null | undefined): Promise<void> {
  if (!app) return Promise.resolve()
  // Main SPA calls `app.use(TDesign)` at boot; skip redundant embed registration.
  if (app.component('TTextarea') && app.component('TImageViewer') && app.component('TSelect')) {
    return Promise.resolve()
  }
  let task = chatTDesignReadyByApp.get(app)
  if (!task) {
    task = import('./embed-tdesign-chat')
      .then(({ registerEmbedChatTDesign }) => {
        registerEmbedChatTDesign(app)
      })
      .catch((err) => {
        chatTDesignReadyByApp.delete(app)
        throw err
      })
    chatTDesignReadyByApp.set(app, task)
  }
  return task
}
