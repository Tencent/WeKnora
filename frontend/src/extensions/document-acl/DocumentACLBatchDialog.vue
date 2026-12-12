<template>
  <t-dialog class="acl-editor-dialog" placement="center" :close-on-esc-keydown="true" :visible="mounted"
    width="min(480px, 94vw)" :close-on-overlay-click="false" :close-btn="!saving" @close="close">
    <template #header>
      <div class="acl-header">
        <span class="acl-heading"><t-icon name="lock-on" size="16px" />{{ t('batchTitle') }}</span>
        <span class="acl-subtitle">{{ t(failedOnly ? 'failedDocs' : 'selectedDocs', { count: rows.length }) }}</span>
      </div>
    </template>
    <div class="acl-batch">
      <span v-if="loading" role="status">{{ t('loading') }} · {{ loaded }} / {{ rows.length }}</span>
      <template v-else-if="!failedOnly && editable.length">
        <label class="acl-field-label">{{ t('action') }}</label>
        <t-select v-model="action" :aria-label="t('action')" :disabled="saving" :options="operations" />
        <span class="hint">{{ t('hint_' + action) }}</span>
        <span v-if="action === 'remove' && !grants.length">{{ t('noGrants') }}</span>
        <ACLSubjectSelector v-else-if="action !== 'inherit'" :key="action" :tenant-id="tenantId"
          :document-id="editable[0]?.id" :kb-id="kbId" :user-id="userId" :disabled="saving"
          :choices="action === 'remove' ? grants : undefined" :names="labels"
          :subjects="chosen" @labels="remember" @update:subjects="chosen = $event" />
        <div class="line">
          <span role="status">{{ t('impact', { changes: pending.length, skipped: skippedCount }) }}</span>
          <t-button variant="text" size="small" :aria-expanded="details" @click="details = !details">
            {{ t(details ? 'collapse' : 'details') }}<t-icon :name="details ? 'chevron-up' : 'chevron-down'" />
          </t-button>
        </div>
      </template>
      <span v-if="!loading && errors.length" role="alert" class="error">{{ t(failedOnly ? 'retryHint' : 'readErrors', { count: errors.length }) }}</span>
      <div v-if="!loading && (details || failedOnly || !editable.length)" class="changes">
        <div v-for="row in plans" :key="row.id" class="change">
          <div class="line">
            <strong>{{ row.title }}</strong>
            <span v-if="row.error" class="error">{{ t(row.error) }}</span>
            <span v-else-if="row.skip" class="hint">{{ t(row.skip) }}</span>
            <span v-else-if="row.update">{{ describe(row.state!) }} → {{ describe(row.update) }}</span>
          </div>
          <p v-if="row.added.length">{{ t('addedList') }} · {{ row.added.map(label).join('、') }}</p>
          <p v-if="row.removed.length">{{ t('removedList') }} · {{ row.removed.map(label).join('、') }}</p>
        </div>
      </div>
    </div>
    <template #footer>
      <div class="acl-footer">
        <t-button variant="outline" theme="default" :disabled="saving" @click="close">{{ t(failedOnly ? 'close' : 'cancel') }}</t-button>
        <t-button v-if="!loading && errors.length" :variant="failedOnly ? 'base' : 'text'" :disabled="saving" @click="retry">{{ t('retry', { count: errors.length }) }}</t-button>
        <t-button v-if="!failedOnly && !loading && editable.length" :loading="saving" :disabled="!pending.length" @click="save()">{{ t('apply') }}</t-button>
      </div>
    </template>
  </t-dialog>
  <ACLRiskConfirm :visible="confirming" :warnings="warnings" @cancel="confirming = false" @confirm="save(true)" />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ACLRiskConfirm from './ACLRiskConfirm.vue'
import ACLSubjectSelector from './ACLSubjectSelector.vue'
import { aclMessages } from './locales'
import { getDocumentACL, listDocumentSubjects, updateDocumentACL } from './documentAclApi'
import { accessWarning, aclErrorKey, buildUpdate, initialSubjects, planChange, subjectKey, type ACLState, type ACLSubject, type ACLUpdate, type BatchAction, type BatchTarget } from './model'

