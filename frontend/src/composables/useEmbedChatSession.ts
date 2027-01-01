import {
  ref,
  reactive,
  watch,
  nextTick,
  onUnmounted,
  provide,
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
import { historyHasMoreAfterAttempt } from '@/utils/historyPagination'
import { useI18n } from 'vue-i18n'
import { useChatStreamHandler, isPromptCard, type ChatMessage } from '@/composables/useChatStreamHandler'
import { resumeSuspendedRunKey } from '@/utils/suspendedRun'
import { useStickyBottomOnResize } from '@/composables/useStickyBottomOnResize'

export function useEmbedChatSession(options: {
  sessionId: Ref<string>
  sessionSig: Ref<string>
  visitorId: Ref<string>
  channelId: string
  token: Ref<string>
  getEmbedToken?: (rejectedToken?: string) => Promise<string>
  agentId: string
  kbIds: string[]
  allowWebSearch?: boolean
  allowFileUpload?: boolean
  hostContext?: Ref<Record<string, unknown>>
  onMessagesChange?: (has: boolean) => void
  onSessionTitle?: (title: string) => void
  onTurnComplete?: (message: ChatMessage) => void
  onMessagesLoaded?: (messages: ChatMessage[]) => void
}) {
  const { t } = useI18n()
  const { onChunk, error, startStream, stopStream } = useStream()
  const getCurrentEmbedToken = () => options.getEmbedToken?.() ?? Promise.resolve(options.token.value)
  let sendAttempt = 0
  let unmounted = false

  const isAgentStreamSession = () =>
    !!(options.agentId && options.agentId !== 'builtin-quick-answer')

  const limit = ref(20)
  const messagesList = reactive<ChatMessage[]>([])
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
    const { channelId } = options
    const sessionId = options.sessionId.value
    const sessionSig = options.sessionSig.value
    postEmbedMessageReceived(channelId, sessionId, content)
    void getCurrentEmbedToken().then(token => {
      if (!unmounted && sessionId === options.sessionId.value) {
        relayEmbedWebhookEvent(channelId, token, sessionId, sessionSig, { type: 'message_received', content })
      }
    }).catch(() => {
      // The webhook is best-effort and a failed exchange cannot undo the answer.
    })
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
    onTurnComplete: options.onTurnComplete,
    onAfterMsgList: () => options.onMessagesLoaded?.(messagesList),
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
    if (isScrollType) {
      if (historyLoadingMore.value || !hasMoreHistory.value) return
      historyLoadingMore.value = true
    }

    const sessionSig = options.sessionSig.value
    const isCurrent = () => !unmounted && data.session_id === options.sessionId.value
    getCurrentEmbedToken()
      .then(token => {
        if (!isCurrent()) return
        return getEmbedMessageList(
          options.channelId, token, data.session_id, data.limit, data.created_at || undefined, sessionSig,
        )
      })
      .then(async (res) => {
        if (!isCurrent()) return
        const batch = res?.data as ChatMessage[] | undefined
        if (!batch?.length) {
          // No (more) server history. Crucially this also covers the initial
          // load of a brand-new session: leaving hasMoreHistory true here would
          // let a later scroll-to-top re-fetch with an empty cursor (= "latest"),
          // pulling back the just-sent messages and duplicating them.
          hasMoreHistory.value = historyHasMoreAfterAttempt(hasMoreHistory.value, {
            status: 'loaded',
            itemCount: 0,
            pageSize: limit.value,
            cursorAdvanced: false,
          })
          return
        }
        const nextCursor = String(batch[0].created_at)
        const cursorAdvanced = !(isScrollType && created_at.value && nextCursor === created_at.value)
        hasMoreHistory.value = historyHasMoreAfterAttempt(hasMoreHistory.value, {
          status: 'loaded',
          itemCount: batch.length,
          pageSize: limit.value,
          cursorAdvanced,
        })
        if (!cursorAdvanced) {
          return
        }
        created_at.value = nextCursor
        await handleMsgList(batch, isScrollType, scrollHeight)
      })
      .catch((err) => {
        if (!isCurrent()) return
        console.error('Failed to load messages:', err)
        if (isScrollType) {
          hasMoreHistory.value = historyHasMoreAfterAttempt(hasMoreHistory.value, {
            status: 'failed',
          })
        }
      })
      .finally(() => {
        if (isCurrent()) {
          historyLoading.value = false
          historyLoadingMore.value = false
        }
      })
  }

  const handleStopGeneration = () => {
    sendAttempt++
    stopStream()
    const messageId = currentAssistantMessageId.value
    markInFlightAssistantStopped(messageId)
    if (messageId) {
      const sessionId = options.sessionId.value
      const sessionSig = options.sessionSig.value
      getCurrentEmbedToken()
        .then(token => stopEmbedSession(options.channelId, token, sessionId, messageId, sessionSig))
        .catch(err => console.error('Failed to stop embed generation:', err))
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
    const attempt = ++sendAttempt
    const sessionId = options.sessionId.value
    const sessionSig = options.sessionSig.value
    const isCurrent = () => attempt === sendAttempt && sessionId === options.sessionId.value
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
      if (!isCurrent()) return
      console.error('Failed to read attachment:', err)
      embedToast(t('chat.imageReadFailed'))
      isReplying.value = false
      loading.value = false
      return
    }

    if (!isCurrent()) return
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
    postEmbedMessageSent(options.channelId, sessionId, value)
    userHasScrolledUp.value = false
    scrollToBottom(true)

    const agentEnabled = isAgentStreamSession()
    const endpoint = agentEnabled
      ? `/api/v1/embed/${options.channelId}/agent-chat`
      : `/api/v1/embed/${options.channelId}/knowledge-chat`

    const suggestionAttribution = pendingSuggestionAttribution
    pendingSuggestionAttribution = null
    await startStream({
      session_id: sessionId,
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
      get_embed_token: options.getEmbedToken,
      on_embed_accepted: (token) => {
        if (isCurrent()) {
          relayEmbedWebhookEvent(options.channelId, token, sessionId, sessionSig, { type: 'message_sent', query: value })
        }
      },
      embed_session_sig: sessionSig,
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
    const sessionSig = options.sessionSig.value
    const message = messagesList.find((m) => m.role === 'assistant' && (m.agentEventStream || []).some(
      (e) => isPromptCard(e) && e.pending_id === pendingId,
    ))
    const messageId = String(message?.id || '')
    if (!message || !sid || !messageId || isReplying.value) return
    prepareResumedMessage(message, pendingId)
    isReplying.value = true
    stopResumePoll()
    const deadline = Date.now() + 30 * 60 * 1000
    const poll = async () => {
      if (unmounted || options.sessionId.value !== sid) return
      try {
        const token = await getCurrentEmbedToken()
        if (unmounted || options.sessionId.value !== sid) return
        const res = await getEmbedMessageList(options.channelId, token, sid, limit.value, undefined, sessionSig)
        if (unmounted || options.sessionId.value !== sid) return
        const latest = (res?.data as Record<string, unknown>[] | undefined)?.find((m) => m.id === messageId)
        if (!latest || latest.is_completed || latest.run_state === 'awaiting_input' || Date.now() > deadline) {
          resetAndLoad(sid)
          return
        }
      } catch (err) {
        console.error('Failed to poll resumed run:', err)
      }
      if (!unmounted && options.sessionId.value === sid) resumePoll = setTimeout(poll, 2000)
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
      const title = String(data.content || data.data?.title || '').trim()
      if (title) {
        options.onSessionTitle?.(title)
      }
      return
    }
    processStreamChunk(data)
  })

  const resetAndLoad = (sid: string) => {
    stopResumePoll()
    messagesList.splice(0)
    historyLoading.value = true
    historyLoadingMore.value = false
    hasMoreHistory.value = true
    created_at.value = ''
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
    unmounted = true
    sendAttempt++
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
