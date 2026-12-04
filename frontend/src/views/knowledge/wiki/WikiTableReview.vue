<template>
  <section v-if="eligible" class="wiki-table-review" :aria-busy="busy">
    <t-button size="small" variant="outline" :disabled="busy" :loading="busy" @click="loadReview()">
      {{ t('wikiTableReview.open') }}
    </t-button>
    <p class="review-note">{{ t('wikiTableReview.boundary') }}</p>
    <p v-if="failed" role="alert">{{ t('wikiTableReview.failed') }}</p>
    <template v-if="data">
      <p v-if="data.status !== 'metadata_only'" role="status">
        {{ t(data.status === 'source_unverified' ? 'wikiTableReview.sourceUnverified' : 'wikiTableReview.unavailable') }}
      </p>
      <template v-else>
        <p>{{ t('wikiTableReview.total', { count: data.total }) }}</p>
        <p v-if="data.unassociated" role="status">{{ t('wikiTableReview.unassociated') }}</p>
        <ul class="review-entries">
          <li v-for="(entry, index) in data.entries" :key="index">
            <p>{{ entryLabel(entry.status) }}</p>
            <template v-if="entry.reference">
              <p class="review-slug">{{ entry.reference.protected_slug }}</p>
              <p>{{ t('wikiTableReview.protectedVersion', { version: entry.reference.protected_version }) }}</p>
              <p>{{ entry.reference.generation_input_version === 0
                ? t('wikiTableReview.absentInput')
                : t('wikiTableReview.inputVersion', { version: entry.reference.generation_input_version }) }}</p>
            </template>
          </li>
        </ul>
        <p v-if="!data.entries.length">{{ t('wikiTableReview.unavailable') }}</p>
        <t-button v-if="data.next_cursor" size="small" variant="text" :disabled="busy" @click="loadNext()">
          {{ t('wikiTableReview.next') }}
        </t-button>
      </template>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getStrictWikiTableReview, type WikiStrictTableReviewEntry, type WikiStrictTableReviewView } from '@/api/wiki'

const props = defineProps<{
  knowledgeBaseId: string
  canEdit: boolean
  blockedReason?: string
  reviewId?: string
  checkedAt?: string
}>()
const { t } = useI18n()
type VisibleEntry = Pick<WikiStrictTableReviewEntry, 'status'> & {
  reference?: { protected_slug: string; protected_version: number; generation_input_version: number }
}
type VisibleView = Omit<WikiStrictTableReviewView, 'entries'> & { entries: VisibleEntry[] }
const data = shallowRef<VisibleView | null>(null)
const busy = ref(false)
const failed = ref(false)
const eligible = computed(() => props.canEdit && !!props.knowledgeBaseId &&
  props.blockedReason === 'strict_table_review_required' && !!props.reviewId && !!props.checkedAt)
let epoch = 0
let requestNumber = 0
let disposed = false
const seenCursors = new Set<string>()

function invalidate() {
  epoch++
  requestNumber++
  data.value = null
  busy.value = false
  failed.value = false
  seenCursors.clear()
}
watch(() => [props.knowledgeBaseId, props.canEdit, props.blockedReason, props.reviewId, props.checkedAt],
  invalidate, { flush: 'sync' })
onBeforeUnmount(() => { disposed = true; invalidate() })

function record(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? value as Record<string, unknown> : undefined
}
function integer(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0
}
const entryStates = new Set(['unavailable', 'source_changed_or_unverified', 'retained_protected_page_unverified',
  'retained_protected_page_unchanged', 'retained_protected_page_changed'])

