<template>
  <div class="artifact-mention-browser">
    <div class="artifact-search">
      <button type="button" :aria-label="$t('mentionDetail.back')" @click="$emit('back')">←</button>
      <input ref="searchInput" v-model="keyword" :placeholder="$t('artifactLibrary.searchPlaceholder')"
        @keydown.down.prevent="moveActive(1)" @keydown.up.prevent="moveActive(-1)"
        @keydown.enter.prevent="confirmActive" @keydown.esc.prevent="$emit('back')" />
    </div>
    <p class="artifact-hint">{{ $t('chat.artifactAttachmentHint') }}</p>
    <div v-if="error" role="alert">{{ error }} <button type="button" @click="load(false)">{{ $t('common.retry') }}</button></div>
    <div v-else ref="listRef" class="artifact-items">
      <button v-for="(item, index) in items" :key="`${item.session_id}:${item.message_id}:${item.index}`"
        type="button" class="artifact-item" :class="{ active: active === index }"
        @mouseenter="active = index" @click="$emit('select', item)">
        <span class="artifact-name">{{ item.file_name }}</span>
        <span class="artifact-session">{{ item.session_title }}</span>
      </button>
      <p v-if="!items.length && !loading">{{ $t('artifactLibrary.noMatches.title') }}</p>
      <t-loading v-if="loading" size="small" />
      <button v-else-if="items.length < total" type="button" @click="load(true)">{{ $t('common.loadMore') }}</button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch, onMounted, onUnmounted, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { listArtifactLibrary, type ArtifactLibraryItem } from '@/api/artifacts'

const props = defineProps<{ initialQuery?: string }>()
const emit = defineEmits<{ select: [item: ArtifactLibraryItem]; back: [] }>()
const { t } = useI18n()
const keyword = ref(props.initialQuery || '')
const items = ref<ArtifactLibraryItem[]>([])
const total = ref(0)
const loading = ref(false)
const error = ref('')
const active = ref(0)
const searchInput = ref<HTMLInputElement>()
const listRef = ref<HTMLElement>()
let page = 0
let sequence = 0
let timer: ReturnType<typeof setTimeout> | undefined

async function load(append: boolean) {
  if (append && loading.value) return
  const request = ++sequence
  const nextPage = append ? page + 1 : 1
  loading.value = true
  error.value = ''
  if (!append) { items.value = []; total.value = 0; active.value = 0 }
  try {
    const response = await listArtifactLibrary({ keyword: keyword.value, page: nextPage, pageSize: 20 })
    if (request !== sequence) return
    items.value = append ? [...items.value, ...response.data] : response.data
    total.value = response.total
    page = nextPage
  } catch {
    if (request === sequence) error.value = t('artifactLibrary.loadFailed')
  } finally {
    if (request === sequence) loading.value = false
  }
}

function moveActive(delta: number) {
  active.value = Math.max(0, Math.min(items.value.length - 1, active.value + delta))
  void nextTick(() => listRef.value?.querySelectorAll<HTMLElement>('.artifact-item')[active.value]?.scrollIntoView({ block: 'nearest' }))
}
function confirmActive() { if (items.value[active.value]) emit('select', items.value[active.value]) }
watch(keyword, () => {
  sequence++
  items.value = []
  total.value = 0
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => { void load(false) }, 200)
})
onMounted(() => { searchInput.value?.focus(); void load(false) })
onUnmounted(() => { sequence++; if (timer) clearTimeout(timer) })
defineExpose({ moveActive, confirmActive })
</script>

<style scoped>
.artifact-mention-browser { display: flex; flex-direction: column; min-height: 0; }
.artifact-search { display: flex; gap: 6px; padding: 6px; }
.artifact-search input { min-width: 0; flex: 1; border: 0; background: transparent; color: inherit; outline: none; }
.artifact-search button { border: 0; background: transparent; color: inherit; cursor: pointer; }
.artifact-hint { margin: 4px 8px 8px; font-size: var(--app-text-xs); color: var(--td-text-color-placeholder); }
.artifact-items { overflow-y: auto; min-height: 0; max-height: 260px; }
.artifact-item { display: flex; flex-direction: column; width: 100%; padding: 8px; border: 0; border-radius: 4px; background: transparent; color: inherit; text-align: left; cursor: pointer; }
.artifact-item:hover, .artifact-item.active { background: var(--td-bg-color-container-hover); }
.artifact-name { max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.artifact-session { font-size: var(--app-text-xs); color: var(--td-text-color-placeholder); }
</style>
