<template>
  <t-dialog class="acl-editor-dialog" placement="center" :close-on-esc-keydown="true" width="min(440px, 94vw)"
    :visible="mounted && visible" :close-on-overlay-click="false" :close-btn="!saving" destroy-on-close @close="close">
    <template #header>
      <div class="acl-header">
        <span class="acl-heading"><t-icon name="lock-on" size="16px" />{{ t('title') }}</span>
        <span class="acl-subtitle" :title="documentTitle">{{ documentTitle }}</span>
      </div>
    </template>
    <div class="acl-dialog">
      <span v-if="loading" role="status">{{ t('loading') }}</span>
      <template v-else-if="state?.mode === 'external'">
        <DocumentACLStatus :state="state" />
        <span>{{ t('externalHint') }}</span>
        <ACLSubjectSelector :tenant-id="tenantId" :subjects="subjects" readonly />
      </template>
      <template v-else-if="state">
        <span class="acl-field-label">{{ t('who') }}</span>
        <t-radio-group v-model="mode" :disabled="saving" :aria-label="t('who')">
          <t-radio value="inherit">{{ t('inherit') }}</t-radio>
          <t-radio value="restricted">{{ t('restricted') }}</t-radio>
        </t-radio-group>
        <ACLSubjectSelector v-if="mode === 'restricted'" :tenant-id="tenantId" :user-id="userId" :document-id="documentId"
          :kb-id="kbId" :subjects="subjects" :disabled="saving" @update:subjects="subjects = $event" />
      </template>
      <span v-if="error" class="acl-error" role="alert">{{ error }}</span>
    </div>
    <template #footer>
      <div class="acl-footer">
        <span v-if="state && mode === 'restricted'" class="acl-count">{{ t('selected', { count: memberCount }) }}</span>
        <t-button v-if="reloadRequired && !saving" variant="text" @click="load">{{ t('reload') }}</t-button>
        <t-button variant="outline" theme="default" :disabled="saving" @click="close">{{ t(state?.mode === 'external' ? 'close' : 'cancel') }}</t-button>
        <t-button v-if="state && state.mode !== 'external'" theme="primary" :loading="saving" :disabled="!canSave" @click="save()">{{ t('save') }}</t-button>
      </div>
    </template>
  </t-dialog>
  <ACLRiskConfirm :visible="confirming" :warnings="warning ? [warning] : []" @cancel="confirming = false" @confirm="save(true)" />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ACLRiskConfirm from './ACLRiskConfirm.vue'
import ACLSubjectSelector from './ACLSubjectSelector.vue'
import DocumentACLStatus from './DocumentACLStatus.vue'
import { getDocumentACL, updateDocumentACL } from './documentAclApi'
import { aclErrorKey, initialSubjects, accessWarning, hasChanges, buildUpdate, type ACLState, type ACLSubject } from './model'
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
const confirming = ref(false)
const reloadRequired = ref(false)
// TDesign installs its Escape handler on the transition to visible.
const mounted = ref(false)
onMounted(() => { mounted.value = true })
const memberCount = computed(() => subjects.value.filter(s => s.type === 'user').length)
const changed = computed(() => state.value && hasChanges(state.value, mode.value, subjects.value))
const warning = computed(() => changed.value && state.value ? accessWarning(mode.value, subjects.value, props.userId, state.value) : '')
const canSave = computed(() => changed.value && !saving.value && !loading.value && !reloadRequired.value)
watch([mode, subjects], () => { confirming.value = false }, { flush: 'sync' })
let generation = 0

async function load() {
  const current = ++generation
  state.value = null
  reloadRequired.value = false
  confirming.value = false
  error.value = ''
  if (!props.visible || !props.documentId) return
  loading.value = true
  try {
    const loaded = await getDocumentACL(props.documentId, props.kbId)
    if (current !== generation) return
    if (!['inherit', 'restricted', 'external'].includes(loaded.mode) || !Array.isArray(loaded.subjects) || !Number.isSafeInteger(loaded.version) || loaded.version < 0) throw new Error('invalid ACL response')
    state.value = loaded
    mode.value = loaded.mode === 'restricted' ? 'restricted' : 'inherit'
    subjects.value = initialSubjects(props.userId, loaded)
  } catch (e) {
    if (current !== generation) return
    reloadRequired.value = true
    error.value = t(aclErrorKey(e, 'loadFailed'))
  } finally { if (current === generation) loading.value = false }
}
async function save(approved = false) {
  if (!state.value || !canSave.value || approved !== confirming.value) return
  if (warning.value && !approved) {
    confirming.value = true
    return
  }
  confirming.value = false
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
    const key = aclErrorKey(e, 'saveFailed')
    reloadRequired.value = key === 'conflict' || key === 'forbidden' || key === 'gone'
    error.value = t(key)
  } finally { if (current === generation) saving.value = false }
}
function close() {
  if (!saving.value && !confirming.value) emit('update:visible', false)
}
watch(() => [props.visible, props.kbId, props.documentId, props.userId, props.tenantId] as const, () => { saving.value = false; void load() }, { immediate: true })
onBeforeUnmount(() => { generation++ })
</script>

<style scoped>
.acl-dialog { display: grid; gap: 12px; grid-template-columns: minmax(0, 1fr); }
.acl-dialog :deep(.t-radio-group) { display: flex; flex-wrap: wrap; gap: 8px; }
.acl-error { color: var(--td-error-color); }
</style>
