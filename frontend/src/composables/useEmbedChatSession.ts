import {
  ref,
  reactive,
  watch,
  nextTick,
  onUnmounted,
  provide,
  toRaw,
  type Ref,
} from 'vue'
import { useStream } from '@/api/chat/streame'
import {
  getEmbedMessageList,
  postEmbedMessageSent,
  postEmbedMessageReceived,
  relayEmbedWebhookEvent,
  stopEmbedSession,
} from '@/api/embed'
import { embedToast } from '@/utils/embedToast'
import { buildQueryWithHostContext, stripHostContextFromQuery } from '@/utils/embedContext'
import { fileToDataURI } from '@/utils/embedFile'
import { advanceMessageHistoryPosition, createMessageHistoryPosition, captureHistorySnapshot, replaceHistorySnapshot, dedupeHistoryMessages } from '@/utils/historyPagination'
import { useI18n } from 'vue-i18n'
import { useChatStreamHandler, isPromptCard } from '@/composables/useChatStreamHandler'
import { resumeSuspendedRunKey } from '@/utils/suspendedRun'
import { useStickyBottomOnResize } from '@/composables/useStickyBottomOnResize'

export function useEmbedChatSession(options: {
  sessionId: Ref<string>
  sessionSig: Ref<string>
  visitorId: Ref<string>
  channelId: string
  token: Ref<string>
  agentId: string
  kbIds: string[]
  allowWebSearch?: boolean
  allowFileUpload?: boolean
  hostContext?: Ref<Record<string, unknown>>
  onMessagesChange?: (has: boolean) => void
  onSessionTitle?: (title: string) => void
  onTurnComplete?: (message: Record<string, unknown>) => void
  onMessagesLoaded?: (messages: Record<string, unknown>[]) => void
}) {
  const { t } = useI18n()
  const { onChunk, error, isStreaming, startStream, stopStream } = useStream()

  const isAgentStreamSession = () =>
    !!(options.agentId && options.agentId !== 'builtin-quick-answer')

  const limit = ref(20)
  const messagesList = reactive<Record<string, unknown>[]>([])
  watch(
    () => messagesList.length,
    (len) => options.onMessagesChange?.(len > 0),
    { immediate: true },
  )

  const isReplying = ref(false)
  const currentAssistantMessageId = ref('')
  const isFirstEnter = ref(true)
  const loading = ref(false)
  const historyLoading = ref(true)
  const historyLoadingMore = ref(false)
  const hasMoreHistory = ref(true)
  const created_at = ref('')
  let historyPosition = createMessageHistoryPosition()
  let historyLoadVersion = 0
  let historyRequestVersion = 0
  let pendingHistorySnapshot: Set<Record<string, unknown>> | undefined
  let applyHistoryOrder: (() => void) | undefined
  const liveHistoryMessages = new WeakSet<Record<string, unknown>>()
  const retainLiveHistoryMessage = (message: Record<string, unknown> | undefined) => {
    if (!message) return
    pendingHistorySnapshot?.delete(toRaw(message))
    liveHistoryMessages.add(toRaw(message))
  }
  const fullContent = ref('')
  let pendingSuggestionAttribution: { suggestion_set_id: string; question_id: string } | null = null
  const scrollContainer = ref<HTMLElement | null>(null)
  const userHasScrolledUp = ref(false)
  const SCROLL_BOTTOM_THRESHOLD = 80

  const isNearBottom = () => {
    if (!scrollContainer.value) return true
    const { scrollTop, scrollHeight, clientHeight } = scrollContainer.value
    return scrollHeight - scrollTop - clientHeight < SCROLL_BOTTOM_THRESHOLD
  }

  const getUserQuery = (index: number) => {
    if (index <= 0) return ''
    const previous = messagesList[index - 1]
    if (previous && previous.role === 'user') {
      return stripHostContextFromQuery(String(previous.content || ''))
    }
    return ''
  }

  const scrollToBottom = (force = false) => {
    if (!force && userHasScrolledUp.value) return
    nextTick(() => {
      if (scrollContainer.value) {
        scrollContainer.value.scrollTop = scrollContainer.value.scrollHeight
      }
    })
  }

  const onClickScrollToBottom = () => {
    userHasScrolledUp.value = false
    scrollToBottom(true)
  }

  useStickyBottomOnResize(scrollContainer, userHasScrolledUp)

  const debounce = <T extends (...args: never[]) => void>(fn: T, delay: number) => {
    let timer: ReturnType<typeof setTimeout>
    return (...args: Parameters<T>) => {
      clearTimeout(timer)
      timer = setTimeout(() => fn(...args), delay)
    }
  }

  const notifyEmbedReceived = (content: string) => {
    if (!content?.trim()) return
    postEmbedMessageReceived(options.channelId, options.sessionId.value, content)
    relayEmbedWebhookEvent(
      options.channelId,
      options.token.value,
      options.sessionId.value,
      options.sessionSig.value,
      { type: 'message_received', content },
    )
  }

  const {
    shouldRenderAssistantMessage,
    shouldShowGlobalTypingIndicator,
    handleMsgList,
    processStreamChunk,
    prepareForNewOutgoingMessage,
    prepareResumedMessage,
    markInFlightAssistantStopped,
  } = useChatStreamHandler({
    messagesList,
    loading,
    isReplying,
    currentAssistantMessageId,
    fullContent,
    isAgentStreamSession,
    scrollToBottom,
    onReplyComplete: notifyEmbedReceived,
    onTurnComplete: (message) => {
      retainLiveHistoryMessage(message)
      options.onTurnComplete?.(message)
    },
    onMessageCreated: retainLiveHistoryMessage,
    onMessageUpdated: retainLiveHistoryMessage,
    onAgentAnswerDone: retainLiveHistoryMessage,
    onAgentChunkBound: retainLiveHistoryMessage,
    onAgentQuery: (_data, message) => {
      retainLiveHistoryMessage(message)
      retainLiveHistoryMessage([...messagesList].reverse().find(row => row.role === 'user'))
      dedupeHistoryMessages(messagesList, liveHistoryMessages)
    },
    onAfterMsgList: () => {
      const apply = applyHistoryOrder
      applyHistoryOrder = undefined
      apply?.()
      return options.onMessagesLoaded?.(messagesList)
    },
    onError: embedToast,
    isFirstEnter,
    scrollContainer,
  })

  const onChatScrollTop = () => {
    if (historyLoadingMore.value || !hasMoreHistory.value) return
    if (!scrollContainer.value) return
    const { scrollTop, scrollHeight } = scrollContainer.value
    isFirstEnter.value = false
    if (scrollTop <= 0) {
      getmsgList(
        {
          session_id: options.sessionId.value,
          created_at: created_at.value,
          limit: limit.value,
        },
        true,
        scrollHeight,
      )
    }
  }

  const debouncedScrollTop = debounce(onChatScrollTop, 500)

  let lastScrollTop = 0
  const handleScroll = () => {
    const el = scrollContainer.value
    if (el) {
      const currentTop = el.scrollTop
      // Only an actual upward scroll detaches from the live edge. Content that
      // grows after a chunk (images, diagrams) keeps scrollTop fixed and would
      // otherwise fire a stale scroll event that falsely marks the user as
      // scrolled up, killing the auto-follow during streaming.
      if (currentTop < lastScrollTop - 1) {
        userHasScrolledUp.value = !isNearBottom()
      } else if (isNearBottom()) {
        userHasScrolledUp.value = false
      }
      lastScrollTop = currentTop
    }
    debouncedScrollTop()
  }

  const getmsgList = (
    data: { session_id: string; created_at?: string; limit: number },
    isScrollType = false,
    scrollHeight?: number,
  ) => {
    const version = historyLoadVersion
    const isCurrentSession = () => version === historyLoadVersion && data.session_id === options.sessionId.value
    if (!isCurrentSession()) return
    if (isScrollType && (historyLoadingMore.value || !hasMoreHistory.value)) return
    const requestVersion = ++historyRequestVersion
    const isCurrent = () => isCurrentSession() && requestVersion === historyRequestVersion
    historyLoadingMore.value = true
    const snapshot = isScrollType ? undefined : captureHistorySnapshot(
      messagesList, isStreaming?.value ? { assistantId: currentAssistantMessageId.value } : undefined,
    )
    if (snapshot) pendingHistorySnapshot = snapshot
    const previous = isScrollType ? historyPosition : createMessageHistoryPosition()
    return getEmbedMessageList(
      options.channelId,
      options.token.value,
      data.session_id,
      data.limit,
      previous.beforeTime || undefined,
      options.sessionSig.value,
      previous.cursor,
    )
      .then(async (res) => {
        if (!isCurrent()) return
        const batch = res?.data as Record<string, unknown>[] | undefined
        if (!Array.isArray(batch)) throw new Error('Invalid session history page')
        const next = advanceMessageHistoryPosition(previous, res, batch, data.limit)
        if (!next.cursorAdvanced) {
          hasMoreHistory.value = false
          return
        }
        let prepend = isScrollType
        if (snapshot) {
          const retained = replaceHistorySnapshot(messagesList, snapshot)
          for (const message of retained) liveHistoryMessages.add(toRaw(message))
          prepend = retained.length > 0
          if (pendingHistorySnapshot === snapshot) pendingHistorySnapshot = undefined
        }
        historyPosition = next.position
        created_at.value = historyPosition.beforeTime
        hasMoreHistory.value = next.hasMore
        historyLoading.value = false
        historyLoadingMore.value = false
        if (batch.length) {
          const apply = () => {
            if (isCurrent()) dedupeHistoryMessages(messagesList, liveHistoryMessages, batch)
          }
          if (snapshot && prepend) applyHistoryOrder = apply
          let handled
          try {
            handled = handleMsgList(batch, prepend, scrollHeight)
          } finally {
            if (applyHistoryOrder === apply) applyHistoryOrder = undefined
          }
          await handled
        }
      })
      .catch((err) => {
        if (!isCurrent()) return
        console.error('Failed to load messages:', err)
      })
      .finally(() => {
        if (pendingHistorySnapshot === snapshot) pendingHistorySnapshot = undefined
        if (!isCurrent()) return
        historyLoading.value = false
        historyLoadingMore.value = false
      })
  }

  const handleStopGeneration = () => {
    stopStream()
    markInFlightAssistantStopped(currentAssistantMessageId.value)
    const messageId = currentAssistantMessageId.value
    if (messageId) {
      stopEmbedSession(
        options.channelId,
        options.token.value,
        options.sessionId.value,
        messageId,
        options.sessionSig.value,
      ).catch((err) => console.error('Failed to stop embed generation:', err))
    }
    loading.value = false
    isReplying.value = false
  }

  const sendMsg = async (
    value: string,
    opts: {
      webSearchEnabled?: boolean
      imageFiles?: File[]
      attachmentFiles?: File[]
      hostContextOverride?: Record<string, unknown>
      onPrepared?: () => void
    } = {},
  ) => {
    stopStream()
    prepareForNewOutgoingMessage()
    const outboundQuery = buildQueryWithHostContext(
      value,
      opts.hostContextOverride ?? options.hostContext?.value,
    )
    const visitorWebSearchEnabled = opts.webSearchEnabled ?? false
    const imageFiles = (options.allowFileUpload ? opts.imageFiles : undefined) || []
    const attachmentFiles = (options.allowFileUpload ? opts.attachmentFiles : undefined) || []
    isReplying.value = true
    loading.value = true

    const imageAttachments: Array<{ data: string }> = []
    const displayImages: Array<{ url: string }> = []
    const attachmentUploads: Array<{ data: string; file_name: string; file_size: number }> = []
    const displayAttachments: Array<{ file_name: string; file_size: number }> = []
    try {
      for (const file of imageFiles) {
        const dataURI = String(await fileToDataURI(file))
        imageAttachments.push({ data: dataURI })
        displayImages.push({ url: dataURI })
      }
      for (const file of attachmentFiles) {
        const dataURI = String(await fileToDataURI(file))
        attachmentUploads.push({ data: dataURI, file_name: file.name, file_size: file.size })
        displayAttachments.push({ file_name: file.name, file_size: file.size })
      }
    } catch (err) {
      console.error('Failed to read attachment:', err)
      embedToast(t('chat.imageReadFailed'))
      isReplying.value = false
      loading.value = false
      return
    }

    messagesList.push({
      content: value,
      role: 'user',
      mentioned_items: [],
      images: displayImages,
      attachments: displayAttachments,
      channel: 'embed',
      created_at: new Date().toISOString(),
    })
    opts.onPrepared?.()
    postEmbedMessageSent(options.channelId, options.sessionId.value, value)
    relayEmbedWebhookEvent(
      options.channelId,
      options.token.value,
      options.sessionId.value,
      options.sessionSig.value,
      { type: 'message_sent', query: value },
    )
    userHasScrolledUp.value = false
    scrollToBottom(true)

    const agentEnabled = isAgentStreamSession()
    const endpoint = agentEnabled
      ? `/api/v1/embed/${options.channelId}/agent-chat`
      : `/api/v1/embed/${options.channelId}/knowledge-chat`

    const suggestionAttribution = pendingSuggestionAttribution
    pendingSuggestionAttribution = null
    await startStream({
      session_id: options.sessionId.value,
      knowledge_base_ids: options.kbIds,
      knowledge_ids: [],
      agent_enabled: agentEnabled,
      agent_id: options.agentId,
      web_search_enabled: (options.allowWebSearch ?? false) && visitorWebSearchEnabled,
      summary_model_id: '',
      mcp_service_ids: [],
      mentioned_items: [],
      images: imageAttachments.length > 0 ? imageAttachments : undefined,
      attachment_uploads: attachmentUploads.length > 0 ? attachmentUploads : undefined,
      query: outboundQuery,
      suggestion_attribution: suggestionAttribution || undefined,
      method: 'POST',
      url: endpoint,
      embed_token: options.token.value,
      embed_session_sig: options.sessionSig.value,
      embed_visitor_id: options.visitorId.value,
    })
  }

  // Embed has no stream to re-attach to, so a resumed run is followed by
  // polling history until its message settles, then reloading it.
  let resumePoll: ReturnType<typeof setTimeout> | null = null
  const stopResumePoll = () => {
    if (resumePoll) clearTimeout(resumePoll)
    resumePoll = null
  }
  const followResumedRun = (pendingId: string) => {
    const sid = options.sessionId.value
    const version = historyLoadVersion
    const isCurrent = () => version === historyLoadVersion && options.sessionId.value === sid
    const message = messagesList.find((m) => m.role === 'assistant' && ((m.agentEventStream as Record<string, unknown>[] | undefined) || []).some(
      (e) => isPromptCard(e) && e.pending_id === pendingId,
    ))
    const messageId = String(message?.id || '')
    if (!message || !sid || !messageId || isReplying.value) return
    prepareResumedMessage(message, pendingId)
    isReplying.value = true
    stopResumePoll()
    const deadline = Date.now() + 30 * 60 * 1000
    const poll = async () => {
      if (!isCurrent()) return
      try {
        const res = await getEmbedMessageList(
          options.channelId, options.token.value, sid, limit.value, undefined, options.sessionSig.value,
        )
        if (!isCurrent()) return
        const latest = (res?.data as Record<string, unknown>[] | undefined)?.find((m) => m.id === messageId)
        if (!latest || latest.is_completed || latest.run_state === 'awaiting_input' || Date.now() > deadline) {
          resetAndLoad(sid, true)
          return
        }
      } catch (err) {
        if (!isCurrent()) return
        console.error('Failed to poll resumed run:', err)
      }
      resumePoll = setTimeout(poll, 2000)
    }
    resumePoll = setTimeout(poll, 1000)
  }
  provide(resumeSuspendedRunKey, followResumedRun)

  watch(error, (newError) => {
    if (newError) {
      embedToast(newError)
      isReplying.value = false
      loading.value = false
      currentAssistantMessageId.value = ''
    }
  })

  onChunk((data) => {
    if (data.response_type === 'session_title') {
      const title = String(data.content || (data.data as { title?: string })?.title || '').trim()
      if (title) {
        options.onSessionTitle?.(title)
      }
      return
    }
    processStreamChunk(data)
  })

  const resetAndLoad = (sid: string, preserveHistory = false) => {
    historyLoadVersion += 1
    pendingHistorySnapshot = undefined
    applyHistoryOrder = undefined
    stopResumePoll()
    // A same-session refresh keeps its successful frontier until the new page
    // validates, so a failed replacement can still retry that older history.
    if (!preserveHistory) {
      historyPosition = createMessageHistoryPosition()
      messagesList.splice(0)
      hasMoreHistory.value = true
      created_at.value = ''
    }
    historyLoading.value = true
    historyLoadingMore.value = false
    loading.value = false
    isReplying.value = false
    currentAssistantMessageId.value = ''
    userHasScrolledUp.value = false
    isFirstEnter.value = true
    fullContent.value = ''
    if (!sid) {
      historyLoading.value = false
      return
    }
    getmsgList({ session_id: sid, created_at: '', limit: limit.value })
  }

  watch(
    () => options.sessionId.value,
    (sid) => resetAndLoad(sid),
    { immediate: true },
  )

  onUnmounted(() => {
    historyLoadVersion += 1
    stopResumePoll()
    stopStream()
    fullContent.value = ''
  })

  return {
    messagesList,
    loading,
    isReplying,
    historyLoading,
    scrollContainer,
    userHasScrolledUp,
    isFirstEnter,
    shouldRenderAssistantMessage,
    shouldShowGlobalTypingIndicator,
    getUserQuery,
    handleScroll,
    scrollToBottom,
    onClickScrollToBottom,
    sendMsg,
    reloadHistory: () => resetAndLoad(options.sessionId.value),
    handleStopGeneration,
    setSuggestionAttribution: (suggestionSetId: string, questionId: string) => {
      pendingSuggestionAttribution = { suggestion_set_id: suggestionSetId, question_id: questionId }
    },
  }
}
