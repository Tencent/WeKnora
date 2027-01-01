<template>
  <div class="reference-source">
    <div class="reference-source__meta">
      <ArtifactFileIcon :file-name="displayName" />
      <div class="reference-source__meta-main">
        <h4 class="reference-source__title" :title="displayTitle">{{ displayTitle }}</h4>
        <p v-if="kbName" class="reference-source__kb" :title="kbName">
          <t-icon name="folder" size="14px" />{{ kbName }}
        </p>
        <p v-if="statusText" class="reference-source__status" :class="`is-${status}`">{{ statusText }}</p>
      </div>
      <div ref="toolbarSlot" class="reference-source__toolbar" />
      <t-button
        v-if="mode === 'file' && locate"
        theme="default" variant="text" size="small" shape="square"
        :title="t('chat.referenceSourceRelocate')" :aria-label="t('chat.referenceSourceRelocate')"
        @click="relocate"
      >
        <template #icon><t-icon name="location" /></template>
      </t-button>
      <a
        v-if="documentHref"
        class="reference-source__open"
        :href="documentHref"
        target="_blank"
        rel="noopener noreferrer"
        :title="t('chat.navigateToDocument')"
        :aria-label="t('chat.navigateToDocument')"
      >
        <t-icon name="jump" size="16px" />
      </a>
    </div>

    <div v-if="mode === 'loading'" class="reference-source__placeholder">
      <t-loading size="small" />
    </div>

    <DocumentPreview
      v-else-if="mode === 'file'"
      class="reference-source__preview"
      :knowledge-id="target.knowledgeId"
      :knowledge-base-id="meta.knowledgeBaseId || target.knowledgeBaseId"
      :file-type="isManual ? 'md' : meta.fileType"
      :file-name="meta.fileName || displayName"
      :active="active"
      source-mode
      fill-height
      :toolbar-target="toolbarSlot"
      :locate="locate"
      @located="onLocated"
    />

    <div v-else-if="mode === 'web'" class="reference-source__web">
      <p class="reference-source__quote" v-html="highlightedWebQuote" />
      <t-button theme="primary" variant="outline" size="small" @click="openWebSource">
        <template #icon><t-icon name="jump" /></template>
        {{ t('chat.referenceSourceOpenWeb') }}
      </t-button>
      <p class="reference-source__url">{{ meta.knowledgeSource }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { sourceImageDigest } from '@/utils/sourceImage'
import { buildProtectedFileRequest, resolveProtectedFileAccess } from '@/utils/protectedFileAccess'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import DocumentPreview from '@/components/document-preview.vue'
import ArtifactFileIcon from '@/views/chat/components/ArtifactFileIcon.vue'
import { getChunkByIdOnly, getKnowledgeDetails } from '@/api/knowledge-base/index'
import { useChatResourcesStore } from '@/stores/chatResources'
import { isKnownPreviewableFile } from '@/utils/filePreview'
import { highlightText } from '@/components/GlobalCommandPalette/useHighlight'
import { normalizeHighlightQuery, type ReferenceSourceTarget } from '@/utils/referenceSources'
import {
  locatorPages,
  mergeSourceLocators,
  parseSourceLocators,
  selectLocatorsForSentence,
  selectQuoteForSentence,
  sourceQuoteText,
  sourceImageContext,
  quotedSourceExcerpt,
  textFragmentUrl,
  type SourceLocateRequest,
  type SourceLocator,
} from '@/utils/sourceLocator'

const props = defineProps<{
  target: ReferenceSourceTarget
  /** The user's question, for highlighting its keywords in the web quote. */
  query?: string
  active: boolean
}>()

const emit = defineEmits<{
  /** The cited document has no original file this view can show. */
  unavailable: []
}>()

const { t } = useI18n()
const router = useRouter()
const chatResources = useChatResourcesStore()
// Provenance of the cited document: multi-KB (and cross-tenant shared) answers
// need the source knowledge base visible, not only the document title.
const kbName = ref('')

type Mode = 'loading' | 'file' | 'web' | 'none'
type Status = 'idle' | 'locating' | 'found' | 'page' | 'block' | 'ambiguous' | 'stale' | 'missing' | 'partial'

type LoadedExtraChunk = {
  content: string
  locators: SourceLocator[]
}

const mode = ref<Mode>('loading')
const toolbarSlot = ref<HTMLElement | null>(null)
const status = ref<Status>('idle')
const locatedPage = ref(0)
const locate = ref<SourceLocateRequest | null>(null)
const locators = ref<SourceLocator[]>([])
const extraChunks = ref<LoadedExtraChunk[]>([])
const isMultiChunkTarget = ref(false)
const primaryLoadFailed = ref(false)
const chunkContent = ref('')
const chunkType = ref('')
const sourceHash = ref('')
const edited = ref(false)
const imageDigest = ref<string>()
const imageContext = ref<SourceLocateRequest['imageContext']>()
let locateToken = 0
const meta = reactive({
  fileName: '',
  fileType: '',
  knowledgeBaseId: '',
  knowledgeSource: '',
  knowledgeType: '',
  title: '',
})
let loadVersion = 0
/** The knowledge whose file the preview currently shows. */
let shownKnowledgeId = ''

const displayName = computed(() => meta.fileName || props.target.fileName || props.target.title || '')
const displayTitle = computed(() => props.target.title || meta.title || displayName.value)
// The preview endpoint streams manual metadata.content as Markdown, even
// though these entries have file_type="manual" and no physical file path.
const isManual = computed(() => meta.knowledgeSource === 'manual' ||
  (meta.knowledgeType || meta.fileType).toLowerCase() === 'manual')

const documentHref = computed(() => {
  if (!props.target.knowledgeBaseId) return ''
  return router.resolve({
    path: `/platform/knowledge-bases/${props.target.knowledgeBaseId}`,
    query: { knowledge_id: props.target.knowledgeId },
  }).href
})

const statusText = computed(() => {
  switch (status.value) {
    case 'locating':
      return t('chat.referenceSourceLocating')
    case 'found':
      return t('chat.referenceSourceExact')
    case 'partial':
      return t('chat.referenceSourcePartial')
    case 'block':
      return t('chat.referenceSourceBlock')
    case 'ambiguous':
      return t('chat.referenceSourceAmbiguous')
    case 'stale':
      return t('chat.referenceSourceStale')
    case 'page':
      return t('chat.referenceSourceFoundPage', { page: locatedPage.value })
    case 'missing':
      return t('chat.referenceSourceNotFound')
    default:
      return ''
  }
})

const webQuote = computed(() => {
  const quote = locators.value.find((l) => l.quote)?.quote || chunkContent.value || props.target.content || ''
  return quote.replace(/\s+/g, ' ').trim().slice(0, 280)
})

// The question's keywords, highlighted in the web quote (issue #1004).
// File sources keep the existing passage-locating highlight instead.
const highlightedWebQuote = computed(() =>
  highlightText(webQuote.value, normalizeHighlightQuery(props.query)),
)

function isWebUrl(value: string) {
  return /^https?:\/\//i.test(value || '')
}

async function loadMeta(version: number) {
  meta.fileName = props.target.fileName || ''
  meta.fileType = ''
  meta.knowledgeBaseId = props.target.knowledgeBaseId || ''
  meta.knowledgeSource = props.target.knowledgeSource || ''
  meta.knowledgeType = ''
  meta.title = props.target.title || ''
  sourceHash.value = ''
  kbName.value = ''
  // Non-blocking: the shared keyed cache dedupes concurrent lookups and the
  // same endpoint already serves the KB page this panel's "open document"
  // button links to, so the user's read access is established either way.
  if (props.target.knowledgeBaseId) {
    chatResources
      .fetchKnowledgeBaseById(props.target.knowledgeBaseId)
      .then(kb => { if (version === loadVersion) kbName.value = kb?.name || '' })
      .catch(() => {})
  }
  try {
    const res: any = await getKnowledgeDetails(props.target.knowledgeId)
    if (version !== loadVersion) return
    const data = res?.data || {}
    sourceHash.value = data.file_hash || ''
    meta.fileName = meta.fileName || data.file_name || ''
    meta.fileType = data.file_type || ''
    meta.knowledgeBaseId = meta.knowledgeBaseId || data.knowledge_base_id || ''
    meta.knowledgeSource = meta.knowledgeSource || data.source || ''
    meta.knowledgeType = data.type || ''
    meta.title = meta.title || data.title || ''
  } catch {
    // Without details the file name from the reference decides below.
  }
}

async function fetchExtraChunk(id: string): Promise<LoadedExtraChunk | null> {
  try {
    const res: any = await getChunkByIdOnly(id)
    const current = res?.data
    if (!current || current.knowledge_id !== props.target.knowledgeId) return null
    if (current.chunk_type === 'summary') return null
    const parsed = parseSourceLocators(current.source_locators)
    if ((current.content_revision || 0) > 0 && !parsed.length) return null
    return {
      locators: parsed,
      content: String(current.content || ''),
    }
  } catch {
    return null
  }
}

async function loadChunk(version: number) {
  locators.value = parseSourceLocators(props.target.locators)
  extraChunks.value = []
  isMultiChunkTarget.value = false
  primaryLoadFailed.value = false
  chunkContent.value = props.target.content || ''
  edited.value = false
  imageContext.value = undefined
  imageDigest.value = undefined
  chunkType.value = props.target.chunkType || ''
  // Document-only cards have no passage to look up or highlight.
  if (!props.target.chunkId) return

  const primaryId = props.target.chunkId
  const extraIds = Array.from(
    new Set((props.target.chunkIds || []).map((id) => String(id || '').trim()).filter((id) => id && id !== primaryId)),
  )
  isMultiChunkTarget.value = extraIds.length > 0
  const extraPromise = extraIds.length ? Promise.all(extraIds.map(fetchExtraChunk)) : null

  let loadedCurrent = false
  // Old conversations and agent tool results carry no locators; the chunk
  // itself has them (and its own, unexpanded text for matching).
  try {
    const res: any = await getChunkByIdOnly(primaryId)
    if (version !== loadVersion) return
    // The current chunk overrides snapshots embedded in historical answers.
    // In particular, an edit must invalidate even previously cached locators.
    const current = res?.data
    if (!current || current.knowledge_id !== props.target.knowledgeId) {
      edited.value = true
      locators.value = []
      chunkContent.value = ''
    } else {
      loadedCurrent = true
      locators.value = parseSourceLocators(current.source_locators)
      edited.value = (current.content_revision || 0) > 0 && !locators.value.length
      chunkContent.value = String(current.content || '')
      chunkType.value = String(current.chunk_type || '')
      const chunk = res?.data
      if (!edited.value && chunk?.chunk_type?.startsWith('image_')) {
        let info = chunk.image_info
        try { if (typeof info === 'string') info = JSON.parse(info) } catch { info = [] }
        if (Array.isArray(info) && info.length === 1) {
          const digest = info[0].sha256
          if (typeof digest === 'string' && /^[a-f0-9]{64}$/.test(digest)) imageDigest.value = digest
          else {
            const request = buildProtectedFileRequest(
              info[0].url || '',
              resolveProtectedFileAccess({
                mode: 'knowledgeBase',
                kbId: props.target.knowledgeBaseId || current.knowledge_base_id || meta.knowledgeBaseId || '',
              }),
            )
            if (request) {
              try {
                const response = await fetch(request.url, { headers: request.headers, credentials: 'include' })
                if (response.ok) {
                  const hash = await sourceImageDigest(await response.arrayBuffer())
                  if (version !== loadVersion) return
                  imageDigest.value = hash
                }
              } catch { /* Existing structural locators may still locate the image. */ }
            }
          }
        }
      }
      // Legacy expanded contexts were cited under a child ID. Only recover a
      // verbatim quotation in its verified parent, never search the whole file
      // for a merely similar answer or silently select a neighbouring chunk.
      if (!edited.value && chunk?.chunk_type === 'text' && chunk.parent_chunk_id &&
          !quotedSourceExcerpt(chunkContent.value, props.target.anchorText || '')) {
        const parent: any = await getChunkByIdOnly(chunk.parent_chunk_id)
        if (version !== loadVersion) return
        const p = parent?.data
        if (p?.knowledge_id === props.target.knowledgeId && p.chunk_type === 'parent_text' && !p.content_revision &&
            quotedSourceExcerpt(p.content || '', props.target.anchorText || '')) {
          const parentLocators = parseSourceLocators(p.source_locators)
          if (parentLocators.length && parentLocators.every(l => l.mapping === 'exact' && l.source_hash)) {
            chunkContent.value = p.content
            locators.value = parentLocators
          }
        }
      }
      if (!edited.value && chunk?.chunk_type?.startsWith('image_') && chunk.parent_chunk_id) {
        const parent: any = await getChunkByIdOnly(chunk.parent_chunk_id)
        if (version !== loadVersion) return
        if (parent?.data?.knowledge_id === props.target.knowledgeId && !parent.data.content_revision) {
          let info = chunk.image_info
          try { if (typeof info === 'string') info = JSON.parse(info) } catch { info = [] }
          const urls = Array.isArray(info) ? info.flatMap(i => [i.url, i.original_url].filter(Boolean)) : []
          imageContext.value = sourceImageContext(parent.data.content || '', urls)
        }
      }
    }
  } catch {
    if (version !== loadVersion) return
    if (!loadedCurrent) {
      primaryLoadFailed.value = true
      chunkContent.value = props.target.content || ''
    }
  }

  if (!extraPromise) return
  const extraResults = await extraPromise
  if (version !== loadVersion) return
  extraChunks.value = extraResults.filter((chunk): chunk is LoadedExtraChunk => chunk !== null)
}

function resolveMode(): Mode {
  const type = (meta.knowledgeType || meta.fileType || '').toLowerCase()
  if (type === 'faq' || props.target.chunkType === 'faq') return 'none'
  if (isManual.value) return 'file'
  if (meta.fileName && isKnownPreviewableFile(meta.fileName, meta.fileType)) return 'file'
  if (isWebUrl(meta.knowledgeSource)) return 'web'
  return 'none'
}

function buildLocate(): SourceLocateRequest {
  const anchor = props.target.anchorText || ''
  const hasHashMismatch = (loc: SourceLocator) =>
    Boolean(loc.source_hash && sourceHash.value && loc.source_hash !== sourceHash.value)
  const primaryHashMismatch = locators.value.some(hasHashMismatch)

  if (!isMultiChunkTarget.value) {
    const unavailable = edited.value || primaryHashMismatch
    const selected = selectLocatorsForSentence(locators.value, anchor)
    const quotes = chunkContent.value ? selectQuoteForSentence(chunkContent.value, anchor) : []
    const scope = sourceQuoteText(chunkContent.value || props.target.content || '')
    return {
      locators: unavailable ? [] : selected,
      quotes: unavailable ? [] : quotes,
      token: ++locateToken,
      sentence: anchor,
      sourceMarkdown: unavailable ? undefined : chunkContent.value,
      imageDigest: unavailable ? undefined : imageDigest.value,
      imageContext: unavailable ? undefined : imageContext.value,
      scope: unavailable ? '' : scope,
      unavailable,
    }
  }

  const primaryValid = !edited.value && !primaryLoadFailed.value && chunkType.value !== 'summary' && !primaryHashMismatch
  const validExtras = extraChunks.value.filter((chunk) => !chunk.locators.some(hasHashMismatch))
  const validChunks: LoadedExtraChunk[] = [
    ...(primaryValid ? [{ content: chunkContent.value, locators: locators.value }] : []),
    ...validExtras,
  ]
  if (!validChunks.length) {
    return {
      locators: [],
      quotes: [],
      token: ++locateToken,
      sentence: anchor,
      sourceMarkdown: undefined,
      scope: '',
      unavailable: true,
    }
  }

  const allLocators = mergeSourceLocators(...validChunks.map((chunk) => chunk.locators))
  const selected = selectLocatorsForSentence(allLocators, anchor)
  const markdowns = Array.from(new Set(validChunks.map((chunk) => chunk.content).filter((text) => text.trim().length > 0)))
  const firstMarkdown = markdowns[0] ?? ''
  const quotes = firstMarkdown ? selectQuoteForSentence(firstMarkdown, anchor) : []
  const scope = sourceQuoteText(firstMarkdown)
  return {
    locators: selected,
    quotes,
    token: ++locateToken,
    sentence: anchor,
    sourceMarkdown: markdowns.length ? firstMarkdown : undefined,
    ...(markdowns.length > 1 ? { sourceMarkdowns: markdowns } : {}),
    imageDigest: primaryValid ? imageDigest.value : undefined,
    imageContext: primaryValid ? imageContext.value : undefined,
    scope,
    unavailable: false,
  }
}

async function load() {
  const version = ++loadVersion
  status.value = 'idle'
  locatedPage.value = 0
  locate.value = null
  // Another citation in the open file: keep the preview mounted and only
  // move the highlight, instead of downloading and rendering the file again.
  const sameFile = mode.value === 'file' && shownKnowledgeId === props.target.knowledgeId
  if (!sameFile) mode.value = 'loading'
  await Promise.all([sameFile ? Promise.resolve() : loadMeta(version), loadChunk(version)])
  if (version !== loadVersion) return
  shownKnowledgeId = props.target.knowledgeId
  const next = resolveMode()
  mode.value = next
  if (next === 'none') {
    emit('unavailable')
    return
  }
  // A summary speaks for the whole document: open it without hunting for a passage.
  if (next === 'file' && props.target.chunkId && (chunkType.value !== 'summary' || extraChunks.value.length > 0)) {
    locate.value = buildLocate()
    status.value = locate.value.unavailable ? 'stale' : 'locating'
  }
}

function relocate() {
  if (!locate.value) return
  status.value = 'locating'
  locate.value = { ...locate.value, token: ++locateToken }
}

function onLocated(result: { found: boolean; precise: boolean; page?: number; granularity?: string; reason?: string }) {
  if (locate.value?.unavailable) { status.value = 'stale'; return }
  locatedPage.value = result.page || locatorPages(locate.value?.locators || [])[0] || 0
  if (result.reason === 'ambiguous') status.value = 'ambiguous'
  else if (result.reason === 'partial' && result.found) status.value = 'partial'
  else if (result.reason) status.value = 'missing'
  else if (!result.found) status.value = 'missing'
  else if (result.granularity === 'block') status.value = 'block'
  else if (!result.precise && locatedPage.value) status.value = 'page'
  else status.value = 'found'
}

function openWebSource() {
  const url = textFragmentUrl(meta.knowledgeSource, webQuote.value.slice(0, 120))
  window.open(url, '_blank', 'noopener,noreferrer')
}

watch(
  () => [
    props.target.chunkId,
    props.target.chunkIds?.join('\0') || '',
    props.target.knowledgeId,
    props.target.anchorText,
  ],
  () => void load(),
  { immediate: true },
)
</script>

<style scoped lang="less">
.reference-source {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
}

.reference-source__meta {
  display: flex;
  align-items: center;
  gap: var(--app-space-2);
  padding: 8px 12px;
  border-bottom: 1px solid var(--td-component-stroke);
  flex-shrink: 0;
}

.reference-source__meta-main {
  flex: 1;
  min-width: 0;
}

.reference-source__title {
  margin: 0;
  font-size: var(--app-text-base);
  font-weight: 500;
  line-height: 20px;
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.reference-source__kb {
  display: flex;
  align-items: center;
  gap: 4px;
  margin: 2px 0 0;
  font-size: var(--app-text-sm);
  line-height: 1.4;
  color: var(--td-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;

  .t-icon {
    flex-shrink: 0;
    color: var(--td-text-color-placeholder);
  }
}

.reference-source__status {
  margin: 2px 0 0;
  font-size: var(--app-text-sm);
  line-height: 1.4;
  color: var(--td-text-color-placeholder);

  &.is-missing {
    color: var(--td-warning-color);
  }
}

.reference-source__toolbar {
  display: flex;
  align-items: center;
}

.reference-source__open {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: var(--app-radius-md);
  color: var(--td-text-color-placeholder);

  &:hover {
    color: var(--td-text-color-primary);
    background: var(--td-bg-color-container-hover);
  }
}

.reference-source__placeholder {
  display: flex;
  justify-content: center;
  padding: 32px 0;
}

.reference-source__preview {
  flex: 1;
  min-height: 0;
}

.reference-source__web {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 12px;
  padding: 16px 12px;
}

.reference-source__quote {
  margin: 0;
  padding: 10px 12px;
  border-left: 2px solid var(--app-source-highlight-border);
  background: var(--app-source-highlight-soft-bg);
  font-size: var(--app-text-md);
  line-height: 1.6;
  color: var(--td-text-color-primary);
  white-space: pre-wrap;
  word-break: break-word;

  :deep(.search-highlight) {
    background: rgba(255, 213, 0, 0.35);
    color: inherit;
    padding: 0 1px;
    border-radius: var(--app-radius-xs);
    font-weight: 500;
  }
}

.reference-source__url {
  margin: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
  word-break: break-all;
}
</style>
