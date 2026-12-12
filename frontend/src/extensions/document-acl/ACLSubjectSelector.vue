<template>
  <div class="acl-subject-selector">
    <div class="acl-subject-row">
      <strong>{{ t(heading || 'subjects') }} · {{ subjects.length }}</strong>
      <t-button v-if="!disabled && userId && !selected.has(subjectKey({type:'user', id:userId}))"
        theme="primary" variant="text" size="small" @click="add({ type:'user', id:userId, label:t('me') })">{{ t('addSelf') }}</t-button>
    </div>
    <div v-if="subjects.length" class="acl-selected">
      <div v-for="subject in subjects" :key="subjectKey(subject)" class="acl-subject-row">
        <span :title="subject.id">{{ subjectLabel(subject) }}</span>
        <t-button v-if="!disabled" variant="text" size="small" :aria-label="`${t('remove')} ${subjectLabel(subject)}`" @click="remove(subject)">{{ t('remove') }}</t-button>
      </div>
    </div>
    <p v-else class="acl-subject-hint">{{ t('empty') }}</p>
    <template v-if="!disabled">
      <div class="acl-search" :class="{ 'with-kind': documentId }">
        <t-select v-if="documentId" v-model="kind" :options="kindOptions" :aria-label="t('subjectType')" />
        <t-input v-model="query" clearable :placeholder="t(documentId ? 'searchSubjects' : 'search')" :aria-label="t(documentId ? 'searchSubjects' : 'search')" />
      </div>
      <div class="acl-options">
        <div v-for="member in candidates" :key="subjectKey(member)" class="acl-subject-row">
          <span :title="member.id">{{ candidateLabel(member) }}</span>
          <t-button theme="primary" variant="text" size="small" :aria-label="`${t('add')} ${candidateLabel(member)}`" @click="add(member)">{{ t('add') }}</t-button>
        </div>
        <p v-if="failed" role="alert">{{ t('directoryFailed') }}
          <t-button size="small" variant="text" @click="load(false)">{{ t('reload') }}</t-button>
        </p>
        <p v-else-if="loading" class="acl-subject-hint" role="status">{{ t('loadingMembers') }}</p>
        <t-button v-else-if="hasMore" variant="text" size="small" @click="load(false)">{{ t('more') }}</t-button>
        <p v-else-if="!candidates.length" class="acl-subject-hint">{{ t(documentId ? 'noSubjects' : 'noMembers') }}</p>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { listMembers } from '@/api/tenant/members'
import type { ACLSubject } from './model'
import { subjectKey } from './model'
import { aclMessages } from './locales'
import { listDocumentSubjects, type DocumentSubjectKind } from './documentAclApi'

const props = defineProps<{ kbId?: string; heading?: string; tenantId: number; userId?: string; documentId?: string; subjects: ACLSubject[]; disabled?: boolean }>()
const emit = defineEmits<{ labels: [labels: Map<string, string>]; 'update:subjects': [subjects: ACLSubject[]] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
const query = ref('')
const kind = ref<DocumentSubjectKind>('user')
const kindOptions = computed(() => [
  { label: t('subjectUser'), value: 'user' },
  { label: t('subjectAPIKey'), value: 'api_key' },
  { label: t('subjectMCP'), value: 'mcp_endpoint' },
  { label: t('subjectExternalUser'), value: 'external_user' },
  { label: t('subjectExternalGroup'), value: 'external_group' },
  { label: t('subjectExternalOrg'), value: 'external_org' },
])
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
const candidates = computed(() => members.value.filter(member => !selected.value.has(subjectKey(member))))
function subjectLabel(subject: ACLSubject): string {
  if (subject.type === 'user' && subject.id === props.userId) return t('me')
  const name = labels.value.get(subjectKey(subject))
  const label = kindOptions.value.find(option => option.value === subject.type)?.label ?? subject.type
  if (name && subject.type === 'user') return name
  return [label, subject.identity_namespace, name || subject.id].filter(Boolean).join(' · ')
}
function remove(subject: ACLSubject) { emit('update:subjects', props.subjects.filter(s => subjectKey(s) !== subjectKey(subject))) }
function candidateLabel(member: Candidate): string {
  return [member.identity_namespace, member.label || member.id].filter(Boolean).join(' · ')
}
function add(member: Candidate) {
  if (props.disabled || selected.value.has(subjectKey(member))) return
  const subject: ACLSubject = { type: member.type, id: member.id }
  if (member.identity_namespace) subject.identity_namespace = member.identity_namespace
  emit('update:subjects', [...props.subjects, subject])
}
async function load(reset: boolean) {
  if ((!props.documentId && !props.tenantId) || props.disabled || (!reset && loading.value)) return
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
watch(() => [props.kbId, props.documentId, props.tenantId, props.disabled, kind.value, query.value] as const, () => {
  generation++
  if (timer) clearTimeout(timer)
  failed.value = false
  page.value = 1
  members.value = []
  hasMore.value = false
  loading.value = !props.disabled && !!(props.documentId || props.tenantId)
  if (loading.value) timer = setTimeout(() => void load(true), 200)
}, { immediate: true })
onBeforeUnmount(() => { generation++; if (timer) clearTimeout(timer) })
</script>

<style scoped>
.acl-subject-selector { display: grid; grid-template-columns: minmax(0, 1fr); gap: 8px; }
.acl-selected, .acl-options { overflow-y: auto; max-height: min(22vh, 200px); }
.acl-selected { background: var(--td-bg-color-secondarycontainer); padding: 4px 8px; border-radius: var(--td-radius-default); }
.acl-search { display: grid; gap: 8px; }
.with-kind { grid-template-columns: minmax(112px, 34%) minmax(0, 1fr); }
.acl-subject-row span { overflow-wrap: anywhere; }
.acl-subject-row :deep(.t-button) { flex: none; }
.acl-subject-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; min-height: 32px; }
.acl-subject-hint { color: var(--td-text-color-secondary); margin: 0; }
</style>
