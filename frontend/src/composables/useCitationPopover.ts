import { onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'
import { parseCitationURL, resolveCitationChunkId, type CitationKnowledgeRef } from '@/utils/citationMarkdown'
import {
  getCitationChunkCache,
  setCitationChunkCache,
  type CitationChunkCacheValue,
} from '@/utils/citationChunkCache'
import { useChatReferencesDrawer } from '@/composables/useChatReferencesDrawer'
import type { ReferenceHighlightTarget } from '@/utils/referenceSources'
import { citationAnchorText } from '@/utils/citationAnchor'

export type CitationFloatState = {
  visible: boolean
  type: 'kb' | 'web'
  top: number
  left: number
  title: string
  content: string
  url: string
  loading: boolean
  error: string
}

type CitationPopoverOptions = {
  mode: 'chat' | 'embed'
  getKnowledgeReferences?: () => CitationKnowledgeRef[] | null | undefined
  getCacheScope: () => string
  fetchChunk: (chunkId: string) => Promise<{ data?: { content?: unknown } } | undefined>
  notFoundError?: () => string
  loadError: () => string
}

/** Shared interaction lifecycle; entry points retain their access and error policies. */
export function useCitationPopover(rootRef: Ref<HTMLElement | null>, options: CitationPopoverOptions) {
  const referencesDrawer = useChatReferencesDrawer()
  const isChat = options.mode === 'chat'
  const popupSelector = `.${options.mode}-citation-float`
  const float = ref<CitationFloatState>({
    visible: false,
    type: 'kb',
    top: 0,
    left: 0,
    title: '',
    content: '',
    url: '',
    loading: false,
    error: '',
  })

  let hoverTimer: number | null = null
  let closeTimer: number | null = null

  let requestVersion = 0
  // A single component can receive repeated hover/click events before a
  // request settles. Share that request within its current access scope.
  const inFlight = new Map<string, Promise<CitationChunkCacheValue>>()
  let boundRoot: HTMLElement | null = null
  let disposed = false

  const cancelHover = () => {
    if (hoverTimer !== null) window.clearTimeout(hoverTimer)
    hoverTimer = null
  }

  const reset = () => {
    requestVersion++
    inFlight.clear()
    cancelHover()
    cancelClose()
    float.value.visible = false
    float.value.loading = false
    float.value.content = ''
    float.value.error = ''
  }

  const resolveChunkId = (el: HTMLElement) => {
    const raw = el.getAttribute('data-chunk-id') || ''
    return resolveCitationChunkId(raw, {
      doc: el.getAttribute('data-doc') || '',
      kbId: el.getAttribute('data-kb-id') || '',
    }, options.getKnowledgeReferences?.()) || raw
  }

  const positionFor = (el: HTMLElement, offsetY = 0) => {
    const rect = el.getBoundingClientRect()
    float.value.top = rect.bottom + window.scrollY + 6 + offsetY
    const maxLeft = Math.max(0, window.innerWidth - 320)
    float.value.left = window.scrollX + Math.max(0, Math.min(rect.left, maxLeft))
  }

  const openWeb = (el: HTMLElement) => {
    const url = parseCitationURL(el.getAttribute('data-url'))?.href
    if (!url) return
    requestVersion++
    float.value.type = 'web'
    float.value.url = url
    float.value.title = el.querySelector('.tip-title')?.textContent || ''
    float.value.content = ''
    float.value.loading = false
    float.value.error = ''
    float.value.visible = true
    positionFor(el)
  }

  const openKb = async (el: HTMLElement, retry = false) => {
    // Embedded hover historically loads the raw ID; drawer highlights resolve aliases.
    const chunkId = isChat ? resolveChunkId(el) : el.getAttribute('data-chunk-id') || ''
    const title = el.getAttribute('data-doc') || ''
    if (!chunkId) return
    const version = ++requestVersion
    float.value.type = 'kb'
    float.value.title = title
    float.value.url = ''
    float.value.visible = true
    positionFor(el, 4)

    const scope = options.getCacheScope()
    const key = JSON.stringify([scope, chunkId])
    const cached = getCitationChunkCache(scope, chunkId)
    const retryDue = cached?.retryable && (retry || Date.now() >= (cached.retryAfter ?? Infinity))
    if (!inFlight.has(key) && cached && !retryDue) {
      float.value.content = cached.content
      float.value.error = cached.error || ''
      float.value.loading = false
      return
    }

    float.value.loading = true
    float.value.error = ''
    float.value.content = ''
    let request = inFlight.get(key)
    if (!request) {
      request = (async (): Promise<CitationChunkCacheValue> => {
        try {
          const res = await options.fetchChunk(chunkId)
          const content = String(res?.data?.content || '').trim()
          return { content, ...(!content && options.notFoundError ? { error: options.notFoundError() } : {}) }
        } catch (error: unknown) {
          // A missing/deleted chunk stays cached; other failures may be
          // transient: explicit clicks retry immediately, hovers after a short cooldown.
          const httpError = error as { $httpStatus?: unknown; status?: unknown } | null
          const status = httpError?.$httpStatus ?? httpError?.status
          const retryable = status !== 404
          return { content: '', error: options.loadError(), retryable,
            ...(retryable ? { retryAfter: Date.now() + 5000 } : {}) }
        }
      })()
      inFlight.set(key, request)
    }
    const result = await request
    if (inFlight.get(key) === request) inFlight.delete(key)
    // Replaced hovers, roots and access scopes must not receive late responses.
    if (disposed || version !== requestVersion || scope !== options.getCacheScope()) return
    setCitationChunkCache(scope, chunkId, result)
    float.value.content = result.content
    float.value.error = result.error || ''
    float.value.loading = false
  }

  const scheduleClose = () => {
    cancelClose()
    closeTimer = window.setTimeout(() => {
      closeTimer = null
      if (isChat && document.querySelector(`.citation-kb:hover, .citation-web:hover, ${popupSelector}:hover`)) return
      float.value.visible = false
    }, 120)
  }

  const cancelClose = () => {
    if (closeTimer !== null) {
      window.clearTimeout(closeTimer)
      closeTimer = null
    }
  }

  const onMouseOver = (e: Event) => {
    const target = e.target as HTMLElement
    const kbEl = target.closest?.('.citation-kb') as HTMLElement | null
    const webEl = target.closest?.('.citation-web') as HTMLElement | null
    if (!kbEl && !webEl) return
    cancelClose()
    cancelHover()
    hoverTimer = window.setTimeout(() => {
      hoverTimer = null
      if (kbEl) void openKb(kbEl)
      else if (webEl) openWeb(webEl)
    }, kbEl ? 80 : 40)
  }

  const onMouseOut = (e: Event) => {
    const rt = (e as MouseEvent).relatedTarget as HTMLElement | null
    if (rt?.closest?.(`.citation-kb, .citation-web, ${popupSelector}`)) return
    cancelHover()
    scheduleClose()
  }

  const openDrawerForCitation = (payload: ReferenceHighlightTarget) => {
    const refs = options?.getKnowledgeReferences?.() || []
    if (!referencesDrawer || !refs.length) return false
    // A delayed hover or an in-flight load must not resurrect a popup after
    // the user has opened the references drawer instead.
    reset()
    referencesDrawer.open({
      references: refs,
      highlight: payload,
    })
    return true
  }

  const onClick = (e: Event) => {
    const target = e.target as HTMLElement
    const webEl = target.closest?.('.citation-web') as HTMLElement | null
    if (webEl) {
      e.preventDefault()
      e.stopPropagation()
      const url = parseCitationURL(webEl.getAttribute('data-url'))?.href
      if (!url) return
      if (openDrawerForCitation({ url })) return
      openWeb(webEl)
      return
    }

    const kbEl = target.closest?.('.citation-kb') as HTMLElement | null
    if (kbEl) {
      e.preventDefault()
      e.stopPropagation()
      const chunkId = resolveChunkId(kbEl)
      // Chat opens the cited document at the cited passage; the embed has no
      // access to original files and keeps the reference list.
      const source = isChat ? { anchorText: citationAnchorText(kbEl), openSource: true,
        documentTitle: kbEl.getAttribute('data-doc') || '', knowledgeBaseId: kbEl.getAttribute('data-kb-id') || '' } : {}
      if (openDrawerForCitation({ chunkId, ...source })) return
      void openKb(kbEl, true)
      return
    }
    if (!isChat && target.closest?.('.citation-wiki')) {
      e.preventDefault()
      e.stopPropagation()
    }
  }

  const onViewportChange = () => {
    if (float.value.visible) scheduleClose()
  }

  const unbind = () => {
    boundRoot?.removeEventListener('mouseover', onMouseOver, true)
    boundRoot?.removeEventListener('mouseout', onMouseOut, true)
    boundRoot?.removeEventListener('click', onClick, true)
    window.removeEventListener('scroll', onViewportChange, true)
    window.removeEventListener('resize', onViewportChange, true)
    boundRoot = null
  }

  const rebind = () => {
    if (disposed || boundRoot === rootRef.value) return
    unbind()
    reset()
    boundRoot = rootRef.value
    if (!boundRoot) return
    boundRoot.addEventListener('mouseover', onMouseOver, true)
    boundRoot.addEventListener('mouseout', onMouseOut, true)
    boundRoot.addEventListener('click', onClick, true)
    if (isChat) {
      window.addEventListener('scroll', onViewportChange, true)
      window.addEventListener('resize', onViewportChange, true)
    }
  }

  watch(rootRef, rebind, { flush: 'post' })
  watch(options.getCacheScope, reset, { flush: 'sync' })
  onMounted(rebind)
  onBeforeUnmount(() => {
    disposed = true
    unbind()
    reset()
  })

  return { float, rebind, cancelClose, scheduleClose }
}
