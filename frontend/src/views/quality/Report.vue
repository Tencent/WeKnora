<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue'
import type { Pair, Run, ResultItem, TestDetail } from '@/api/quality'
import { pathID, percentage, useWorkspace } from './workspace'
import Review from './Review.vue'

const props = defineProps<{ id: string }>()
const emit = defineEmits<{ started: [id: string] }>()
const { busy, error, label: l, run, read, list, send, signal, invalidate } = useWorkspace()
const base = '/runs/' + pathID(props.id)
const current = ref<Run>()
const counts = ref<Record<string,number>>({})
const report = computed(() => current.value?.report)
const items = ref<ResultItem[]>([])
const cursor = ref('')
const selected = ref<ResultItem>()
const detail = ref<TestDetail>()
const questions = ref<Record<string,string>>({})
const filtered = ref<ResultItem[]>()
const focus = ref('all')
const category = (p: Pair) => {
  if (p.candidate === 'no_effect') return 'unchanged'
  if (p.regression && (p.required || p.severity === 'critical')) return 'required'
  if (p.regression) return 'regression'
  if (p.baseline === 'inconclusive' || p.candidate === 'inconclusive') return 'pending'
  if (p.candidate === 'pass' && p.baseline === 'fail') return 'gains'
  if ((p.candidate || p.baseline) === 'fail') return 'failed'
  return 'other'
}
const facets = computed(() => [
  ['all', l('全部', 'All')], ['required', l('必测退化', 'Required regressions')],
  ['regression', l('其他退化', 'Other regressions')], ['failed', l('未通过', 'Failed')],
  ['pending', l('待裁决或不可比', 'Unjudged or incomparable')], ['unchanged', l('未生效', 'Unchanged')],
  ['gains', l('改善', 'Gains')],
])
const pairs = computed(() => {
  const order = [...facets.value.map(([key]) => key), 'other']
  return (report.value?.pairs ?? []).filter(p => focus.value === 'all' || category(p) === focus.value)
    .sort((a,b) => order.indexOf(category(a)) - order.indexOf(category(b)))
})
const divergence = computed(() => {
  const [a,b] = filtered.value || []
  const left = a?.result?.stages
  const right = b?.result?.stages
  if (!left || !right) return
  const kinds = new Set([...left, ...right].map(v => v.kind))
  const values = (rows: typeof left, kind: string) => rows.filter(v => v.kind === kind)
    .map(v => [v.status, v.output_count, v.ranking_hash].join('/')).sort().join(',')
  return [...kinds].find(kind => values(left, kind) !== values(right, kind))
})
const reveal = ref(false)
const blind = computed(() => current.value?.mode === 'quick_answer' && !reveal.value)
const active = computed(() => ['queued','running','cancelling'].includes(current.value?.status || ''))
const shown = computed(() => {
  const rows = filtered.value ?? items.value
  return blind.value ? rows.slice().sort((a,b) => a.id.localeCompare(b.id)) : rows
})
let timer: ReturnType<typeof setTimeout> | undefined
onScopeDispose(() => clearTimeout(timer))
function redacted(rows: ResultItem[]) {
  if (!rows.some(v => v.error_code === 'unavailable' && !v.result && !v.question)) return false
  questions.value = {}
  items.value = []
  current.value = detail.value = selected.value = filtered.value = undefined
  invalidate(410)
  return true
}
async function more() {
  const page = await list<ResultItem>(base + '/items', {}, cursor.value)
  if (redacted(page.rows)) return
  items.value.push(...page.rows)
  cursor.value = page.next || ''
}
async function refresh() {
  clearTimeout(timer)
  const value = await read<{run: Run; counts: Record<string,number>; questions?: Record<string,string>}>(base)
  if (signal.aborted) return
  filtered.value = undefined
  questions.value = value.questions ?? {}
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
function compare(p: Pair) {
  void run(async () => {
    filtered.value = undefined
    detail.value = selected.value = undefined
    const page = await list<ResultItem>(base + '/items', { test_id: p.test_id, repeat_no: String(p.repeat) })
    if (redacted(page.rows)) return
    filtered.value = page.rows.filter(v => v.test_id === p.test_id && v.test_rev === p.rev && v.repeat_no === p.repeat)
      .sort((a,b) => a.arm.localeCompare(b.arm))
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
        <div v-if="!blind" class="qs-line">
          <button v-for="[key,title] in facets" :key="key" :class="{primary:focus === key}" @click="focus = key">
            {{ title }} {{ (report.pairs || []).filter(v => key === 'all' || category(v) === key).length }}
          </button>
        </div>
        <div class="qs-grid">
          <div class="metric"><small>{{ l('已执行 / 计划', 'Executed / planned') }}</small>{{ report.executed }} / {{ report.planned }}</div>
          <div class="metric"><small>{{ l('有结论 / 待定', 'Judged / inconclusive') }}</small>{{ report.judged }} / {{ report.inconclusive }}</div>
          <div class="metric"><small>{{ l('失败 / 降级', 'Errors / degraded') }}</small>{{ report.failures }} / {{ report.degraded }}</div>
          <div v-if="!report.arms" class="metric"><small>p50 / p95 (ms)</small>{{ report.p50_ms }} / {{ report.p95_ms }}</div>
        </div>
        <template v-if="!blind">
          <div v-if="report.arms" class="qs-split">
            <div v-for="(v,arm) in report.arms" :key="arm" class="metric">
              <strong>{{ arm }} · n={{ v.n }}</strong>
              <small>p50 / p95 · {{ v.p50_ms }} / {{ v.p95_ms }} ms</small>
              <small v-if="v.answers">{{ l('回答通过', 'Answers passed') }} {{ v.answers.passed }}/{{ v.answers.reviewed }}
                · {{ l('引用支持率', 'Citation support') }} {{ percentage(v.answers.supported,v.answers.citations) }}
                · {{ l('事实有据率', 'Grounded facts') }} {{ percentage(v.answers.grounded,v.answers.facts) }}</small>
              <small v-if="v.answers">{{ l('入模证据覆盖率', 'Sent coverage') }} {{ percentage(v.answers.covered_groups,v.answers.sent_groups) }}
                · {{ l('正确拒答率', 'Correct refusals') }} {{ percentage(v.answers.correct_refusals,v.answers.unanswerable) }}
                · {{ l('澄清通过率', 'Clarified') }} {{ percentage(v.answers.clarified,v.answers.needs_clarification) }}
                · {{ l('误拒答率', 'False refusals') }} {{ percentage(v.answers.false_refusals,v.answers.answerable) }}</small>
            </div>
          </div>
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
          <p v-if="report.answers && (!report.arms || current?.purpose !== 'compare')">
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
              <tbody><tr v-for="p in pairs" :key="p.test_id + p.repeat" :class="{danger:p.regression}">
                <td><button class="link" :disabled="busy" @click="compare(p)">{{ questions[p.test_id] || p.test_id.slice(0,8) }} · v{{ p.rev }} · #{{ p.repeat }}</button> {{ p.required ? '*' : '' }}</td>
                <td>{{ p.cohort }} · {{ p.severity }}</td><td>{{ p.baseline }}</td><td v-if="p.candidate">{{ p.candidate }}</td>
              </tr></tbody>
            </table>
          </div>
        </template>
      </template>
    </section>
    <section v-if="items.length || filtered?.length" class="qs-card qs-stack">
      <div class="qs-title">
        <h2>{{ l('逐题核验', 'Review individual results') }}</h2>
        <button v-if="filtered" @click="filtered = selected = detail = undefined">{{ l('清除筛选', 'Clear filter') }}</button>
      </div>
      <p v-if="filtered && !blind && divergence" class="qs-note">{{ l('首个观测到的排名或输出差异', 'First observed ranking or output difference') }} · {{ divergence }}</p>
      <div :class="filtered && !blind ? 'qs-split' : 'qs-list'">
        <button v-for="item in shown" :key="item.id" class="qs-tile" :class="{active:selected?.id === item.id}" :disabled="busy || !item.result" @click="select(item)">
          <strong v-if="item.question">{{ item.question }}</strong>
          <span>{{ item.test_id.slice(0,8) }} · v{{ item.test_rev }} · #{{ item.repeat_no }} · {{ blind ? item.id.slice(0,6) : item.arm }} · {{ item.status }} {{ item.error_code }}</span>
          <small v-if="item.result && !blind">{{ item.result.score.verdict }} {{ item.result.score.reason }} · K={{ item.result.score.k }} · {{ item.result.elapsed_ms }} ms</small>
          <template v-if="filtered && !blind && item.result">
            <small v-if="item.result.tool">{{ item.result.tool.requested_mode }} → {{ item.result.tool.mode }} · Top {{ item.result.tool.limit }} {{ item.result.tool.fallback }}</small>
            <small>Recall {{ percentage(item.result.score.recall) }} · RR {{ item.result.score.rr?.toFixed(3) }}</small>
            <code v-for="(row,i) in item.result.rows?.slice(0,10)" :key="i">#{{ i+1 }} · {{ row.map(a => a.chunk_id || a.knowledge_id).join(', ') }}</code>
          </template>
        </button>
      </div>
      <button v-if="cursor && !filtered" :disabled="busy" @click="run(more)">{{ l('加载更多结果', 'Load more') }}</button>
      <p v-if="!shown.length" class="qs-muted">{{ l('当前页没有匹配记录。', 'No matches on the loaded pages.') }}</p>
    </section>
    <Review v-if="current && selected && detail" :key="selected.id" :item="selected" :current="current" :detail="detail"
      :blind="blind" @reviewed="run(refresh)" />
  </div>
</template>
