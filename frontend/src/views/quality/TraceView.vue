<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Node, Stage, Trace } from '@/api/quality'
import { useQualityDict } from './useLabels'
import { shortID, useWorkspace } from './workspace'

const props = defineProps<{ trace: Trace; path?: number[] }>()
const emit = defineEmits<{ select: [Node?] }>()
const d = useQualityDict()
const l = d.l
const { docName } = useWorkspace()

const selected = ref<Stage>()
const selectedNode = ref<Node>()
const stages = computed(() => props.trace.invocations?.flatMap(call => call.stages || []) ?? [])
const stage = computed(() => stages.value.find(v => v === selected.value) ?? stages.value.find(v => v.nodes?.length) ?? stages.value[0])
const relevant = (n: Node) => props.path?.includes(n.id) || selectedNode.value?.id === n.id || selectedNode.value?.parent_ids?.includes(n.id)
const stageHasTarget = (s: Stage) => Boolean(props.path?.length && s.nodes?.some(n => props.path?.includes(n.id)))
const nodes = computed(() => [...(stage.value?.nodes || [])].sort((a, b) => Number(Boolean(relevant(b))) - Number(Boolean(relevant(a)))))

function chooseStage(v: Stage) {
  selected.value = v
  selectedNode.value = undefined
  emit('select')
}

function chooseNode(n: Node) {
  selectedNode.value = n
  emit('select', n)
}

function droppedCount(v: Stage) {
  return v.input_count > v.output_count ? v.input_count - v.output_count : 0
}
</script>

<template>
  <div class="qs-stack">
    <div class="qs-title">
      <h2>{{ l('检索漏斗与过程追踪', 'Retrieval pipeline trace') }}</h2>
      <span class="qs-badge" :class="'qs-badge--' + d.coverageTone(trace.coverage)" :title="d.coverageTip(trace.coverage)">
        {{ d.coverage(trace.coverage) }}
      </span>
    </div>
    <div v-if="trace.partial || trace.truncated || trace.coverage !== 'detail'" class="qs-note qs-note--warn">
      {{ l('本次观测轨迹不完整，未出现的候选无法确认淘汰原因。', 'Incomplete trace. Missing candidates cannot be classified.') }}
    </div>

    <div v-if="stages.length" class="qs-funnel" role="list" :aria-label="l('检索阶段漏斗', 'Retrieval stages')">
      <div v-for="(v, i) in stages" :key="i" class="qs-funnel-item" role="listitem">
        <span v-if="i > 0" class="qs-funnel-arrow" aria-hidden="true">→</span>
        <button type="button" class="qs-funnel-step" :class="{ active: stage === v, 'has-target': stageHasTarget(v) }"
          :title="v.kind" @click="chooseStage(v)">
          <span class="qs-funnel-step-head">
            <span>{{ i + 1 }}. {{ d.stage(v.kind) }}</span>
            <span v-if="v.status !== 'ok'" class="qs-badge" :class="'qs-badge--' + d.stageStatusTone(v.status)">
              {{ d.stageStatus(v.status) }}
            </span>
          </span>
          <span class="qs-funnel-step-meta">
            <span>{{ v.input_count }} → {{ v.output_count }}</span>
            <span v-if="droppedCount(v)" class="qs-funnel-drop">-{{ droppedCount(v) }}</span>
            <span v-if="v.elapsed_us != null">{{ (v.elapsed_us / 1000).toFixed(1) }} ms</span>
            <span v-if="v.truncated">{{ l('已截断', 'Truncated') }}</span>
          </span>
        </button>
      </div>
    </div>

    <template v-if="stage">
      <div class="qs-title section">
        <div class="qs-line">
          <h3>{{ d.stage(stage.kind) }}</h3>
          <span class="qs-mono-pill">{{ stage.kind }}</span>
          <span class="qs-badge" :class="'qs-badge--' + d.stageStatusTone(stage.status)">{{ d.stageStatus(stage.status) }}</span>
        </div>
        <div class="qs-line">
          <span v-if="stage.limit != null" class="qs-badge">K = {{ stage.limit }}</span>
          <span v-if="stage.threshold != null" class="qs-badge">{{ l('阈值', 'Threshold') }} {{ stage.threshold }}</span>
          <span v-if="stage.elapsed_us != null" class="qs-badge">{{ (stage.elapsed_us / 1000).toFixed(1) }} ms</span>
        </div>
      </div>

      <div v-if="stage.reason_counts && Object.keys(stage.reason_counts).length" class="qs-line">
        <small>{{ l('阶段淘汰分布：', 'Drops:') }}</small>
        <span v-for="(n, code) in stage.reason_counts" :key="code" class="qs-badge"
          :class="'qs-badge--' + d.dropReasonTone(String(code))" :title="d.dropReasonTip(String(code)) || String(code)">
          {{ d.dropReason(String(code)) }} × {{ n }}
        </span>
      </div>

      <div v-if="nodes.length" class="qs-scroll">
        <table>
          <thead>
            <tr>
              <th>{{ l('候选节点', 'Candidate') }}</th>
              <th>{{ l('所属文档', 'Document') }}</th>
              <th>{{ l('父节点', 'Parents') }}</th>
              <th>{{ l('名次变化', 'Rank') }}</th>
              <th>{{ l('得分', 'Score') }}</th>
              <th>{{ l('模型分', 'Model score') }}</th>
              <th>{{ l('去向', 'Outcome') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in nodes" :key="n.id" :class="{ active: relevant(n) }">
              <td class="qs-nowrap">
                <button type="button" class="link" :title="n.chunk_id || n.knowledge_id" @click="chooseNode(n)">
                  #{{ n.id }} · {{ shortID(n.chunk_id || n.knowledge_id, 9) }}
                </button>
              </td>
              <td class="qs-cell-wrap">
                <span>{{ docName(n.knowledge_id) }}</span>
              </td>
              <td class="qs-nowrap">{{ n.parent_ids?.length ? n.parent_ids.map(p => '#' + p).join(', ') : '—' }}</td>
              <td class="qs-nowrap">
                <span>{{ n.rank_in || '—' }} → {{ n.rank_out || l('淘汰', 'Dropped') }}</span>
              </td>
              <td class="qs-nowrap">{{ n.score != null ? n.score.toFixed(4) : '—' }}</td>
              <td class="qs-nowrap">{{ n.model_score != null ? n.model_score.toFixed(4) : '—' }}</td>
              <td class="qs-nowrap">
                <span v-if="n.reason" class="qs-badge" :class="'qs-badge--' + d.dropReasonTone(n.reason)"
                  :title="d.dropReasonTip(n.reason) || n.reason">
                  {{ d.dropReason(n.reason) }}
                </span>
                <span v-else-if="n.rank_out" class="qs-badge qs-badge--ok">{{ l('保留', 'Retained') }}</span>
                <span v-else class="qs-muted">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <small v-else>{{ l('该阶段仅记录汇总计数，无候选明细。', 'No candidate details recorded at this stage.') }}</small>
    </template>
  </div>
</template>
