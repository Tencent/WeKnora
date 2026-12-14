<script setup lang="ts">
import { computed } from 'vue'
import type { Policy } from '@/api/quality'
import { useLabels } from './useLabels'

const props = defineProps<{ agent?: boolean; explicit?: boolean }>()
const policy = defineModel<Policy>({ required: true })
const l = useLabels()
const fields = computed(() => [
  ['embedding_top_k', l('召回数', 'Recall K'), 1, 200, 1],
  ['rerank_top_k', l('结果数', 'Final K'), 1, 200, 1],
  ['vector_threshold', l('向量阈值', 'Vector threshold'), 0, 1, 0.01],
  ['keyword_threshold', l('关键词阈值', 'Keyword threshold'), 0, 1, 0.01],
  ['rerank_threshold', l('重排阈值', 'Rerank threshold'), -10, 10, 0.01],
  ['rrf_k', 'RRF K', 1, 10000, 1],
  ['rrf_vector_weight', l('向量权重', 'Vector weight'), 0.000001, 1000000, 'any'],
  ['rrf_keyword_weight', l('关键词权重', 'Keyword weight'), 0.000001, 1000000, 'any'],
] as [keyof Policy, string, number, number, string | number][])
function disabled(key: string) {
  return (props.agent && key === 'rerank_top_k') || (props.explicit && ['keyword_threshold', 'vector_threshold'].includes(key))
}
function set(key: keyof Policy, value: number | boolean | string | undefined) {
  const next = { ...policy.value, [key]: value }
  if (value === undefined || value === '') delete next[key]
  policy.value = next
}
</script>
<template>
  <div class="qs-stack">
    <div class="qs-grid">
      <label v-for="[key, text, min, max, step] in fields" :key="key">
        {{ text }}
        <input type="number" :value="policy[key]" :min="min" :max="max" :step="step"
          :placeholder="l('沿用当前值', 'Current')" :disabled="disabled(key)"
          @input="set(key, ($event.target as HTMLInputElement).value === '' ? undefined : ($event.target as HTMLInputElement).valueAsNumber)" />
      </label>
      <label>{{ l('重排', 'Reranking') }}
        <select :value="String(policy.rerank_enabled ?? '')" @change="set('rerank_enabled', ($event.target as HTMLSelectElement).value === '' ? undefined : ($event.target as HTMLSelectElement).value === 'true')">
          <option value="">{{ l('沿用当前值', 'Current') }}</option>
          <option value="true">{{ l('启用', 'On') }}</option><option value="false">{{ l('关闭', 'Off') }}</option>
        </select>
      </label>
      <label>{{ l('重排模型 ID', 'Rerank model ID') }}
        <input :value="policy.rerank_model_id" :disabled="policy.rerank_enabled === false" @input="set('rerank_model_id', ($event.target as HTMLInputElement).value.trim())" />
      </label>
    </div>
    <small v-if="explicit">{{ l('限定文档或标签后不使用召回阈值。', 'Explicit scope disables recall thresholds.') }}</small>
    <button type="button" @click="policy = {}">{{ l('重置试验参数', 'Clear overrides') }}</button>
  </div>
</template>
