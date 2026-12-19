<script setup lang="ts">
import { ref, watch } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { query, type Features } from '@/api/quality'
import { useLabels } from './useLabels'

defineProps<{ kbId?: string }>()
const label = useLabels()
const auth = useAuthStore()
const available = ref(false)
watch(() => [auth.effectiveTenantId, auth.user?.id, auth.currentTenantRole], (_, __, cleanup) => {
  available.value = false
  if (!auth.hasRole('admin')) return
  const controller = new AbortController()
  cleanup(() => controller.abort())
  query<Features>('/features', controller.signal).then(features => {
    if (!controller.signal.aborted) available.value = features.studio
  }).catch(() => {})
}, { immediate: true, flush: 'sync' })
</script>
<template>
  <router-link v-if="available" class="quality-link" :to="{ name: 'quality', query: { kb: kbId } }">
    <t-icon name="chart-bar" size="16px" />
    {{ kbId ? label('检索与质量', 'Retrieval quality') : label('试验参数', 'Test settings') }}
  </router-link>
</template>
<style scoped>
.quality-link { font-weight:500; font-size:var(--app-text-md); line-height:1.4; color:var(--td-brand-color); display:inline-flex; align-items:center; gap:5px; text-decoration:none; white-space:nowrap }
.quality-link:hover { text-decoration:underline }
</style>
