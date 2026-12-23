<template>
  <span class="document-acl-status">{{ label }}<template v-if="state.mode === 'external'"> · {{ syncLabel }}</template></span>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ACLState } from './model'
import { aclMessages } from './locales'

const props = defineProps<{ state: Pick<ACLState, 'mode' | 'status' | 'expires_at'> }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
const now = ref(Date.now())
let timer: ReturnType<typeof setTimeout> | undefined
function scheduleExpiry() {
  if (timer) clearTimeout(timer)
  now.value = Date.now()
  const expiry = props.state.expires_at ? Date.parse(props.state.expires_at) : NaN
  if (Number.isFinite(expiry) && expiry > now.value) {
    timer = setTimeout(scheduleExpiry, Math.min(expiry - now.value, 2_147_483_647))
  }
}
watch(() => props.state.expires_at, scheduleExpiry, { immediate: true })
onBeforeUnmount(() => { if (timer) clearTimeout(timer) })
const label = computed(() => t(props.state.mode))
const syncLabel = computed(() => {
  if (props.state.mode === 'external' && props.state.status === 'active' && !props.state.expires_at) return t('unknown')
  const expiresAt = props.state.expires_at ? Date.parse(props.state.expires_at) : NaN
  if (props.state.expires_at && !Number.isFinite(expiresAt)) return t('unknown')
  if (Number.isFinite(expiresAt) && expiresAt <= now.value) return t('expired')
  return t(['active', 'pending', 'expired'].includes(props.state.status) ? props.state.status : 'unknown')
})
</script>

<style scoped>
.document-acl-status { color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
</style>
