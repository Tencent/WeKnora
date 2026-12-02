<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { getAgentById } from '@/api/agent'
import { useAuthStore } from '@/stores/auth'
import { agentSnapshotFilename, createAgentSettingsSnapshot } from './agentSettingsSnapshot'

const props = defineProps<{ agentId: string }>()
const { t } = useI18n()
const auth = useAuthStore()
const downloading = ref(false)
let active = true
onBeforeUnmount(() => { active = false })

async function exportSettings() {
  if (downloading.value || !props.agentId) return
  const agentId = props.agentId
  const tenant = auth.currentTenantId
  const user = auth.user?.id
  const isCurrent = () => active && props.agentId === agentId && auth.currentTenantId === tenant && auth.user?.id === user
  downloading.value = true
  try {
    const { data } = await getAgentById(agentId)
    if (!isCurrent()) return
    if (!data || data.id !== agentId || data.is_builtin ||
      (tenant && data.tenant_id && String(data.tenant_id) !== String(tenant))) {
      throw new Error('Invalid custom agent export response')
    }
    const snapshot = createAgentSettingsSnapshot(data)
    const blob = new Blob([JSON.stringify(snapshot, null, 2), '\n'], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = agentSnapshotFilename(data.name)
    link.click()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch {
    if (isCurrent()) MessagePlugin.error(t('agent.messages.settingsExportFailed'))
  } finally {
    if (active) downloading.value = false
  }
}
</script>

<template>
  <button type="button" class="agent-export-button" :disabled="downloading" @click.stop="exportSettings">
    <t-icon name="download" class="menu-icon" />
    <span>{{ t('agent.exportSettings') }}</span>
  </button>
</template>

<style scoped>
.agent-export-button {
  width: 100%;
  border: 0;
  background: transparent;
  text-align: start;
  font: inherit;
}
</style>
