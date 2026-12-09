<template>
  <t-dialog :visible="visible" :header="t('title')" :footer="false" :close-on-overlay-click="false" destroy-on-close @close="close">
    <div class="acl-dialog">
      <strong>{{ documentTitle }}</strong>
      <p v-if="loading">{{ t('loading') }}</p>
      <template v-else-if="state">
        <DocumentACLStatus :state="state" />
        <template v-if="state.mode === 'external'">
          <p>{{ t('externalHint') }}</p>
          <strong>{{ t('subjects') }}</strong>
          <ACLSubjectSelector :tenant-id="tenantId" :subjects="subjects" disabled />
        </template>
        <template v-else>
          <t-radio-group v-model="mode" :disabled="saving">
            <t-radio value="inherit">{{ t('inherit') }}</t-radio>
            <t-radio value="restricted">{{ t('restricted') }}</t-radio>
          </t-radio-group>
          <p class="acl-hint">{{ mode === 'inherit' ? t('inheritHint') : t('restrictedHint') }}</p>
          <template v-if="mode === 'restricted'">
            <strong>{{ t('subjects') }}</strong>
            <ACLSubjectSelector :tenant-id="tenantId" :document-id="documentId" :subjects="subjects" :disabled="saving" @update:subjects="subjects = $event" @load-error="error = t('loadFailed')" />
          </template>
        </template>
      </template>
      <p v-if="error" class="acl-error" role="alert">{{ error }}</p>
      <div class="acl-footer">
        <t-button v-if="error && !saving" variant="text" @click="load">{{ t('reload') }}</t-button>
        <t-button variant="outline" :disabled="saving" @click="close">{{ t('cancel') }}</t-button>
        <t-button v-if="state && state.mode !== 'external'" theme="primary" :loading="saving" :disabled="loading || !!error" @click="save">{{ t('save') }}</t-button>
      </div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ACLSubjectSelector from './ACLSubjectSelector.vue'
import DocumentACLStatus from './DocumentACLStatus.vue'
import { getDocumentACL, updateDocumentACL } from './documentAclApi'
import { buildUpdate, type ACLState, type ACLSubject } from './model'
import { aclMessages } from './locales'

const props = defineProps<{ visible: boolean; documentId: string; documentTitle: string; tenantId: number }>()
const emit = defineEmits<{ 'update:visible': [visible: boolean]; saved: [state: ACLState] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
const state = ref<ACLState | null>(null)
const mode = ref<'inherit' | 'restricted'>('inherit')
const subjects = ref<ACLSubject[]>([])
const loading = ref(false)
const saving = ref(false)
const error = ref('')
let generation = 0

async function load() {
  const current = ++generation
  state.value = null
  error.value = ''
  if (!props.visible || !props.documentId) return
  loading.value = true
  try {
    const loaded = await getDocumentACL(props.documentId)
    if (current !== generation) return
    if (!['inherit', 'restricted', 'external'].includes(loaded.mode) || !Array.isArray(loaded.subjects) || !Number.isSafeInteger(loaded.version) || loaded.version < 0) throw new Error('invalid ACL response')
    state.value = loaded
    mode.value = loaded.mode === 'restricted' ? 'restricted' : 'inherit'
    subjects.value = loaded.subjects.map(subject => ({ ...subject }))
  } catch { if (current === generation) error.value = t('loadFailed') }
  finally { if (current === generation) loading.value = false }
}
async function save() {
  if (!state.value || saving.value || loading.value || error.value) return
  const current = generation
  const id = props.documentId
  saving.value = true
  try {
    const update = buildUpdate(state.value, mode.value, subjects.value)
    const result = await updateDocumentACL(id, update)
    if (current !== generation) return
    if (!Number.isSafeInteger(result.version) || result.version <= update.expected_version || result.mode !== update.mode) throw new Error('invalid ACL update response')
    const saved: ACLState = { ...state.value, mode: result.mode, status: 'active', version: result.version, subjects: update.subjects }
    state.value = saved
    emit('saved', saved)
    emit('update:visible', false)
  } catch (e: unknown) {
    if (current !== generation) return
    const status = (e as { status?: number })?.status
    error.value = status === 409 ? t('conflict') : t('saveFailed')
  } finally { if (current === generation) saving.value = false }
}
function close() { if (!saving.value) emit('update:visible', false) }
watch(() => [props.visible, props.documentId] as const, () => { saving.value = false; void load() }, { immediate: true })
onBeforeUnmount(() => { generation++ })
</script>

<style scoped>
.acl-dialog { display: grid; gap: 12px; }
.acl-hint { color: var(--td-text-color-secondary); margin: 0; }
.acl-error { color: var(--td-error-color); margin: 0; }
.acl-footer { display: flex; justify-content: flex-end; gap: 8px; }
</style>
