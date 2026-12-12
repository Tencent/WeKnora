<template>
  <t-dialog :close-on-esc-keydown="true" visible width="min(650px, 95vw)" :header="t('batchTitle')" :footer="false"
    :close-on-overlay-click="false" :close-btn="!saving" @close="close">
    <div class="acl-batch">
      <p v-if="loading" role="status">{{ t('loading') }} · {{ rows.length }} / {{ targets.length }}</p>
      <template v-else>
        <p role="status">{{ step === 'edit' ? t('selectedDocs', { count: local.length, total: rows.length }) : t('summary', totals) }}</p>
        <p v-if="step === 'edit' && totals.failed" class="error">{{ t('readErrors', { count: totals.failed }) }}</p>
        <div class="batch-body">
          <template v-if="step === 'edit' && local.length">
            <t-radio-group v-model="action" variant="default-filled">
              <t-radio-button v-for="op in operations" :key="op" :value="op">{{ t('op_' + op) }}</t-radio-button>
            </t-radio-group>
            <p class="hint">{{ t('hint_' + action) }}</p>
            <template v-if="action === 'remove'">
              <p v-if="!grants.length">{{ t('noGrants') }}</p>
              <t-checkbox v-for="entry in grants" :key="subjectKey(entry)" :model-value="isChosen(entry)"
                @change="toggle(entry)">{{ label(entry) }}</t-checkbox>
            </template>
            <ACLSubjectSelector v-else-if="action !== 'inherit'" :tenant-id="tenantId" :document-id="local[0]?.id" :kb-id="kbId"
              :user-id="userId" :subjects="chosen" :heading="action === 'add' ? 'adding' : 'subjects'"
              @labels="remember" @update:subjects="chosen = $event" />
          </template>
          <div v-if="step !== 'edit' || !local.length" class="changes">
            <div v-for="row in plans" :key="row.id" class="change">
              <div class="line">
                <strong>{{ row.title }}</strong>
                <span v-if="row.error" class="error">{{ t(row.error) }}</span>
                <span v-else-if="row.saved" class="success">{{ t('done') }}</span>
                <span v-else-if="row.skip" class="hint">{{ t(row.skip) }}</span>
                <span v-else>{{ t('pendingChange') }}</span>
              </div>
              <template v-if="row.update && row.state && !row.error">
                <p class="hint">{{ describe(row.state) }} → {{ describe(row.update) }}</p>
                <p v-if="row.added.length">{{ t('addedList') }} · {{ row.added.map(label).join('、') }}</p>
                <p v-if="row.removed.length">{{ t(row.update.mode === 'inherit' ? 'clearList' : 'removedList') }} · {{ row.removed.map(label).join('、') }}</p>
              </template>
            </div>
          </div>
        </div>
        <div v-if="step === 'preview' && warnings.length" class="risks">
          <p v-for="key in warnings" :key="key">{{ t(key) }}</p>
          <t-checkbox v-model="confirmed" :disabled="saving">{{ t('confirmRisks') }}</t-checkbox>
        </div>
        <p v-if="step === 'preview' && !pending.length" class="hint">{{ t('nothingToSave') }}</p>
        <p v-if="step === 'result' && totals.failed" class="error" role="alert">{{ t('retryHint') }}</p>
        <div v-if="discard" class="actions" role="alert">
          <span>{{ t('unsaved') }}</span>
          <t-button theme="danger" variant="outline" @click="emit('close')">{{ t('discard') }}</t-button>
          <t-button @click="discard = false">{{ t('continueEditing') }}</t-button>
        </div>
        <div v-else class="actions">
          <t-button variant="outline" :disabled="saving" @click="close">{{ t(step === 'result' ? 'close' : 'cancel') }}</t-button>
          <t-button v-if="step === 'preview'" variant="outline" :disabled="saving" @click="step = 'edit'">{{ t('back') }}</t-button>
          <t-button v-if="totals.failed && !saving" variant="outline" @click="retry">{{ t('retry', { count: totals.failed }) }}</t-button>
          <t-button v-if="step === 'edit' && local.length" :disabled="!ready" @click="preview">{{ t('preview') }}</t-button>
          <t-button v-if="step === 'preview' && pending.length" :loading="saving"
            :disabled="!!warnings.length && !confirmed" @click="save">{{ t('apply', { count: pending.length }) }}</t-button>
        </div>
      </template>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ACLSubjectSelector from './ACLSubjectSelector.vue'
import { aclMessages } from './locales'
import { getDocumentACL, listDocumentSubjects, updateDocumentACL } from './documentAclApi'
import { buildUpdate, planChange, subjectKey, type ACLState, type ACLSubject, type ACLUpdate, type BatchAction, type BatchTarget } from './model'

