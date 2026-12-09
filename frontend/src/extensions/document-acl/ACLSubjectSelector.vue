<template>
  <div class="acl-subject-selector">
    <div v-for="subject in subjects" :key="subjectKey(subject)" class="acl-subject-row">
      <span>{{ subjectLabel(subject) }}</span>
      <t-button v-if="!disabled" variant="text" size="small" :aria-label="`${t('remove')} ${subjectLabel(subject)}`" @click="remove(subject)">{{ t('remove') }}</t-button>
    </div>
    <p v-if="subjects.length === 0" class="acl-subject-hint">{{ t('empty') }}</p>
    <template v-if="!disabled">
      <t-select v-if="documentId" v-model="kind" :options="kindOptions" :aria-label="t('subjectType')" />
      <t-input v-model="query" clearable :placeholder="t(documentId ? 'searchSubjects' : 'search')" :aria-label="t(documentId ? 'searchSubjects' : 'search')" />
      <div v-for="member in candidates" :key="subjectKey(member)" class="acl-subject-row">
        <span>{{ candidateLabel(member) }}</span>
        <t-button variant="text" size="small" :aria-label="`${t('add')} ${candidateLabel(member)}`" @click="add(member)">{{ t('add') }}</t-button>
      </div>
      <p v-if="!loading && !hasMore && !candidates.length" class="acl-subject-hint">{{ t(documentId ? 'noSubjects' : 'noMembers') }}</p>
      <t-button v-if="hasMore" variant="text" size="small" :loading="loading" @click="load(false)">{{ t('more') }}</t-button>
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

const props = defineProps<{ tenantId: number; documentId?: string; subjects: ACLSubject[]; disabled?: boolean }>()
const emit = defineEmits<{ 'update:subjects': [subjects: ACLSubject[]]; 'load-error': [] }>()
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
const page = ref(1)
const hasMore = ref(false)
let generation = 0
let timer: ReturnType<typeof setTimeout> | undefined
const selected = computed(() => new Set(props.subjects.map(subjectKey)))
const candidates = computed(() => members.value.filter(member => !selected.value.has(subjectKey(member))))
function subjectLabel(subject: ACLSubject): string {
  const member = members.value.find(candidate => subjectKey(candidate) === subjectKey(subject))
  const label = kindOptions.value.find(option => option.value === subject.type)?.label ?? subject.type
  if (member?.label && subject.type === 'user') return member.label
  return [label, subject.identity_namespace, member?.label || subject.id].filter(Boolean).join(' · ')
}
function remove(subject: ACLSubject) { emit('update:subjects', props.subjects.filter(s => subjectKey(s) !== subjectKey(subject))) }
function candidateLabel(member: Candidate): string {
  return [member.identity_namespace, member.label || member.id].filter(Boolean).join(' · ')
}
function add(member: Candidate) {
  const subject: ACLSubject = { type: member.type, id: member.id }
  if (member.identity_namespace) subject.identity_namespace = member.identity_namespace
  emit('update:subjects', [...props.subjects, subject])
}
async function load(reset: boolean) {
  if ((!props.documentId && !props.tenantId) || props.disabled || (!reset && loading.value)) return
  const current = ++generation
  loading.value = true
  try {
    let next: Candidate[]
    let more: boolean
    const q = query.value.trim()
    if (props.documentId) {
      const response = await listDocumentSubjects(props.documentId, kind.value, page.value, q)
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
    for (const member of next) unique.set(subjectKey(member), member)
    members.value = [...unique.values()]
    hasMore.value = more
    page.value++
  } catch { if (current === generation) emit('load-error') }
  finally { if (current === generation) loading.value = false }
}
watch(() => [props.documentId, props.tenantId, props.disabled, kind.value, query.value] as const, () => {
  generation++
  if (timer) clearTimeout(timer)
  page.value = 1
  members.value = []
  hasMore.value = false
  loading.value = !props.disabled && !!(props.documentId || props.tenantId)
  if (loading.value) timer = setTimeout(() => void load(true), 200)
}, { immediate: true })
onBeforeUnmount(() => { generation++; if (timer) clearTimeout(timer) })
</script>

<style scoped>
.acl-subject-selector { display: grid; gap: 8px; }
.acl-subject-row { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.acl-subject-hint { color: var(--td-text-color-secondary); margin: 0; }
</style>