// Copy only fields rendered by this metadata-only panel. Never retain arbitrary
// checkpoint/private-source fields from a response, including malformed denials.
function visibleView(response: unknown, reviewId: string, checkedAt: string): VisibleView {
  const envelope = record(response)
  const raw = record(envelope?.data)
  if (envelope?.success !== true || !raw || raw.review_id !== reviewId || raw.checked_at !== checkedAt ||
      !['metadata_only', 'unavailable', 'source_unverified'].includes(String(raw.status)) ||
      !integer(raw.total) || typeof raw.unassociated !== 'boolean' || !Array.isArray(raw.entries) ||
      raw.entries.length > 32 || raw.total < raw.entries.length ||
      (raw.group_id !== undefined && (typeof raw.group_id !== 'string' || raw.group_id.length > 128)) ||
      (raw.next_cursor !== undefined && (typeof raw.next_cursor !== 'string' || raw.next_cursor.length > 4096))) {
    throw new Error('invalid_review_metadata')
  }
  const entries: VisibleEntry[] = []
  if (raw.status === 'metadata_only') {
    for (const value of raw.entries) {
      const entry = record(value)
      if (!entry || typeof entry.status !== 'string' || !entryStates.has(entry.status)) throw new Error('invalid_review_entry')
      const status = entry.status as WikiStrictTableReviewEntry['status']
      if (status === 'unavailable' || status === 'source_changed_or_unverified') {
        entries.push({ status })
        continue
      }
      const reference = record(entry.reference)
      if (!reference) { entries.push({ status: 'unavailable' }); continue }
      if (typeof reference.protected_slug !== 'string' || !reference.protected_slug ||
          reference.protected_slug.length > 2048 || !integer(reference.protected_version) ||
          !integer(reference.generation_input_version)) throw new Error('invalid_review_reference')
      entries.push({ status, reference: {
        protected_slug: reference.protected_slug,
        protected_version: reference.protected_version,
        generation_input_version: reference.generation_input_version,
      } })
    }
  }
  return { review_id: reviewId, checked_at: checkedAt,
    status: raw.status as WikiStrictTableReviewView['status'], total: raw.total,
    unassociated: raw.unassociated, entries,
    group_id: raw.status === 'metadata_only' ? raw.group_id as string | undefined : undefined,
    next_cursor: raw.status === 'metadata_only' ? raw.next_cursor as string | undefined : undefined }
}

async function loadReview(cursor = '') {
  if (disposed || !eligible.value || busy.value) return
  const capturedEpoch = epoch
  const capturedRequest = ++requestNumber
  const snapshot = { kb: props.knowledgeBaseId, review: props.reviewId!, checked: props.checkedAt! }
  const expectedGroup = cursor ? data.value?.group_id : undefined
  const current = () => !disposed && eligible.value && epoch === capturedEpoch && requestNumber === capturedRequest
  // Clear old private metadata even while loading another page or a refresh.
  data.value = null
  failed.value = false
  busy.value = true
  if (!cursor) seenCursors.clear()
  try {
    const response = await getStrictWikiTableReview(snapshot.kb, snapshot.checked, snapshot.review, cursor)
    if (!current()) return
    const view = visibleView(response, snapshot.review, snapshot.checked)
    if ((cursor && expectedGroup !== view.group_id) ||
        (view.next_cursor && (view.next_cursor === cursor || seenCursors.has(view.next_cursor)))) {
      throw new Error('review_cursor_changed')
    }
    if (cursor) seenCursors.add(cursor)
    data.value = view
  } catch {
    if (!current()) return
    data.value = null
    failed.value = true
    seenCursors.clear()
  } finally {
    if (current()) busy.value = false
  }
}
function loadNext() {
  const cursor = data.value?.next_cursor
  if (cursor) return loadReview(cursor)
}
function entryLabel(status: WikiStrictTableReviewEntry['status']) {
  const keys: Record<WikiStrictTableReviewEntry['status'], string> = {
    unavailable: 'unavailable', source_changed_or_unverified: 'sourceUnverified',
    retained_protected_page_unverified: 'pageUnverified',
    retained_protected_page_unchanged: 'pageUnchanged', retained_protected_page_changed: 'pageChanged',
  }
  return t('wikiTableReview.' + keys[status])
}
</script>

<style scoped>
.wiki-table-review { padding: 8px 12px; font-size: 12px; }
.review-note { color: var(--td-text-color-secondary); }
.review-entries { padding-inline-start: 18px; }
.review-entries li { border-bottom: 1px solid var(--td-component-border); padding-block: 6px; }
.review-entries p { margin: 4px 0; }
.review-slug { overflow-wrap: anywhere; }
</style>
