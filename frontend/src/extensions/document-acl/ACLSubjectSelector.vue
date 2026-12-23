<template>
  <div class="acl-subject-selector">
    <template v-if="readonly">
      <span v-for="item in subjects" :key="subjectKey(item)" class="acl-readonly">{{ typeName(item.type) }} · {{ label(item) }}</span>
    </template>
    <template v-else>
      <div v-if="kind !== 'user'" class="acl-kinds">
        <t-button size="small" variant="text" theme="default" :disabled="disabled" @click="kind = 'user'">
          <template #icon><t-icon name="chevron-left" /></template>{{ t('subjectUser') }}
        </t-button>
        <t-select v-model="kind" :options="otherOptions" :disabled="disabled" :aria-label="t('subjectType')" />
      </div>
      <t-input v-model="query" clearable :disabled="disabled" :placeholder="placeholder" :aria-label="placeholder">
        <template #prefix-icon><t-icon name="search" size="16px" /></template>
      </t-input>
      <div :key="kind + query" class="acl-options" role="group" :aria-label="typeName(kind)">
        <t-checkbox v-for="entry in options" :key="subjectKey(entry)" class="acl-option"
          :checked="selected.has(subjectKey(entry))" :disabled="disabled" :aria-label="label(entry)" @change="toggle(entry)">
          <span class="acl-option-label" :title="entry.id">{{ label(entry) }}</span>
        </t-checkbox>
        <div v-if="failed" class="acl-status" role="alert">
          {{ t('directoryFailed') }}
          <t-button size="small" variant="text" @click="load(false)">{{ t('reload') }}</t-button>
        </div>
        <span v-else-if="loading" class="acl-status" role="status">{{ t('loadingMembers') }}</span>
        <t-button v-else-if="hasMore" variant="text" size="small" @click="load(false)">{{ t('more') }}</t-button>
        <span v-else-if="!options.length" class="acl-status">{{ t(kind === 'user' ? 'noMembers' : 'noSubjects') }}</span>
      </div>
      <button v-if="documentId && kind === 'user' && otherOptions.length" type="button" class="acl-advanced"
        :disabled="disabled" @click="kind = otherOptions[0]!.value">
        {{ t('other') }}<span v-if="otherCount" class="acl-badge">{{ otherCount }}</span>
        <t-icon name="chevron-right" size="16px" />
      </button>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { listMembers } from '@/api/tenant/members'
import { subjectKey, type ACLSubject } from './model'
import { aclMessages } from './locales'
import { listDocumentSubjects, type DocumentSubjectKind } from './documentAclApi'