const props = defineProps<{ targets: BatchTarget[]; tenantId: number; kbId: string; userId: string }>()
const emit = defineEmits<{ close: []; refresh: [] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
interface Row extends BatchTarget { state?: ACLState; error?: string; saved?: boolean; frozen?: ReturnType<typeof planChange> }
const rows = ref<Row[]>([])
const operations = ['add', 'remove', 'replace', 'inherit'] as const
const step = ref<'edit' | 'preview' | 'result'>('edit')
const action = ref<BatchAction>('add')
const chosen = ref<ACLSubject[]>([])
const labels = ref(new Map<string, string>())
const loading = ref(false)
const saving = ref(false)
const confirmed = ref(false)
const discard = ref(false)
let disposed = false
onBeforeUnmount(() => { disposed = true })

const local = computed(() => rows.value.filter(row => row.state && !row.error && !row.skip && !row.frozen && !row.saved))
const ready = computed(() => action.value === 'inherit' || chosen.value.length > 0)
const grants = computed(() => [...new Map(local.value.flatMap(row => row.state!.subjects).map(s => [subjectKey(s), s])).values()])
const plans = computed(() => rows.value.map(row => {
  const change = row.frozen ?? (row.state ? planChange(row.state, action.value, chosen.value) : undefined)
  return { ...row, skip: row.skip || change?.skip, update: change?.update, added: change?.added ?? [], removed: change?.removed ?? [] }
}))
const pending = computed(() => plans.value.filter(row => row.update && !row.saved && !row.error))
const totals = computed(() => ({
  count: rows.value.length, done: rows.value.filter(r => r.saved).length, failed: rows.value.filter(r => r.error).length,
  changes: pending.value.length, skipped: plans.value.filter(r => !r.saved && !r.error && r.skip && r.skip !== 'selectFirst').length,
}))
const warnings = computed(() => {
  const risks = new Set<string>()
  for (const { update, removed } of pending.value) {
    if (!update) continue
    if (update.mode === 'inherit') risks.add('riskRestore')
    else if (!update.subjects.length) risks.add('riskEmpty')
    else if (!update.subjects.some(s => s.type === 'user' && s.id === props.userId)) risks.add('riskSelf')
    if (action.value === 'replace' && removed.length) risks.add('riskReplace')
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
function isChosen(s: ACLSubject) { return chosen.value.some(item => subjectKey(item) === subjectKey(s)) }
function toggle(s: ACLSubject) {
  chosen.value = isChosen(s) ? chosen.value.filter(item => subjectKey(item) !== subjectKey(s)) : [...chosen.value, s]
}
watch(action, async op => {
  chosen.value = []
  discard.value = false
  const first = local.value[0]
  if (op === 'add' || !first) return
  // Include expired or inactive grants even when no display name is available.
  const unresolved = grants.value.filter(s => !(s.type === 'user' && s.id === props.userId) && !labels.value.has(subjectKey(s)))
  for (const kind of new Set(unresolved.map(s => s.type))) {
    if (disposed || action.value !== op) return
    try {
      const page = await listDocumentSubjects(first.id, kind, 1, '', props.kbId)
      remember(new Map(page.subjects.map(s => [subjectKey(s), s.label])))
    } catch { /* Fall back to the exact typed ID. */ }
  }
})
watch(chosen, () => { discard.value = false })
function preview() {
  if (!ready.value) return
  confirmed.value = false
  step.value = 'preview'
}
function close() {
  if (saving.value) return
  if (step.value !== 'result' && (chosen.value.length || step.value === 'preview')) discard.value = true
  else emit('close')
}
function failure(e: unknown, fallback: string) {
  const status = (e as {status?: number})?.status
  return status === 403 ? 'forbidden' : status === 404 ? 'gone' : status === 409 ? 'conflict' : fallback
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
  } catch (e) { row.error = failure(e, 'loadFailed') }
}
async function load() {
  loading.value = true
  for (const target of props.targets) {
    if (disposed) return
    const row: Row = { ...target }
    await read(row)
    rows.value.push(row)
  }
  if (local.value.length && local.value.every(r => r.state?.mode === 'inherit')) action.value = 'replace'
  loading.value = false
}
async function retry() {
  if (saving.value || loading.value) return
  const wasResult = step.value === 'result'
  loading.value = true
  confirmed.value = false
  for (const row of rows.value.filter(row => row.error)) {
    if (disposed) return
    await read(row)
  }
  loading.value = false
  if (wasResult) step.value = 'preview'
}
async function save() {
  if (step.value !== 'preview' || saving.value || loading.value || (warnings.value.length && !confirmed.value)) return
  saving.value = true
  // Freeze skipped and successful outcomes so retrying with a different
  // selection cannot silently bring them back into the work list.
  for (const row of local.value) {
    const change = planChange(row.state!, action.value, chosen.value)
    if (change.skip) row.frozen = change
  }
  const work = pending.value
  for (const plan of work) {
    if (disposed) return
    const row = rows.value.find(r => r.id === plan.id)!
    const update = plan.update!
    try {
      const result = await updateDocumentACL(row.id, update, props.kbId)
      if (result.mode !== update.mode || !Number.isSafeInteger(result.version) || result.version <= update.expected_version) throw new Error('invalid response')
      row.frozen = { update, added: plan.added, removed: plan.removed }
      row.saved = true
    } catch (e) { row.error = failure(e, 'saveFailed') }
  }
  if (disposed) return
  saving.value = false
  step.value = 'result'
  if (work.length) emit('refresh')
}
void load()
</script>

<style scoped>
.acl-batch, .batch-body, .risks { display: grid; gap: 12px; grid-template-columns: minmax(0, 1fr); }
.acl-batch { max-height: 74vh; overflow: auto; }
.batch-body { overflow: auto; max-height: 48vh; }
.acl-batch p { margin: 0; }
.acl-batch :deep(.t-radio-group) { display: flex; flex-wrap: wrap; }
.acl-batch :deep(.t-checkbox__label) { white-space: normal; overflow-wrap: anywhere; }
.hint { color: var(--td-text-color-secondary); }
.error { color: var(--td-error-color); }
.success { color: var(--td-success-color); }
.risks { padding: 12px; gap: 6px; background: var(--td-warning-color-1); border-radius: var(--td-radius-default); }
.change { padding: 10px 0; border-top: 1px solid var(--td-component-border); overflow-wrap: anywhere; }
.line, .actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.line { justify-content: space-between; }
.actions { justify-content: flex-end; }
</style>