const props = defineProps<{ targets: BatchTarget[]; tenantId: number; kbId: string; userId: string }>()
const emit = defineEmits<{ close: []; refresh: []; saved: [count: number] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
interface Row extends BatchTarget { state?: ACLState; error?: string }
const rows = ref<Row[]>(props.targets.map(target => ({ ...target })))
const operations = computed(() => ['add', 'remove', 'replace', 'inherit'].map(value => ({ value, label: t('op_' + value) })))
const action = ref<BatchAction>('add')
const chosen = ref<ACLSubject[]>([])
const labels = ref(new Map<string, string>())
const loading = ref(true)
const loaded = ref(0)
const saving = ref(false)
const confirming = ref(false)
const details = ref(false)
const failedOnly = ref(false)
const mounted = ref(false)
let disposed = false
onBeforeUnmount(() => { disposed = true })
onMounted(() => { mounted.value = true })

const errors = computed(() => rows.value.filter(row => row.error))
const editable = computed(() => rows.value.filter(row => row.state && !row.error && !row.skip))
const grants = computed(() => [...new Map(editable.value.flatMap(row => row.state!.subjects).map(s => [subjectKey(s), s])).values()])
const plans = computed(() => rows.value.map(row => {
  const change = row.state && !row.error ? planChange(row.state, action.value, chosen.value) : undefined
  return { ...row, skip: row.skip || change?.skip, update: change?.update, added: change?.added ?? [], removed: change?.removed ?? [] }
}))
const pending = computed(() => plans.value.filter(row => row.update))
const skippedCount = computed(() => plans.value.filter(row => row.skip && row.skip !== 'selectFirst').length)
const warnings = computed(() => {
  const risks = new Set<string>()
  if (action.value === 'replace') risks.add('riskReplace')
  for (const { state, update } of pending.value) {
    if (!update) continue
    const warning = accessWarning(update.mode, update.subjects, props.userId, state)
    if (warning) risks.add(warning)
  }
  return [...risks]
})
function describe(state: ACLState | ACLUpdate) {
  return state.mode === 'inherit' ? t('inheritShort') : t('count', { count: state.subjects.length })
}
function remember(names: Map<string, string>) { names.forEach((value, key) => labels.value.set(key, value)) }
function label(s: ACLSubject) {
  if (s.type === 'user' && s.id === props.userId) return t('me')
  const kinds = { user:'subjectUser', api_key:'subjectAPIKey', mcp_endpoint:'subjectMCP', external_user:'subjectExternalUser', external_group:'subjectExternalGroup', external_org:'subjectExternalOrg' }
  return [t(kinds[s.type]), s.identity_namespace, labels.value.get(subjectKey(s)) || s.id].filter(Boolean).join(' · ')
}
watch(action, op => {
  chosen.value = op === 'replace' && editable.value.every(row => row.state?.mode === 'inherit') ? initialSubjects(props.userId) : []
})
watch([action, chosen], () => { confirming.value = false }, { flush: 'sync' })
watch([action, loading], async ([op, busy], _, onCleanup) => {
  const first = editable.value[0]
  if (busy || op === 'add' || !first) return
  let stale = false
  onCleanup(() => { stale = true })
  const unresolved = grants.value.filter(s => !(s.type === 'user' && s.id === props.userId) && !labels.value.has(subjectKey(s)))
  for (const kind of new Set(unresolved.map(s => s.type))) {
    if (stale) break
    try {
      const page = await listDocumentSubjects(first.id, kind, 1, '', props.kbId)
      if (!stale) remember(new Map(page.subjects.map(s => [subjectKey(s), s.label])))
    } catch { /* Keep exact IDs for unresolved and inactive grants. */ }
  }
})
function close() {
  if (!saving.value && !confirming.value) emit('close')
}
async function read(row: Row) {
  if (row.skip) return
  row.state = undefined
  row.error = undefined
  try {
    const state = await getDocumentACL(row.id, props.kbId)
    if (state.mode === 'external') { row.skip = 'externalHint'; return }
    if (!Array.isArray(state.subjects) || (state.mode === 'inherit' && state.subjects.length)) throw new Error('invalid ACL')
    buildUpdate(state, state.mode, state.subjects)
    row.state = state
  } catch (e) { row.error = aclErrorKey(e, 'loadFailed') }
}
async function load(retrying = false) {
  loading.value = true
  loaded.value = 0
  for (const row of rows.value) {
    if (disposed) return
    if (!retrying || row.error) await read(row)
    loaded.value++
  }
  if (!retrying && editable.value.length && editable.value.every(r => r.state?.mode === 'inherit')) action.value = 'replace'
  loading.value = false
}
async function retry() {
  if (saving.value || loading.value) return
  failedOnly.value = false
  details.value = true
  await load(true)
}
async function save(approved = false) {
  if (saving.value || loading.value || !pending.value.length || approved !== confirming.value) return
  if (warnings.value.length && !approved) {
    confirming.value = true
    return
  }
  confirming.value = false
  saving.value = true
  const byID = new Map(rows.value.map(row => [row.id, row]))
  const work = pending.value
  let saved = 0
  for (const plan of work) {
    if (disposed) return
    const update = plan.update!
    try {
      const result = await updateDocumentACL(plan.id, update, props.kbId)
      if (result.mode !== update.mode || !Number.isSafeInteger(result.version) || result.version <= update.expected_version) throw new Error('invalid response')
      saved++
    } catch (e) { byID.get(plan.id)!.error = aclErrorKey(e, 'saveFailed') }
  }
  if (disposed) return
  saving.value = false
  if (saved) emit('refresh')
  if (!errors.value.length) {
    emit('saved', saved)
    emit('close')
    return
  }
  // Retain only failures. A retry must not modify a skipped or successful row.
  rows.value = errors.value
  failedOnly.value = true
}
void load()
</script>

<style src="./acl-editor-dialog.css"></style>
<style scoped>
.acl-batch { display: grid; gap: 10px; grid-template-columns: minmax(0, 1fr); }
.acl-batch p { margin: 3px 0 0; font-size: var(--app-text-sm); }
.hint { color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
.error { color: var(--td-error-color); }
.change { padding: 10px 0; border-top: 1px solid var(--td-component-stroke); overflow-wrap: anywhere; }
.line { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; justify-content: space-between; }
</style>
