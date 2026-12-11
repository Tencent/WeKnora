<template>
  <EmbedChatCore
    :session-id="sessionId"
    :session-sig="sessionSig"
    :visitor-id="visitorId"
    :channel-id="channelId"
    :token="token"
    :agent-id="agentId"
    :kb-ids="kbIds"
    :welcome-message="welcomeMessage"
    :show-suggested-questions="showSuggestedQuestions"
    :show-tool-steps="showToolSteps"
    :show-sources="showSources"
    :allow-web-search="allowWebSearch"
    :agent-web-search-enabled="agentWebSearchEnabled"
    :allow-file-upload="allowFileUpload"
    :agent-image-upload-enabled="agentImageUploadEnabled"
    :use-session-header-title="useSessionHeaderTitle"
    :host-context="hostContext"
    :pending-query="pendingQuery"
    @session-title="(title: string) => emit('session-title', title)"
    @messages-state="(has: boolean) => emit('messages-state', has)"
    @consume-pending-query="emit('consume-pending-query')"
    @clear-pending-queries="emit('clear-pending-queries')"
  />
</template>

<script setup lang="ts">
import { defineAsyncComponent, getCurrentInstance } from 'vue'
import { ensureEmbedChatTDesign } from '@/embed-tdesign'
import type { PendingHostQuery } from '@/composables/useEmbedBridge'

const app = getCurrentInstance()?.appContext.app
const EmbedChatCore = defineAsyncComponent(async () => {
  await ensureEmbedChatTDesign(app)
  return import('@/views/embed/EmbedChatCore.vue')
})

defineProps<{
  sessionId: string
  sessionSig: string
  visitorId: string
  channelId: string
  token: string
  agentId: string
  kbIds: string[]
  welcomeMessage?: string
  showSuggestedQuestions?: boolean
  showToolSteps?: boolean
  showSources?: boolean
  allowWebSearch?: boolean
  agentWebSearchEnabled?: boolean
  allowFileUpload?: boolean
  agentImageUploadEnabled?: boolean
  useSessionHeaderTitle?: boolean
  hostContext?: Record<string, unknown>
  pendingQuery?: PendingHostQuery | null
}>()

const emit = defineEmits<{
  (e: 'session-title', title: string): void
  (e: 'messages-state', hasMessages: boolean): void
  (e: 'consume-pending-query'): void
  (e: 'clear-pending-queries'): void
}>()
</script>
