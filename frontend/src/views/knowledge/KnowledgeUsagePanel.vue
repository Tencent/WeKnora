<template>
  <div class="usage-panel">
    <KnowledgeUsageReport :stats="stats" :loading="loading" :error="error" @refresh="apply">
      <template #toolbar>
        <div class="usage-filters">
          <label>
            <span>{{ t('knowledgeUsage.filters.from') }}</span>
            <input v-model="from" type="date" :max="to || undefined" :disabled="loading" />
          </label>
          <label>
            <span>{{ t('knowledgeUsage.filters.to') }}</span>
            <input v-model="to" type="date" :min="from || undefined" :disabled="loading" />
          </label>
          <label>
            <span>{{ t('knowledgeUsage.filters.topLimit') }}</span>
            <select v-model.number="topLimit" :disabled="loading">
              <option v-for="n in topOptions" :key="n" :value="n">{{ n }}</option>
            </select>
          </label>
          <t-button theme="primary" :loading="loading" @click="apply">
            {{ t('knowledgeUsage.apply') }}
          </t-button>
        </div>
      </template>
    </KnowledgeUsageReport>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import KnowledgeUsageReport from '@/components/KnowledgeUsageReport.vue'
import {
  getKnowledgeUsageStats,
  type KnowledgeUsageParams,
  type KnowledgeUsageStatsResponse,
} from '@/api/knowledge-base/knowledgeUsage'

const props = defineProps<{ knowledgeBaseId: string }>()
const { t } = useI18n()

const stats = ref<KnowledgeUsageStatsResponse | null>(null)
const loading = ref(false)
const error = ref('')
const from = ref('')
const to = ref('')
const topLimit = ref(50)
const topOptions = [20, 50, 100, 200]

let epoch = 0

async function load(useDefaults: boolean) {
  if (!props.knowledgeBaseId) return
  const token = ++epoch
  loading.value = true
  error.value = ''
  const params: KnowledgeUsageParams = { top_limit: topLimit.value }
  if (!useDefaults) {
    if (from.value) params.from = from.value
    if (to.value) params.to = to.value
  }
  try {
    const res = await getKnowledgeUsageStats(props.knowledgeBaseId, params)
    if (token !== epoch) return
    const data = res?.data
    stats.value = data
    if (data?.from) from.value = data.from
    if (data?.to) to.value = data.to
  } catch {
    if (token !== epoch) return
    error.value = t('knowledgeUsage.loadFailed')
  } finally {
    if (token === epoch) loading.value = false
  }
}

function apply() {
  return load(false)
}

watch(
  () => props.knowledgeBaseId,
  (kbId, previous) => {
    if (kbId === previous) return
    epoch++
    stats.value = null
    from.value = ''
    to.value = ''
    error.value = ''
    loading.value = false
    if (kbId) void load(true)
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  epoch++
})
</script>

<style scoped lang="less">
.usage-panel {
  flex: 1;
  min-width: 0;
  padding: 20px 24px 32px;
  overflow: auto;
}

.usage-filters {
  display: flex;
  align-items: end;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 14px;

  label {
    display: flex;
    flex-direction: column;
    gap: 4px;
    color: var(--td-text-color-secondary);
    font-size: var(--app-text-sm);
  }

  input,
  select {
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    color: var(--td-text-color-primary);
    padding: 6px 10px;
    border-radius: var(--app-radius-sm);
    font: inherit;
    min-height: 32px;
    box-sizing: border-box;
  }

  input[type='date'] {
    min-width: 148px;
  }
}
</style>
