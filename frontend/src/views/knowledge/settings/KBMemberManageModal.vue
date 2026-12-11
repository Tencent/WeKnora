<template>
  <t-dialog
    :visible="visible"
    :header="t('knowledgeEditor.members.title')"
    width="720px"
    :footer="false"
    :close-on-overlay-click="false"
    destroy-on-close
    class="kb-member-manage-dialog"
    @close="handleClose"
  >
    <KBMemberSettings
      :kb-id="kbId"
      :visibility="visibility"
      :tenant-role="tenantRole"
      :kb-creator-id="kbCreatorId"
      :current-user-id="currentUserId"
      :show-visibility="false"
      :active="visible"
      @update:memberCount="(count) => emit('update:memberCount', count)"
      @not-found="handleClose"
      @back-to-list="handleBackToList"
    />
  </t-dialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { KBVisibility } from '@/api/knowledge-base/members'
import type { TenantRoleLike } from '@/utils/kbMemberRole'
import KBMemberSettings from './KBMemberSettings.vue'

// Standalone "manage members" entry (KB ACL v2, frontend PR-F2 / design §2.12).
//
// It wraps the shared member panel without the visibility block: a members-only
// KB `admin` who is a tenant Contributor may manage the member list without
// being allowed to change KB settings (design §2.1 entry 2, §3.3-B3). PR-F2 is
// read-only, so the write affordances render disabled; PR-F3 wires them here.

interface Props {
  visible: boolean
  kbId: string
  visibility?: KBVisibility
  tenantRole?: TenantRoleLike
  kbCreatorId?: string
  currentUserId?: string
}

withDefaults(defineProps<Props>(), {
  visibility: 'tenant',
  tenantRole: '',
  kbCreatorId: '',
  currentUserId: '',
})

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'update:memberCount', value: number): void
  (e: 'back-to-list'): void
}>()

const { t } = useI18n()

function handleClose(): void {
  emit('update:visible', false)
}

/**
 * The caller lost access (removed/demoted itself, design v2 §2.7/§2.8): close
 * the dialog first, then let the parent navigate back to the KB list.
 */
function handleBackToList(): void {
  emit('update:visible', false)
  emit('back-to-list')
}
</script>

<style scoped>
.kb-member-manage-dialog :deep(.t-dialog__body) {
  padding-top: 8px;
}
</style>
