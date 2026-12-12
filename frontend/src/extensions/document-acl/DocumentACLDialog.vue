<template>
  <t-dialog :close-on-esc-keydown="true" width="min(540px, 94vw)" :visible="visible" :header="t('title')" :footer="false" :close-on-overlay-click="false" destroy-on-close @close="close">
    <div class="acl-dialog">
      <strong class="acl-document">{{ documentTitle }}</strong>
      <div class="acl-body">
        <p v-if="loading">{{ t('loading') }}</p>
        <template v-else-if="state">
          <p class="acl-hint">{{ t('current') }} · <DocumentACLStatus :state="state" /></p>
          <template v-if="state.mode === 'external'">
            <p>{{ t('externalHint') }}</p>
            <ACLSubjectSelector :tenant-id="tenantId" :subjects="subjects" disabled />
          </template>
          <template v-else>
            <t-radio-group v-model="mode" :disabled="saving">
              <t-radio value="inherit">{{ t('inherit') }}</t-radio>
              <t-radio value="restricted">{{ t('restricted') }}</t-radio>
            </t-radio-group>
            <p class="acl-hint">{{ mode === 'inherit' ? t('inheritHint') : t('restrictedHint') }}</p>
            <template v-if="mode === 'restricted'">
              <ACLSubjectSelector :tenant-id="tenantId" :user-id="userId" :document-id="documentId" :kb-id="kbId"
                :subjects="subjects" :disabled="saving" @update:subjects="subjects = $event" />
            </template>
          </template>
        </template>
      </div>
      <p class="acl-hint" v-if="changed && mode === 'restricted'">{{ t('delta', { added: delta.added.length, removed: delta.removed.length }) }}</p>
      <div v-if="warning" class="acl-warning">
        <t-checkbox v-model="confirmed" :disabled="saving">{{ t(warning) }}</t-checkbox>
        <p v-if="mode === 'restricted'" class="acl-hint">{{ t('recovery') }}</p>
      </div>
      <p v-if="error" class="acl-error" role="alert">{{ error }}</p>
      <div v-if="discard" class="acl-footer" role="alert">
        <span>{{ t('unsaved') }}</span>
        <t-button variant="outline" theme="danger" @click="emit('update:visible', false)">{{ t('discard') }}</t-button>
        <t-button @click="discard = false">{{ t('continueEditing') }}</t-button>
      </div>
      <div v-else class="acl-footer">
        <t-button v-if="reloadRequired && !saving" variant="text" @click="load">{{ t('reload') }}</t-button>
        <t-button variant="outline" :disabled="saving" @click="close">{{ t(state?.mode === 'external' ? 'close' : 'cancel') }}</t-button>
        <t-button v-if="state && state.mode !== 'external'" theme="primary" :loading="saving" :disabled="!canSave" @click="save">{{ t('save') }}</t-button>
      </div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ACLSubjectSelector from './ACLSubjectSelector.vue'
import DocumentACLStatus from './DocumentACLStatus.vue'
import { getDocumentACL, updateDocumentACL } from './documentAclApi'
import { difference, accessWarning, hasChanges, buildUpdate, type ACLState, type ACLSubject } from './model'
import { aclMessages } from './locales'

