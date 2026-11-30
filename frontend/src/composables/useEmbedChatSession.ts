import {
  ref,
  reactive,
  watch,
  nextTick,
  onMounted,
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
import { useChatStreamHandler } from '@/composables/useChatStreamHandler'
import { persistedAssistantId } from '@/utils/steerStreamFork'
import { findPromptHistoryRow, resumeSuspendedRunKey } from '@/utils/suspendedRun'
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
    findResumablePrompt,
    restorePromptHistory,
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

  let historyVersion = 0
  const getmsgList = (
    data: { session_id: string; created_at?: string; limit: number },
    isScrollType = false,
    scrollHeight?: number,
  ) => {
    if (isScrollType) {
      if (historyLoadingMore.value || !hasMoreHistory.value) return
      historyLoadingMore.value = true
    }

    const version = historyVersion
    const isCurrent = () => version === historyVersion && data.session_id === options.sessionId.value
    getEmbedMessageList(
      options.channelId,
      options.token.value,
      data.session_id,
      data.limit,
      data.created_at || undefined,
      options.sessionSig.value,
    )
      .then(async (res) => {
        if (!isCurrent()) return
        const batch = res?.data as Record<string, unknown>[] | undefined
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
        if (!isCurrent()) return
        historyLoading.value = false
        historyLoadingMore.value = false
      })
  }

  const handleStopGeneration = () => {
    stopResumePoll()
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
      onPrepared?: () => void
    } = {},
  ) => {
    stopResumePoll()
    stopStream()
    prepareForNewOutgoingMessage()
    const outboundQuery = buildQueryWithHostContext(value, options.hostContext?.value)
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

  // Embed follows the resumed run through its signed history endpoint.
  let resumePoll: ReturnType<typeof setTimeout> | null = null
  let resumeVersion = 0
  let displayedSession = ''
  const followedPrompts = new Set<string>()
  const stopResumePoll = () => {
    resumeVersion++
    if (resumePoll !== null) clearTimeout(resumePoll)
    resumePoll = null
  }
  const followResumedRun = (pendingId: string) => {
    const sid = options.sessionId.value
    if (!sid || displayedSession !== sid || followedPrompts.has(pendingId)) return
    const message = findResumablePrompt(pendingId, sid)
    if (!message) return
    const messageId = persistedAssistantId(message)
    if (isStreaming.value && !isReplying.value &&
      persistedAssistantId(messagesList.filter(m => m.role === 'assistant').at(-1)) !== messageId) return

    // The resolve POST can succeed before the suspended stream's final event.
    // Detach that stream locally; the resumed generation is already running.
    followedPrompts.add(pendingId)
    stopResumePoll()
    stopStream()
    prepareResumedMessage(message, pendingId)
    currentAssistantMessageId.value = messageId
    isReplying.value = true
    const version = resumeVersion
    const isCurrent = () => resumeVersion === version && options.sessionId.value === sid
    const deadline = Date.now() + 30 * 60 * 1000
    const finish = () => {
      stopResumePoll()
      currentAssistantMessageId.value = ''
      isReplying.value = false
      loading.value = false
    }
    const finishWithError = () => {
      finish()
      embedToast(t('embedPublish.historyLoadFailed'))
    }
    let sawRunning = false
    const poll = async () => {
      if (!isCurrent()) return
      try {
        const latest = await findPromptHistoryRow(messageId, limit.value, async before => {
          const res = await getEmbedMessageList(
            options.channelId, options.token.value, sid, limit.value, before || undefined, options.sessionSig.value,
          )
          return (res?.data || []) as Record<string, unknown>[]
        }, isCurrent)
        if (!isCurrent()) return
        if (!latest) {
          finishWithError()
          return
        }
        const pending = latest.pending_prompt as { id?: string } | undefined
        const awaiting = latest.run_state === 'awaiting_input'
        // The answered prompt may still be visible while its resume is starting.
        const awaitingNext = awaiting && (pending?.id ? pending.id !== pendingId : sawRunning)
        if (latest.is_completed || awaitingNext) {
          if (!restorePromptHistory(latest, pendingId, false)) {
            finishWithError()
            return
          }
          finish()
          options.onMessagesLoaded?.(messagesList)
          scrollToBottom()
          return
        }
        if (!awaiting) sawRunning = true
      } catch (err) {
        if (!isCurrent()) return
        const failure = err as { $httpStatus?: number; status?: number } | null
        const status = failure?.$httpStatus ?? failure?.status
        if (status === 403 || status === 404 || status === 410) {
          finishWithError()
          return
        }
        console.error('Failed to poll resumed run:', err)
      }
      if (Date.now() >= deadline) {
        finishWithError()
        return
      }
      resumePoll = setTimeout(poll, 2000)
    }
    resumePoll = setTimeout(poll, 1000)
  }
  provide(resumeSuspendedRunKey, followResumedRun)

  watch(error, (newError) => {
    if (newError && resumePoll === null) {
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

  const resetAndLoad = (sid: string) => {
    displayedSession = sid
    followedPrompts.clear()
    historyVersion++
    stopResumePoll()
    stopStream()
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

  onMounted(() => {
    loading.value = false
    isReplying.value = false
  })

  onUnmounted(() => {
    displayedSession = ''
    historyVersion++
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
    handleStopGeneration,
    setSuggestionAttribution: (suggestionSetId: string, questionId: string) => {
      pendingSuggestionAttribution = { suggestion_set_id: suggestionSetId, question_id: questionId }
    },
  }
}
