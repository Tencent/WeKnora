<template>
  <t-button v-if="tenantId" variant="text" theme="default" class="acl-directory" @click="showDirectory">
    <template #icon><t-icon name="lock-on" /></template>{{ t('directory') }}
  </t-button>
  <t-dialog :close-on-esc-keydown="true" v-if="directory" :visible="directory" width="min(560px, 94vw)" :header="t('directory')" :footer="false" @close="closeDirectory">
    <div v-focus-directory tabindex="-1" class="acl-directory-content" @keydown.esc.capture.stop.prevent="closeDirectory">
      <p class="acl-hint">{{ t('directoryHint') }}</p>
      <div v-if="rows.length" class="acl-tools">
        <t-input v-model="search" clearable :placeholder="t('filterLoaded')" :aria-label="t('filterLoaded')" />
        <t-button :disabled="!checked.length" @click="openDirectoryBatch">{{ t('batchTitle') }} ({{ checked.length }})</t-button>
      </div>
      <div class="acl-rows">
        <div v-for="row in filtered" :key="row.id" class="acl-row">
          <t-checkbox :model-value="checked.includes(row.id)" :aria-label="titles.get(row.id) || row.id"
            @change="toggle(row.id)" />
          <div class="acl-name">
            <strong>{{ titles.get(row.id) || row.id }}</strong>
            <p class="acl-hint">{{ t('count', { count: row.grant_count }) }} · {{ new Date(row.updated_at).toLocaleString() }}</p>
          </div>
          <t-button variant="text" theme="primary" @click="edit(row.id, titles.get(row.id) || row.id, tenantId)">{{ t('settings') }}</t-button>
        </div>
        <p v-if="search && !filtered.length">{{ t('noMatches') }}</p>
        <p v-if="loading" role="status">{{ t('loading') }}</p>
        <p v-else-if="failed" role="alert">{{ t('loadFailed') }}
          <t-button variant="text" @click="load">{{ t('reload') }}</t-button>
        </p>
        <p v-else-if="!rows.length">{{ t('noRestricted') }}</p>
        <t-button v-else-if="more" variant="text" @click="load">{{ t('more') }}</t-button>
      </div>
    </div>
  </t-dialog>
  <DocumentACLBatchDialog v-if="batch" :targets="batch.items" :tenant-id="batch.tenant" :kb-id="kbId"
    :user-id="auth.user?.id || ''" @close="finishBatch"
    @saved="count => MessagePlugin.success(t('batchSaved', { count }))" @refresh="batch.saved = true; emit('saved')" />
  <DocumentACLDialog :kb-id="kbId" v-if="target" :visible="true" :user-id="auth.user?.id || ''" :tenant-id="target.tenant"
    :document-id="target.id" :document-title="target.title" @update:visible="target = null" @saved="saved" />
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { useAuthStore } from '@/stores/auth'
import { useUploadTasksStore } from '@/stores/uploadTasks'
import { getUploadOptions, listRestricted, type RestrictedReference } from './documentAclApi'
import { aclMessages } from './locales'
import DocumentACLDialog from './DocumentACLDialog.vue'
import DocumentACLBatchDialog from './DocumentACLBatchDialog.vue'
import type { ACLListStatus, BatchTarget } from './model'

interface Item {
  id: string
  document_acl?: ACLListStatus
  original_file_name?: string
  file_name?: string
}

const props = defineProps<{ kbId: string; items: Item[] }>()
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
const auth = useAuthStore()
const uploads = useUploadTasksStore()
const tenantId = ref(0)
const directory = ref(false)
// When the batch dialog unmounts, put keyboard focus back inside the directory.
const vFocusDirectory = { mounted(el: HTMLElement) { el.focus({ preventScroll: true }) } }
const rows = ref<RestrictedReference[]>([])
const batch = ref<{items: BatchTarget[]; tenant: number; fromDirectory: boolean; saved: boolean} | null>(null)
const checked = ref<string[]>([])
const search = ref('')
const filtered = computed(() => rows.value.filter(row =>
  [titles.value.get(row.id), row.id].some(name => name?.toLowerCase().includes(search.value.trim().toLowerCase()))))
const loading = ref(false)
const failed = ref(false)
const more = ref(false)
const target = ref<{ id: string; title: string; tenant: number } | null>(null)
let page = 1
let generation = 0

