<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { inviteMember, type InviteMemberRequest } from '@/api/organization'
import {
  inviteWorkspaceBatch,
  MAX_BATCH_WORKSPACES,
  parseBatchWorkspaceIds,
  type BatchInviteOutcome,
} from './batchOrganizationInvite'

const props = defineProps<{
  orgId: string
  roleOptions: Array<{ value: string; label: string }>
  refreshMembers: (orgId: string) => void
}>()
const emit = defineEmits<{
  cancel: []
}>()
const role = defineModel<InviteMemberRequest['role']>('role', { required: true })
const { t } = useI18n()
const input = ref('')
const busy = ref(false)
const outcomes = ref<BatchInviteOutcome[]>([])
const parsed = computed(() => parseBatchWorkspaceIds(input.value))
const added = computed(() => outcomes.value.filter(item => item.success).length)
const error = computed(() => {
  if (parsed.value.error === 'invalid') return t('organization.addMember.batchInvalid')
  if (parsed.value.error === 'limit') {
    return t('organization.addMember.batchLimit', { limit: MAX_BATCH_WORKSPACES })
  }
  return ''
})
let active = true
onBeforeUnmount(() => { active = false })

async function submit() {
  if (!parsed.value.ids.length || error.value || busy.value) return
  const orgId = props.orgId
  const selectedRole = role.value
  const refreshMembers = props.refreshMembers
  busy.value = true
  outcomes.value = []
  const result = await inviteWorkspaceBatch(
    parsed.value.ids,
    id => inviteMember(orgId, { tenant_id: id, role: selectedRole }),
    () => active && props.orgId === orgId,
  )
  if (result.some(item => item.success)) refreshMembers(orgId)
  if (!active || props.orgId !== orgId) return
  outcomes.value = result
  input.value = result.filter(item => !item.success).map(item => item.id).join(', ')
  busy.value = false
}
</script>

<template>
  <t-form layout="vertical" class="batch-workspace-invite" @submit="submit">
    <t-form-item :label="t('organization.addMember.batchTitle')">
      <t-textarea
        v-model="input"
        :aria-label="t('organization.addMember.batchTitle')"
        :disabled="busy"
        :autosize="{ minRows: 3, maxRows: 5 }"
      />
    </t-form-item>
    <p class="batch-invite-hint">{{ t('organization.addMember.batchHint', { limit: MAX_BATCH_WORKSPACES }) }}</p>
    <p v-if="error" class="batch-invite-error" role="alert">{{ error }}</p>

    <t-form-item :label="t('organization.addMember.selectRole')">
      <t-select v-model="role" :options="roleOptions" :disabled="busy" />
    </t-form-item>
    <div class="batch-invite-actions">
      <t-button variant="outline" :disabled="busy" @click="emit('cancel')">{{ t('common.cancel') }}</t-button>
      <t-button theme="primary" type="submit" :loading="busy" :disabled="!parsed.ids.length || !!error || busy">
        {{ t('organization.addMember.confirmBtn') }}
      </t-button>
    </div>

    <div v-if="outcomes.length" class="batch-invite-results" role="status">
      <p>{{ t('organization.addMember.batchResult', { added, failed: outcomes.length - added }) }}</p>
      <ul>
        <li v-for="item in outcomes" :key="item.id">
          {{ item.id }} · {{ item.success
            ? t('organization.addMember.success') : item.message || t('organization.addMember.failed') }}
        </li>
      </ul>
    </div>
  </t-form>
</template>

<style scoped lang="less">
.batch-workspace-invite { display: grid; gap: 12px; }
.batch-invite-actions { display: flex; justify-content: flex-end; gap: 8px; }
.batch-invite-hint,
.batch-invite-error,
.batch-invite-results p { margin: 0; }
.batch-invite-hint { color: var(--td-text-color-secondary); }
.batch-invite-error { color: var(--td-error-color); }
.batch-invite-results ul {
  max-height: 160px;
  overflow: auto;
  margin: 6px 0 0;
  padding-inline-start: 20px;
  overflow-wrap: anywhere;
}
</style>
