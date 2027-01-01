import type { Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getChunkByIdOnly } from '@/api/knowledge-base'
import { getEmbedChunkById } from '@/api/embed'
import type { CitationKnowledgeRef } from '@/utils/citationMarkdown'
import { useCitationPopover } from './useCitationPopover'
import { useEmbedTokenResolver } from './useEmbedRequestToken'

export { clearCitationChunkCache } from '@/utils/citationChunkCache'
export type { CitationFloatState } from './useCitationPopover'

export type ChatCitationPopoverOptions = {
  getKnowledgeReferences?: () => CitationKnowledgeRef[] | null | undefined
  embedChannelId?: () => string | undefined
  embedToken?: () => string | undefined
  sessionId?: () => string | undefined
}

export function useChatCitationPopover(rootRef: Ref<HTMLElement | null>, options?: ChatCitationPopoverOptions) {
  const { t } = useI18n()
  const embedTokenResolver = useEmbedTokenResolver()
  return useCitationPopover(rootRef, {
    mode: 'chat',
    getKnowledgeReferences: options?.getKnowledgeReferences,
    getCacheScope: () => {
      const channel = options?.embedChannelId?.()
      const token = options?.embedToken?.()
      return channel && token ? `embed:${channel}:${token}` : options?.sessionId?.() || 'default'
    },
    fetchChunk: async (chunkId) => {
      const channel = options?.embedChannelId?.()
      if (!channel) return getChunkByIdOnly(chunkId)
      // Embedded chat exposes an on-demand resolver; resolve right before the
      // request so an expired `ems_` token is renewed instead of sent as-is.
      const token = embedTokenResolver ? await embedTokenResolver() : options?.embedToken?.()
      return token ? getEmbedChunkById(channel, token, chunkId) : getChunkByIdOnly(chunkId)
    },
    notFoundError: () => t('agentStream.citation.notFound'),
    loadError: () => t('agentStream.citation.loadFailed'),
  })
}