// Titles come only from the current visible list or this user's upload queue.
const titles = computed(() => {
  const names = new Map<string, string>()
  for (const item of uploads.items) {
    if (item.knowledgeId && uploads.batchById.get(item.batchId)?.kbId === props.kbId) names.set(item.knowledgeId, item.name)
  }
  for (const item of props.items) names.set(item.id, item.original_file_name || item.file_name || item.id)
  return names
})

function closeDirectory() {
  generation++
  directory.value = false
  rows.value = []
  checked.value = []
  search.value = ''
}
function showDirectory() {
  page = 1
  directory.value = true
  void load()
}
async function load() {
  const current = ++generation
  loading.value = true
  failed.value = false
  try {
    const result = await listRestricted(props.kbId, page)
    if (current !== generation) return
    const merged = new Map(rows.value.map(row => [row.id, row]))
    for (const row of result.items) merged.set(row.id, row)
    rows.value = [...merged.values()]
    more.value = result.has_more
    page++
  } catch {
    if (current === generation) failed.value = true
  } finally {
    if (current === generation) loading.value = false
  }
}
function edit(id: string, title: string, tenant: number) {
  closeDirectory()
  target.value = { id, title, tenant }
}
function open(item: Item) {
  if (item.document_acl?.can_manage) edit(item.id, item.original_file_name || item.file_name || item.id, item.document_acl.tenant_id)
}
function saved() {
  MessagePlugin.success(t('saved'))
  emit('saved')
}
function toggle(id: string) {
  checked.value = checked.value.includes(id) ? checked.value.filter(key => key !== id) : [...checked.value, id]
}
function openDirectoryBatch() {
  const items = checked.value.map(id => ({ id, title: titles.value.get(id) || id }))
  directory.value = false
  batch.value = { items, tenant: tenantId.value, fromDirectory: true, saved: false }
}
function finishBatch() {
  const last = batch.value
  batch.value = null
  if (last?.fromDirectory) {
    if (last.saved) { closeDirectory(); showDirectory() }
    else directory.value = true
  }
}
function canBatch(ids: Set<string>) {
  return props.items.some(row => ids.has(row.id) && row.document_acl?.can_manage && row.document_acl.mode !== 'external')
}
function openBatch(ids: Set<string>) {
  const states = new Map(props.items.map(row => [row.id, row.document_acl]))
  const tenant = props.items.find(row => ids.has(row.id) && row.document_acl?.can_manage && row.document_acl.mode !== 'external')?.document_acl?.tenant_id
  if (!tenant) return
  const items = [...ids].map((id): BatchTarget => {
    const acl = states.get(id)
    const skip = acl?.mode === 'external' ? 'externalHint' : acl?.can_manage && acl.tenant_id === tenant ? undefined : 'forbidden'
    return { id, title: titles.value.get(id) || id, skip }
  })
  batch.value = { items, tenant, fromDirectory: false, saved: false }
}
defineExpose({ open, canBatch, openBatch, batchLabel: computed(() => t('batchAction')) })

watch([() => props.kbId, () => auth.user?.id, () => auth.effectiveTenantId], async ([kb], _, onCleanup) => {
  let stale = false
  onCleanup(() => { stale = true })
  closeDirectory()
  batch.value = null
  target.value = null
  tenantId.value = 0
  if (!kb) return
  try {
    const options = await getUploadOptions(kb)
    if (!stale && options.can_restrict) tenantId.value = options.tenant_id
  } catch { /* Management is optional. Visible rows retain their own server-provided controls. */ }
}, { immediate: true, flush: 'sync' })
</script>

<style scoped>
.acl-directory-content { outline: none; }
.acl-directory { flex: none; }
.acl-hint { color: var(--td-text-color-secondary); font-size: var(--app-text-sm); margin: 4px 0; }
.acl-tools { display: flex; gap: 12px; margin: 12px 0; }
.acl-tools :deep(.t-button) { flex: none; }
.acl-tools :deep(.t-input__wrap) { min-width: 0; }
.acl-name { flex: 1; min-width: 0; }
.acl-rows { max-height: 55vh; overflow: auto; }
.acl-row { display: flex; gap: 12px; align-items: center; justify-content: space-between; padding: 12px 0; overflow-wrap: anywhere; }
.acl-row + .acl-row { border-top: 1px solid var(--td-component-border); }
.acl-row :deep(.t-button) { flex: none; }
</style>
