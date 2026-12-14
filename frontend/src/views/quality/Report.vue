<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue'
import type { Run, ResultItem, TestDetail } from '@/api/quality'
import { pathID, percentage, useWorkspace } from './workspace'
import Review from './Review.vue'

const props = defineProps<{ id: string }>()
const emit = defineEmits<{ started: [id: string] }>()
const { busy, error, label: l, run, read, list, send, signal } = useWorkspace()
const base = '/runs/' + pathID(props.id)
const current = ref<Run>()
const counts = ref<Record<string,number>>({})
const report = computed(() => current.value?.report)
const items = ref<ResultItem[]>([])
const cursor = ref('')
const selected = ref<ResultItem>()
const detail = ref<TestDetail>()
const filter = ref('')
const reveal = ref(false)
const blind = computed(() => current.value?.mode === 'quick_answer' && !reveal.value)
const active = computed(() => ['queued','running','cancelling'].includes(current.value?.status || ''))
const shown = computed(() => {
  const rows = items.value.filter(v => !filter.value || v.test_id === filter.value)
  return blind.value ? rows.slice().sort((a,b) => a.id.localeCompare(b.id)) : rows
})
let timer: ReturnType<typeof setTimeout> | undefined
onScopeDispose(() => clearTimeout(timer))
async function more() {
  const page = await list<ResultItem>(base + '/items', {}, cursor.value)
  items.value.push(...page.rows)
  cursor.value = page.next || ''
}
async function refresh() {
  clearTimeout(timer)
  const value = await read<{run: Run; counts: Record<string,number>}>(base)
  if (signal.aborted) return
  current.value = value.run
  counts.value = value.counts
  items.value = []
  detail.value = selected.value = undefined
  cursor.value = ''
  if (active.value) {
    timer = setTimeout(() => run(refresh), 3500)
  } else if (value.run.status !== 'revoked' && value.run.verdict !== 'no_effect') await more()
}
function control(op: 'cancel' | 'retry') {
  if (!current.value || !window.confirm(op === 'cancel' ? l('停止这次运行？', 'Stop the run?') : l('使用相同设置重新运行全部题目？', 'Retry all items with the same configuration?'))) return
  void run(async () => {
    clearTimeout(timer)
    const row = await send(base + '/' + op, {}, current.value!.version)
    if (op === 'retry') emit('started', row.id)
    else await refresh()
  })
}
function select(item: ResultItem) {
  if (!item.result) return
  void run(async () => {
    detail.value = selected.value = undefined
    detail.value = await read<TestDetail>('/tests/' + pathID(item.test_id) + '?rev=' + item.test_rev)
    selected.value = item
  })
}
onMounted(() => run(refresh))
</script>
<template>
  <div class="qs-stack">
    <section class="qs-card qs-stack">
      <div class="qs-title">
        <h2>{{ l('运行报告', 'Run report') }}</h2>
        <div class="qs-line">
          <button :disabled="busy" @click="run(refresh)">{{ l('刷新', 'Refresh') }}</button>
          <button v-if="active" :disabled="busy || current?.status === 'cancelling'" @click="control('cancel')">{{ l('停止', 'Cancel') }}</button>
          <button v-if="current && ['partial','cancelled','failed'].includes(current.status)" :disabled="busy" @click="control('retry')">{{ l('重新运行', 'Retry') }}</button>
        </div>
      </div>
      <p v-if="error" role="alert">{{ error }}</p>
      <template v-if="current">
        <div class="qs-line">
          <span class="qs-badge">{{ current.status }}</span><strong>{{ current.verdict }}</strong>
          <span>{{ current.profile }} · {{ current.mode }} · {{ current.purpose }}</span>
        </div>
        <code>{{ current.id }}</code>
        <p v-if="current.verdict === 'no_effect'" class="qs-note">{{ l('两份生效配置相同，没有调用模型。请检查限定范围、重排开关与覆盖项。', 'The configurations are identical after overrides. Skipped execution. Check the scope and reranking settings.') }}</p>
        <p v-else-if="current.status === 'revoked'" class="qs-note">{{ l('关联内容已撤回。', 'Linked content was withdrawn.') }}</p>
        <div v-else class="qs-line" role="status"><span v-for="(n,key) in counts" :key="key">{{ key }} {{ n }}</span></div>
        <p v-if="!current.manifest?.ready" class="qs-note warn">{{ l('索引未就绪，结果无法用于验收。', 'Index not ready. Results cannot verify a fix.') }}</p>
        <p v-if="current.mode === 'quick_answer'" class="qs-note">
          {{ l('回答需逐条人工核验。评审界面默认隐藏方案与排名。', 'Each answer needs review. Arm names and rankings are hidden by default.') }}
          <button class="link" @click="reveal = !reveal">{{ reveal ? l('隐藏方案', 'Hide arms') : l('显示方案和指标', 'Reveal arms and metrics') }}</button>
        </p>
        <details v-if="!blind"><summary>{{ l('生效配置与语料指纹', 'Effective settings and corpus fingerprint') }}</summary>
          <p class="qs-muted">{{ current.manifest?.consistency }} · {{ current.manifest?.hash }}</p>
          <pre class="quote">{{ JSON.stringify({baseline:current.baseline,candidate:current.candidate},null,2) }}</pre>
        </details>
      </template>
      <template v-if="report">
        <div class="qs-grid">
          <div class="metric"><small>{{ l('已执行 / 计划', 'Executed / planned') }}</small>{{ report.executed }} / {{ report.planned }}</div>
          <div class="metric"><small>{{ l('有结论 / 待定', 'Judged / inconclusive') }}</small>{{ report.judged }} / {{ report.inconclusive }}</div>
          <div class="metric"><small>{{ l('失败 / 降级', 'Errors / degraded') }}</small>{{ report.failures }} / {{ report.degraded }}</div>
          <div class="metric"><small>p50 / p95 (ms)</small>{{ report.p50_ms }} / {{ report.p95_ms }}</div>
        </div>
        <template v-if="!blind">
          <p v-if="current?.purpose === 'compare'">
            {{ l('可比配对', 'Comparable pairs') }} {{ report.comparable }} ·
            <strong class="success">{{ l('改善', 'Gains') }} {{ report.gains }}</strong> ·
            <strong class="danger">{{ l('回退', 'Regressions') }} {{ report.losses }}</strong>
          </p>
          <div v-if="Object.keys(report.ranking || {}).length" class="qs-scroll">
            <table>
              <thead><tr><th>{{ l('方案', 'Arm') }} @K</th><th>n</th><th>Hit</th><th>Recall</th><th>MRR</th><th>nDCG</th></tr></thead>
              <tbody><tr v-for="(v,key) in report.ranking" :key="key">
                <td>{{ key }}</td><td>{{ v.n }}</td><td>{{ percentage(v.hit) }}</td><td>{{ percentage(v.recall) }}</td>
                <td>{{ v.mrr.toFixed(3) }}</td><td>{{ v.ndcg.toFixed(3) }}</td>
              </tr></tbody>
            </table>
          </div>
          <p v-if="report.answers">
            {{ l('回答通过', 'Answers passed') }} {{ report.answers.passed }}/{{ report.answers.reviewed }} ·
            {{ l('引用支持率', 'Citation support') }} {{ percentage(report.answers.supported,report.answers.citations) }} ·
            {{ l('事实有据率', 'Facts grounded') }} {{ percentage(report.answers.grounded,report.answers.facts) }} ·
            {{ l('入模证据覆盖率', 'Evidence groups sent') }} {{ percentage(report.answers.covered_groups,report.answers.sent_groups) }} ·
            {{ l('正确拒答率', 'Correct refusal rate') }} {{ percentage(report.answers.correct_refusals,report.answers.unanswerable) }} ·
            {{ l('澄清通过率', 'Correct clarification rate') }} {{ percentage(report.answers.clarified,report.answers.needs_clarification) }} ·
            {{ l('误拒答率', 'False refusal rate') }} {{ percentage(report.answers.false_refusals,report.answers.answerable) }}
          </p>
          <div class="qs-scroll">
            <table>
              <thead><tr><th>{{ l('题目 · 次数', 'Test · repeat') }}</th><th>{{ l('样本集', 'Cohort') }}</th><th>{{ l('基线', 'Baseline') }}</th><th v-if="current?.candidate">{{ l('候选', 'Candidate') }}</th></tr></thead>
              <tbody><tr v-for="p in report.pairs" :key="p.test_id + p.repeat" :class="{danger:p.regression}">
                <td><button class="link" @click="filter = p.test_id">{{ p.test_id.slice(0,8) }} · {{ p.repeat }}</button> {{ p.required ? '*' : '' }}</td>
                <td>{{ p.cohort }} · {{ p.severity }}</td><td>{{ p.baseline }}</td><td v-if="p.candidate">{{ p.candidate }}</td>
              </tr></tbody>
            </table>
          </div>
        </template>
      </template>
    </section>
    <section v-if="items.length" class="qs-card qs-stack">
      <div class="qs-title">
        <h2>{{ l('逐题核验', 'Review individual results') }}</h2>
        <button v-if="filter" @click="filter = ''">{{ l('清除筛选', 'Clear filter') }}</button>
      </div>
      <div class="qs-list">
        <button v-for="item in shown" :key="item.id" class="qs-tile" :class="{active:selected?.id === item.id}" :disabled="busy || !item.result" @click="select(item)">
          <span>{{ item.test_id.slice(0,8) }} · v{{ item.test_rev }} · #{{ item.repeat_no }} · {{ blind ? item.id.slice(0,6) : item.arm }} · {{ item.status }} {{ item.error_code }}</span>
          <small v-if="item.result && !blind">{{ item.result.score.verdict }} {{ item.result.score.reason }} · K={{ item.result.score.k }} · {{ item.result.elapsed_ms }} ms</small>
        </button>
      </div>
      <button v-if="cursor" :disabled="busy" @click="run(more)">{{ l('加载更多结果', 'Load more') }}</button>
      <p v-if="!shown.length" class="qs-muted">{{ l('当前页没有匹配记录。', 'No matches on the loaded pages.') }}</p>
    </section>
    <Review v-if="current && selected && detail" :key="selected.id" :item="selected" :current="current" :detail="detail"
      :blind="blind" @reviewed="run(refresh)" />
  </div>
</template>