const props = defineProps<{ visible: boolean; kbId?: string; documentId: string; documentTitle: string; tenantId: number; userId: string }>()
const emit = defineEmits<{ 'update:visible': [visible: boolean]; saved: [state: ACLState] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
const state = ref<ACLState | null>(null)
const mode = ref<'inherit' | 'restricted'>('inherit')
const subjects = ref<ACLSubject[]>([])
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const confirmed = ref(false)
const reloadRequired = ref(false)
const discard = ref(false)
const delta = computed(() => difference(state.value?.subjects ?? [], subjects.value))
const changed = computed(() => state.value && hasChanges(state.value, mode.value, subjects.value))
const warning = computed(() => changed.value ? accessWarning(mode.value, subjects.value, props.userId) : '')
const canSave = computed(() => changed.value && !saving.value && !loading.value && !reloadRequired.value && (!warning.value || confirmed.value))
watch([mode, subjects], () => { confirmed.value = false; discard.value = false }, { flush: 'sync' })
let generation = 0

async function load() {
  const current = ++generation
  state.value = null
  discard.value = false
  reloadRequired.value = false
  confirmed.value = false
  error.value = ''
  if (!props.visible || !props.documentId) return
  loading.value = true
  try {
    const loaded = await getDocumentACL(props.documentId, props.kbId)
    if (current !== generation) return
    if (!['inherit', 'restricted', 'external'].includes(loaded.mode) || !Array.isArray(loaded.subjects) || !Number.isSafeInteger(loaded.version) || loaded.version < 0) throw new Error('invalid ACL response')
    state.value = loaded
    mode.value = loaded.mode === 'restricted' ? 'restricted' : 'inherit'
    subjects.value = loaded.subjects.map(subject => ({ ...subject }))
  } catch (e) {
    if (current !== generation) return
    reloadRequired.value = true
    const status = (e as { status?: number })?.status
    error.value = t(status === 404 ? 'gone' : status === 403 ? 'forbidden' : 'loadFailed')
  } finally { if (current === generation) loading.value = false }
}
async function save() {
  if (!state.value || !canSave.value) return
  error.value = ''
  const current = generation
  const id = props.documentId
  saving.value = true
  try {
    const update = buildUpdate(state.value, mode.value, subjects.value)
    const result = await updateDocumentACL(id, update, props.kbId)
    if (current !== generation) return
    if (!Number.isSafeInteger(result.version) || result.version <= update.expected_version || result.mode !== update.mode) throw new Error('invalid ACL update response')
    const saved: ACLState = { ...state.value, mode: result.mode, status: 'active', version: result.version, subjects: update.subjects }
    state.value = saved
    emit('saved', saved)
    emit('update:visible', false)
  } catch (e: unknown) {
    if (current !== generation) return
    const failure = e as { status?: number; message?: string }
    const busy = failure?.status === 409 && ['knowledge base copy in progress', 'document move in progress'].includes(failure.message ?? '')
    reloadRequired.value = !busy && (failure?.status === 409 || failure?.status === 403 || failure?.status === 404)
    error.value = t(busy ? 'busy' : failure?.status === 404 ? 'gone' : failure?.status === 409 ? 'conflict' : failure?.status === 403 ? 'forbidden' : 'saveFailed')
  } finally { if (current === generation) saving.value = false }
}
function close() {
  if (saving.value) return
  if (changed.value) discard.value = true
  else emit('update:visible', false)
}
watch(() => [props.visible, props.kbId, props.documentId, props.userId, props.tenantId] as const, () => { saving.value = false; void load() }, { immediate: true })
onBeforeUnmount(() => { generation++ })
</script>

<style scoped>
.acl-dialog { max-height: 72vh; overflow: auto; display: grid; gap: 14px; grid-template-columns: minmax(0, 1fr); }
.acl-document { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.acl-body { display: grid; gap: 10px; max-height: 49vh; overflow: auto; grid-template-columns: minmax(0, 1fr); }
.acl-warning { padding: 10px; border-radius: var(--td-radius-default); background: var(--td-warning-color-1); }
.acl-warning .acl-hint { margin: 4px 0 0 24px; font-size: var(--app-text-sm); }
.acl-dialog :deep(.t-radio-group) { display: flex; flex-wrap: wrap; gap: 8px; }
.acl-dialog :deep(.t-checkbox__label) { white-space: normal; }
.acl-hint { color: var(--td-text-color-secondary); margin: 0; }
.acl-error { color: var(--td-error-color); margin: 0; }
.acl-footer { display: flex; flex-wrap: wrap; align-items: center; justify-content: flex-end; gap: 8px; }
</style>