const props = defineProps<{
  kbId?: string
  tenantId: number
  userId?: string
  documentId?: string
  subjects: ACLSubject[]
  disabled?: boolean
  readonly?: boolean
  // Removal is limited to existing grants, including inactive identities.
  choices?: ACLSubject[]
  names?: Map<string, string>
}>()
const emit = defineEmits<{ labels: [labels: Map<string, string>]; 'update:subjects': [subjects: ACLSubject[]] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
const query = ref('')
const kind = ref<DocumentSubjectKind>('user')
const kindOptions = computed<Array<{ value: DocumentSubjectKind; label: string }>>(() => [
  { label: t('subjectUser'), value: 'user' },
  { label: t('subjectAPIKey'), value: 'api_key' },
  { label: t('subjectMCP'), value: 'mcp_endpoint' },
  { label: t('subjectExternalUser'), value: 'external_user' },
  { label: t('subjectExternalGroup'), value: 'external_group' },
  { label: t('subjectExternalOrg'), value: 'external_org' },
])
const typeName = (type: DocumentSubjectKind) => kindOptions.value.find(option => option.value === type)?.label ?? type
const placeholder = computed(() => t(kind.value === 'user' ? 'search' : 'searchSubjects'))
const otherCount = computed(() => props.subjects.filter(item => item.type !== 'user').length)
const otherOptions = computed(() => kindOptions.value
  .filter(o => o.value !== 'user' && (!props.choices || props.choices.some(s => s.type === o.value)))
  .map(o => {
    const count = props.subjects.filter(s => s.type === o.value).length
    return { ...o, label: count ? o.label + ' (' + count + ')' : o.label }
  }))
type Candidate = ACLSubject & { label: string }
const members = ref<Candidate[]>([])
const loading = ref(false)
const failed = ref(false)
const labels = ref(new Map<string, string>())
watch([() => props.kbId, () => props.documentId, () => props.tenantId], () => labels.value.clear())
const page = ref(1)
const hasMore = ref(false)
let generation = 0
let timer: ReturnType<typeof setTimeout> | undefined
const selected = computed(() => new Set(props.subjects.map(subjectKey)))
function label(item: ACLSubject) {
  const key = subjectKey(item)
  const name = labels.value.get(key) || props.names?.get(key)
  if (item.type === 'user' && item.id === props.userId) return name ? t('self', { name }) : t('me')
  return [item.identity_namespace, name || item.id].filter(Boolean).join(' · ')
}

// Keep the initial order stable as checkboxes change. Include selected grants
// from unloaded pages, without adding them to unrelated search results.
const options = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (props.choices) return props.choices.filter(item => item.type === kind.value && label(item).toLowerCase().includes(q))
  const result = new Map<string, ACLSubject>()
  const loaded = new Set(members.value.map(subjectKey))
  if (!q) {
    for (const item of props.subjects) {
      if (item.type === kind.value && !loaded.has(subjectKey(item))) result.set(subjectKey(item), item)
    }
  }
  for (const item of members.value) result.set(subjectKey(item), item)
  return [...result.values()]
})
function toggle(item: ACLSubject) {
  if (props.disabled || props.readonly) return
  const key = subjectKey(item)
  if (selected.value.has(key)) {
    emit('update:subjects', props.subjects.filter(s => subjectKey(s) !== key))
    return
  }
  const subject: ACLSubject = { type: item.type, id: item.id }
  if (item.identity_namespace) subject.identity_namespace = item.identity_namespace
  emit('update:subjects', [...props.subjects, subject])
}
async function load(reset: boolean) {
  if ((!props.documentId && !props.tenantId) || props.readonly || props.choices || (!reset && loading.value)) return
  const current = ++generation
  failed.value = false
  loading.value = true
  try {
    let next: Candidate[]
    let more: boolean
    const q = query.value.trim()
    if (props.documentId) {
      const response = await listDocumentSubjects(props.documentId, kind.value, page.value, q, props.kbId)
      if (current !== generation) return
      next = response.subjects.filter(subject => subject.type === kind.value)
      more = response.has_more
    } else {
      const response = await listMembers(props.tenantId, { page: page.value, page_size: 30, q })
      if (current !== generation) return
      if (!response.success || !response.data) throw new Error('member lookup failed')
      next = response.data.members
        .filter(member => member.status === 'active')
        .map(member => ({ type: 'user', id: member.user_id, label: member.username || member.email }))
      more = page.value * 30 < response.data.total
    }
    const unique = new Map(members.value.map(member => [subjectKey(member), member]))
    for (const member of next) {
      const key = subjectKey(member)
      unique.set(key, member)
      if (member.label) labels.value.set(key, member.label)
    }
    emit('labels', new Map(labels.value))
    members.value = [...unique.values()]
    hasMore.value = more
    page.value++
  } catch { if (current === generation) failed.value = true }
  finally { if (current === generation) loading.value = false }
}
watch(kind, () => { query.value = '' }, { flush: 'sync' })
watch(() => [props.kbId, props.documentId, props.tenantId, props.readonly, !!props.choices, kind.value, query.value] as const, () => {
  generation++
  if (timer) clearTimeout(timer)
  failed.value = false
  page.value = 1
  members.value = []
  hasMore.value = false
  loading.value = !props.readonly && !props.choices && !!(props.documentId || props.tenantId)
  if (loading.value) timer = setTimeout(() => void load(true), query.value ? 200 : 0)
}, { immediate: true })
onBeforeUnmount(() => { generation++; if (timer) clearTimeout(timer) })
</script>

<style scoped>
.acl-subject-selector { display: grid; grid-template-columns: minmax(0, 1fr); gap: 8px; }
.acl-kinds { display: flex; align-items: center; gap: 8px; }
.acl-kinds :deep(.t-select__wrap) { min-width: 0; flex: 1; }
.acl-options { overflow-y: auto; max-height: min(32vh, 224px); }
.acl-option.t-checkbox {
  display: flex;
  align-items: center;
  min-height: 36px;
  width: 100%;
  padding: 6px 8px;
  margin: 0;
  box-sizing: border-box;
  border-radius: var(--app-radius-xs);
}
.acl-option:hover, .acl-advanced:hover { background: var(--td-bg-color-container-hover); }
.acl-option :deep(.t-checkbox__label) { min-width: 0; white-space: normal; }
.acl-option-label, .acl-readonly { overflow-wrap: anywhere; }
.acl-status { display: block; padding: 8px; color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
.acl-advanced {
  display: flex;
  align-items: center;
  gap: 6px;
  border: none;
  border-radius: var(--app-radius-xs);
  color: var(--td-text-color-secondary);
  font: inherit;
  font-size: var(--app-text-sm);
  background: transparent;
  padding: 6px 8px;
  cursor: pointer;
}
.acl-advanced :deep(.t-icon) { margin-inline-start: auto; }
.acl-badge { background: var(--td-bg-color-secondarycontainer); border-radius: var(--td-radius-round); padding: 0 6px; }
</style>
