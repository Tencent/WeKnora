import { unref, type MaybeRef, type Ref } from 'vue'
import { getEmbedChunkById } from '@/api/embed'
import type { CitationKnowledgeRef } from '@/utils/citationMarkdown'
import { useCitationPopover } from './useCitationPopover'
import { useEmbedTokenResolver } from './useEmbedRequestToken'

type EmbedCitationPopoverOptions = {
  getKnowledgeReferences?: () => CitationKnowledgeRef[] | null | undefined
}

export function useEmbedCitationPopover(
  rootRef: Ref<HTMLElement | null>,
  channelId: MaybeRef<string>,
  token: MaybeRef<string>,
  options?: EmbedCitationPopoverOptions,
) {
  const embedTokenResolver = useEmbedTokenResolver()
  return useCitationPopover(rootRef, {
    mode: 'embed',
    getKnowledgeReferences: options?.getKnowledgeReferences,
    getCacheScope: () => `embed:${unref(channelId)}:${unref(token)}`,
    fetchChunk: async (chunkId) => {
      // Renew on demand before each request; the token prop may be expired.
      const resolvedToken = embedTokenResolver ? await embedTokenResolver() : unref(token)
      return getEmbedChunkById(unref(channelId), resolvedToken, chunkId)
    },
    loadError: () => 'Failed to load',
  })
}
