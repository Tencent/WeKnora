<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Node, Stage, Trace } from '@/api/quality'
import { useLabels } from './useLabels'

const props = defineProps<{ trace: Trace; path?: number[] }>()
const emit = defineEmits<{ select: [Node?] }>()
const l = useLabels()
const selected = ref<Stage>()
const selectedNode = ref<Node>()
const stages = computed(() => props.trace.invocations?.flatMap(call => call.stages || []) ?? [])
const stage = computed(() => stages.value.find(v => v === selected.value) ?? stages.value.find(v => v.nodes?.length))
const relevant = (n: Node) => props.path?.includes(n.id) || selectedNode.value?.id === n.id || selectedNode.value?.parent_ids?.includes(n.id)
const nodes = computed(() => [...(stage.value?.nodes || [])].sort((a, b) => Number(Boolean(relevant(b))) - Number(Boolean(relevant(a)))))
</script>
<template>
  <div class="qs-stack">
    <div class="qs-title">
      <h2>{{ l('检索过程', 'Retrieval trace') }}</h2>
      <span class="qs-badge">{{ trace.coverage }}</span>
    </div>
    <div v-if="trace.partial || trace.truncated || trace.coverage !== 'detail'" class="qs-note warn">
      {{ l('观测不完整，未出现的候选无法判断去向。', 'Incomplete trace. Missing candidates cannot be classified.') }}
    </div>
    <div class="qs-scroll">
      <table>
        <thead><tr><th>{{ l('阶段', 'Stage') }}</th><th>{{ l('状态', 'Status') }}</th><th>{{ l('输入 → 输出', 'In → out') }}</th><th>ms</th></tr></thead>
        <tbody>
          <tr v-for="(v, i) in stages" :key="i" :class="{ active: stage === v }">
            <td><button class="link" @click="selected = v; selectedNode = undefined; emit('select')">{{ v.branch_id }} · {{ v.kind }}</button></td>
            <td>{{ v.status }}{{ v.truncated ? ' …' : '' }}</td>
            <td><span>{{ v.input_count }} → {{ v.output_count }}</span></td>
            <td>{{ v.elapsed_us == null ? '—' : (v.elapsed_us / 1000).toFixed(1) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <template v-if="stage">
      <div class="qs-title"><strong>{{ stage.kind }}</strong>
        <small>K {{ stage.limit ?? '—' }} · {{ l('阈值', 'Threshold') }} {{ stage.threshold ?? '—' }}</small>
      </div>
      <div v-if="stage.reason_counts" class="qs-line"><span v-for="(n, code) in stage.reason_counts" :key="code" class="qs-badge">{{ code }} × {{ n }}</span></div>
      <div v-if="nodes.length" class="qs-scroll">
        <table>
          <thead><tr><th>{{ l('候选', 'Candidate') }}</th><th>{{ l('父节点', 'Parents') }}</th><th>{{ l('名次', 'Rank') }}</th><th>{{ l('得分', 'Score') }}</th><th>{{ l('模型分', 'Model score') }}</th><th>{{ l('去向', 'Outcome') }}</th></tr></thead>
          <tbody>
            <tr v-for="n in nodes" :key="n.id" :class="{ active: relevant(n) }">
              <td><button class="link" :title="n.chunk_id" @click="selectedNode = n; emit('select', n)">#{{ n.id }} · {{ (n.chunk_id || n.knowledge_id || '—').slice(0, 9) }}</button></td>
              <td>{{ n.parent_ids?.join(', ') || '—' }}</td>
              <td>{{ n.rank_in || '—' }} → {{ n.rank_out || '—' }}</td>
              <td>{{ n.score?.toFixed(4) ?? '—' }}</td><td>{{ n.model_score?.toFixed(4) ?? '—' }}</td><td>{{ n.reason || (n.rank_out ? '✓' : '—') }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <small v-else>{{ l('该阶段没有候选明细。', 'No candidate details at this stage.') }}</small>
      <code v-if="selectedNode">{{ selectedNode.knowledge_id }} / {{ selectedNode.chunk_id }}</code>
    </template>
  </div>
</template>
