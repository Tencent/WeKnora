<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue'
import type { Pair, Run, ResultItem, TestDetail } from '@/api/quality'
import { pathID, percentage, shortID, useWorkspace } from './workspace'
import { useQualityDict } from './useLabels'
import ConfirmDialog from './ConfirmDialog.vue'
import PassageDrawer from './PassageDrawer.vue'
import Review from './Review.vue'

const props = defineProps<{ id: string }>()
const emit = defineEmits<{ started: [id: string] }>()
const { kb, busy, error, label: l, run, read, list, send, signal, invalidate, docName } = useWorkspace()
const d = useQualityDict()

const base = '/runs/' + pathID(props.id)
const current = ref<Run>()
const counts = ref<Record<string, number>>({})
const report = computed(() => current.value?.report)
const items = ref<ResultItem[]>([])
const cursor = ref('')
const selected = ref<ResultItem>()
const detail = ref<TestDetail>()
const questions = ref<Record<string, string>>({})
const filtered = ref<ResultItem[]>()
const focus = ref('all')
const confirmOp = ref<'cancel' | 'retry' | ''>('')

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
    .sort((a, b) => order.indexOf(category(a)) - order.indexOf(category(b)))
})
const divergence = computed(() => {
  const [a, b] = filtered.value || []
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
const active = computed(() => ['queued', 'running', 'cancelling'].includes(current.value?.status || ''))
const shown = computed(() => {
  const rows = filtered.value ?? items.value
  return blind.value ? rows.slice().sort((a, b) => a.id.localeCompare(b.id)) : rows
})

function rankDelta(armKey: string, metric: 'hit' | 'recall' | 'mrr' | 'ndcg') {
  const ranking = report.value?.ranking
  if (!ranking || !armKey.startsWith('candidate@')) return null
  const baseRow = ranking['baseline@' + armKey.slice('candidate@'.length)]
  const candRow = ranking[armKey]
  if (!baseRow || !candRow) return null
  const diff = candRow[metric] - baseRow[metric]
  if (Math.abs(diff) < 0.0005) return null
  return diff
}

type AnswerStats = NonNullable<NonNullable<Run['report']>['answers']>
function answerCards(ans: AnswerStats) {
  return [
    { label: l('回答通过率', 'Answers passed'), num: ans.passed, den: ans.reviewed, invert: false },
    { label: l('引用支持率', 'Citation support'), num: ans.supported, den: ans.citations, invert: false },
    { label: l('事实有据率', 'Grounded facts'), num: ans.grounded, den: ans.facts, invert: false },
    { label: l('入模证据覆盖率', 'Sent evidence coverage'), num: ans.covered_groups, den: ans.sent_groups, invert: false },
    { label: l('正确拒答率', 'Correct refusals'), num: ans.correct_refusals, den: ans.unanswerable, invert: false },
    { label: l('澄清通过率', 'Clarified'), num: ans.clarified, den: ans.needs_clarification, invert: false },
    { label: l('误拒答率', 'False refusals'), num: ans.false_refusals, den: ans.answerable, invert: true },
  ]
}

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
  const value = await read<{ run: Run; counts: Record<string, number>; questions?: Record<string, string> }>(base)
  if (signal.aborted) return
  if (value.run.kb_id && value.run.kb_id !== kb.id) {
    invalidate(404)
    return
  }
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
function execControl() {
  const op = confirmOp.value
  confirmOp.value = ''
  if (!op || !current.value) return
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
      .sort((a, b) => a.arm.localeCompare(b.arm))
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
function closeReview() {
  selected.value = undefined
  detail.value = undefined
}
onMounted(() => run(refresh))
</script>

<template>
  <div class="qs-stack">
    <section class="qs-card qs-stack">
      <div class="qs-title">
        <div class="qs-line">
          <h2>{{ l('运行报告', 'Run report') }}</h2>
          <span v-if="current" class="qs-badge" :class="'qs-badge--' + d.runStatusTone(current.status)">{{ d.runStatus(current.status) }}</span>
          <span v-if="current?.verdict" class="qs-badge" :class="'qs-badge--' + d.verdictTone(current.verdict)">{{ d.verdict(current.verdict) }}</span>
        </div>
        <div class="qs-line">
          <button type="button" class="qs-btn-sm" :disabled="busy" @click="run(refresh)">{{ l('刷新', 'Refresh') }}</button>
          <button v-if="active" type="button" class="qs-btn-sm" :disabled="busy || current?.status === 'cancelling'" @click="confirmOp = 'cancel'">
            {{ l('停止', 'Cancel') }}
          </button>
          <button v-if="current && ['partial', 'cancelled', 'failed'].includes(current.status)" type="button" class="qs-btn-sm"
            :disabled="busy" @click="confirmOp = 'retry'">{{ l('重新运行', 'Retry') }}</button>
        </div>
      </div>

      <p v-if="error" role="alert">{{ error }}</p>

      <template v-if="current">
        <div class="qs-line">
          <span class="qs-badge">{{ d.profile(current.profile) }}</span>
          <span class="qs-badge">{{ d.runMode(current.mode) }}</span>
          <span class="qs-badge qs-badge--info">{{ d.runPurpose(current.purpose) }}</span>
          <span class="qs-mono-pill" :title="current.id">{{ shortID(current.id, 12) }}</span>
        </div>

        <p v-if="current.verdict === 'no_effect'" class="qs-note">
          {{ l('两份生效配置完全相同，未发起模型调用。请检查限定范围、重排开关与覆写参数。', 'Configurations are identical after overrides; execution skipped.') }}
        </p>
        <p v-else-if="current.status === 'revoked'" class="qs-note qs-note--warn">
          {{ l('关联用户分享已撤回，该运行报告已失效。', 'Linked submission was withdrawn.') }}
        </p>
        <div v-else-if="Object.keys(counts).length" class="qs-line" role="status">
          <span v-for="(n, key) in counts" :key="key" class="qs-badge" :class="'qs-badge--' + d.runStatusTone(String(key))">
            {{ d.runStatus(String(key)) }} {{ n }}
          </span>
        </div>

        <p v-if="!current.manifest?.ready" class="qs-note qs-note--warn">
          {{ l('运行时索引尚未就绪，本次结果不能用于修复验收。', 'Index not ready. Results cannot verify a fix.') }}
        </p>

        <div v-if="current.mode === 'quick_answer'" class="qs-note qs-note--info qs-title">
          <span>{{ l('快问回答需逐条人工核验。为减少偏见，界面默认隐藏方案名称与排名。', 'Each answer requires manual review. Arm names and rankings are hidden by default.') }}</span>
          <button type="button" class="qs-btn-sm" @click="reveal = !reveal">
            {{ reveal ? l('恢复盲审隐藏', 'Hide arms') : l('显示方案和指标', 'Reveal arms and metrics') }}
          </button>
        </div>
      </template>

      <template v-if="report">
        <!-- KPI Summary Cards -->
        <div class="qs-grid">
          <div class="qs-metric">
            <small>{{ l('已执行 / 计划', 'Executed / planned') }}</small>
            <span class="qs-metric-val">{{ report.executed }} / {{ report.planned }}</span>
          </div>
          <div class="qs-metric">
            <small>{{ l('有结论 / 待定', 'Judged / inconclusive') }}</small>
            <span class="qs-metric-val">{{ report.judged }} / {{ report.inconclusive }}</span>
          </div>
          <div class="qs-metric">
            <small>{{ l('失败 / 降级', 'Errors / degraded') }}</small>
            <span class="qs-metric-val" :class="report.failures ? 'danger' : ''">{{ report.failures }} / {{ report.degraded }}</span>
          </div>
          <div v-if="!report.arms" class="qs-metric">
            <small>{{ l('延迟 p50 / p95', 'Latency p50 / p95') }}</small>
            <span class="qs-metric-val">{{ report.p50_ms }} / {{ report.p95_ms }} <small>ms</small></span>
          </div>
        </div>

        <template v-if="!blind">
          <!-- Compare gains/regressions summary -->
          <div v-if="current?.purpose === 'compare'" class="qs-note qs-title"
            :class="report.losses > 0 ? 'qs-note--err' : report.gains > 0 ? 'qs-note--ok' : ''">
            <div class="qs-line">
              <strong>{{ l('双方案对照结论：', 'Comparison summary:') }}</strong>
              <span>{{ l('可比配对', 'Comparable') }} {{ report.comparable }}</span>
              <span class="qs-badge qs-badge--ok">{{ l('改善', 'Gains') }} +{{ report.gains }}</span>
              <span class="qs-badge" :class="report.losses ? 'qs-badge--err' : 'qs-badge--neutral'">{{ l('退化', 'Regressions') }} -{{ report.losses }}</span>
            </div>
          </div>

          <!-- Per-arm stats -->
          <div v-if="report.arms" class="qs-split">
            <div v-for="(v, armKey) in report.arms" :key="armKey" class="qs-tile qs-stack-sm">
              <div class="qs-title">
                <strong>{{ d.arm(String(armKey)) }}</strong>
                <span class="qs-badge">n={{ v.n }} · p50/p95 {{ v.p50_ms }}/{{ v.p95_ms }} ms</span>
              </div>
              <div v-if="v.answers" class="qs-grid">
                <div v-for="card in answerCards(v.answers)" :key="card.label" class="qs-metric">
                  <small>{{ card.label }}</small>
                  <strong>{{ card.den ? percentage(card.num, card.den) : '—' }}</strong>
                  <small>{{ card.num }} / {{ card.den }}</small>
                  <div v-if="card.den" class="qs-bar" :class="card.invert && card.num > 0 ? 'qs-bar--err' : ''">
                    <i :style="{ width: Math.min(100, (100 * card.num) / card.den) + '%' }" />
                  </div>
                </div>
              </div>
            </div>
          </div>

          <!-- Ranking table with delta -->
          <div v-if="Object.keys(report.ranking || {}).length" class="qs-scroll">
            <table>
              <thead>
                <tr>
                  <th>{{ l('方案 @K', 'Arm @K') }}</th>
                  <th>n</th>
                  <th>Hit</th>
                  <th>Recall</th>
                  <th>MRR</th>
                  <th>nDCG</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="(v, key) in report.ranking" :key="key">
                  <td class="qs-nowrap"><strong>{{ d.armAtK(String(key)) }}</strong></td>
                  <td>{{ v.n }}</td>
                  <td class="qs-nowrap">
                    {{ percentage(v.hit) }}
                    <span v-if="rankDelta(String(key), 'hit') != null" class="qs-delta"
                      :class="rankDelta(String(key), 'hit')! > 0 ? 'qs-delta--up' : 'qs-delta--down'">
                      {{ rankDelta(String(key), 'hit')! > 0 ? '+' : '' }}{{ (rankDelta(String(key), 'hit')! * 100).toFixed(1) }}%
                    </span>
                  </td>
                  <td class="qs-nowrap">
                    {{ percentage(v.recall) }}
                    <span v-if="rankDelta(String(key), 'recall') != null" class="qs-delta"
                      :class="rankDelta(String(key), 'recall')! > 0 ? 'qs-delta--up' : 'qs-delta--down'">
                      {{ rankDelta(String(key), 'recall')! > 0 ? '+' : '' }}{{ (rankDelta(String(key), 'recall')! * 100).toFixed(1) }}%
                    </span>
                  </td>
                  <td class="qs-nowrap">
                    {{ v.mrr.toFixed(3) }}
                    <span v-if="rankDelta(String(key), 'mrr') != null" class="qs-delta"
                      :class="rankDelta(String(key), 'mrr')! > 0 ? 'qs-delta--up' : 'qs-delta--down'">
                      {{ rankDelta(String(key), 'mrr')! > 0 ? '+' : '' }}{{ rankDelta(String(key), 'mrr')!.toFixed(3) }}
                    </span>
                  </td>
                  <td class="qs-nowrap">
                    {{ v.ndcg.toFixed(3) }}
                    <span v-if="rankDelta(String(key), 'ndcg') != null" class="qs-delta"
                      :class="rankDelta(String(key), 'ndcg')! > 0 ? 'qs-delta--up' : 'qs-delta--down'">
                      {{ rankDelta(String(key), 'ndcg')! > 0 ? '+' : '' }}{{ rankDelta(String(key), 'ndcg')!.toFixed(3) }}
                    </span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>

          <!-- Answer metrics structured grid -->
          <div v-if="report.answers && (!report.arms || current?.purpose !== 'compare')" class="qs-grid">
            <div v-for="card in answerCards(report.answers)" :key="card.label" class="qs-metric">
              <small>{{ card.label }}</small>
              <span class="qs-metric-val">{{ card.den ? percentage(card.num, card.den) : '—' }}</span>
              <span class="qs-metric-sub">{{ card.num }} / {{ card.den }}</span>
              <div v-if="card.den" class="qs-bar" :class="card.invert && card.num > 0 ? 'qs-bar--err' : ''">
                <i :style="{ width: Math.min(100, (100 * card.num) / card.den) + '%' }" />
              </div>
            </div>
          </div>

          <!-- Facet filters + Pairs table -->
          <div class="qs-facets" role="group" :aria-label="l('筛选题目结论', 'Filter pairs')">
            <button v-for="[key, title] in facets" :key="key" type="button" class="qs-facet"
              :class="{ active: focus === key }" @click="focus = key">
              <span>{{ title }}</span>
              <span class="qs-facet-count">{{ (report.pairs || []).filter(v => key === 'all' || category(v) === key).length }}</span>
            </button>
          </div>

          <div class="qs-scroll">
            <table>
              <thead>
                <tr>
                  <th>{{ l('回归题目 · 版本 · 次数', 'Test · rev · repeat') }}</th>
                  <th>{{ l('样本集 / 严重度', 'Cohort / severity') }}</th>
                  <th>{{ d.arm('baseline') }}</th>
                  <th v-if="current?.candidate">{{ d.arm('candidate') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="p in pairs" :key="p.test_id + p.repeat" :class="{ 'qs-row-regression': p.regression }">
                  <td class="qs-cell-wrap">
                    <button type="button" class="link" :disabled="busy" @click="compare(p)">
                      {{ questions[p.test_id] || shortID(p.test_id) }} · v{{ p.rev }} · #{{ p.repeat }}
                    </button>
                    <span v-if="p.required" class="qs-badge qs-badge--warn" style="margin-left:6px">{{ l('必测', 'Required') }}</span>
                  </td>
                  <td class="qs-nowrap">
                    <span class="qs-badge" :class="'qs-badge--' + d.cohortTone(p.cohort)">{{ d.cohort(p.cohort) }}</span>
                    <span class="qs-badge" :class="'qs-badge--' + d.severityTone(p.severity)" style="margin-left:4px">{{ d.severity(p.severity) }}</span>
                  </td>
                  <td class="qs-nowrap">
                    <span class="qs-badge" :class="'qs-badge--' + d.verdictTone(p.baseline)">{{ d.verdict(p.baseline) }}</span>
                  </td>
                  <td v-if="p.candidate" class="qs-nowrap">
                    <span class="qs-badge" :class="'qs-badge--' + d.verdictTone(p.candidate)">{{ d.verdict(p.candidate) }}</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </template>
      </template>

      <details v-if="current && !blind">
        <summary>{{ l('查看生效配置与语料指纹', 'Effective settings & corpus fingerprint') }}</summary>
        <div class="qs-stack-sm">
          <small>{{ current.manifest?.consistency }} · {{ current.manifest?.hash }}</small>
          <pre class="quote">{{ JSON.stringify({ baseline: current.baseline, candidate: current.candidate }, null, 2) }}</pre>
        </div>
      </details>
    </section>

    <!-- Individual results section (click opens Review drawer) -->
    <section v-if="items.length || filtered?.length" class="qs-card qs-stack">
      <div class="qs-title">
        <div class="qs-line">
          <h2>{{ l('逐题核验', 'Review individual results') }}</h2>
          <span class="qs-badge">{{ shown.length }}</span>
        </div>
        <button v-if="filtered" type="button" class="qs-btn-sm" @click="filtered = selected = detail = undefined">
          {{ l('返回全部题目', 'Show all results') }}
        </button>
      </div>
      <p v-if="filtered && !blind && divergence" class="qs-note qs-note--info">
        {{ l('首个出现排名或输出差异的阶段：', 'First diverging stage: ') }}<strong>{{ d.stage(divergence) }}</strong>
        <span class="qs-mono-pill">{{ divergence }}</span>
      </p>
      <div :class="filtered && !blind ? 'qs-split' : 'qs-list'">
        <button v-for="item in shown" :key="item.id" type="button" class="qs-tile"
          :class="{ active: selected?.id === item.id }" :disabled="busy || !item.result" @click="select(item)">
          <strong v-if="item.question" class="qs-tile-title">{{ item.question }}</strong>
          <div class="qs-line">
            <span class="qs-badge" :class="blind ? 'qs-badge--neutral' : (item.arm === 'candidate' ? 'qs-badge--brand' : 'qs-badge--neutral')">
              {{ blind ? shortID(item.id, 6) : d.arm(item.arm) }}
            </span>
            <span class="qs-badge" :class="'qs-badge--' + d.runStatusTone(item.status)">{{ d.runStatus(item.status) }}</span>
            <span v-if="item.result && !blind" class="qs-badge" :class="'qs-badge--' + d.verdictTone(item.result.score.verdict)">
              {{ d.verdict(item.result.score.verdict) }}
            </span>
            <span v-if="item.error_code" class="qs-badge qs-badge--err">{{ item.error_code }}</span>
          </div>
          <small>
            {{ shortID(item.test_id) }} · v{{ item.test_rev }} · #{{ item.repeat_no }}
            <template v-if="item.result && !blind">
              · K={{ item.result.score.k }}
              <template v-if="item.result.elapsed_ms != null"> · {{ item.result.elapsed_ms }} ms</template>
              <template v-if="item.result.score.reason"> · {{ d.dropReason(item.result.score.reason) }}</template>
            </template>
          </small>
          <template v-if="filtered && !blind && item.result">
            <small v-if="item.result.tool">
              {{ d.toolMode(item.result.tool.requested_mode) }} → {{ d.toolMode(item.result.tool.mode) }} · Top {{ item.result.tool.limit }} {{ item.result.tool.fallback }}
            </small>
            <small>Recall {{ percentage(item.result.score.recall) }} · RR {{ item.result.score.rr?.toFixed(3) }}</small>
            <div v-for="(row, i) in item.result.rows?.slice(0, 10)" :key="i" class="qs-line">
              <code>#{{ i + 1 }} · {{ row.map(a => a.chunk_id || a.knowledge_id).join(', ') }}</code>
              <small v-if="row[0]?.knowledge_id">({{ docName(row[0].knowledge_id) }})</small>
            </div>
          </template>
        </button>
      </div>
      <button v-if="cursor && !filtered" type="button" class="qs-btn-sm" :disabled="busy" @click="run(more)">
        {{ l('加载更多结果', 'Load more') }}
      </button>
      <p v-if="!shown.length" class="qs-muted">{{ l('当前页没有匹配记录。', 'No matches on the loaded pages.') }}</p>
    </section>

    <PassageDrawer :open="Boolean(current && selected && detail)" wide
      :title="detail?.snapshot.spec.question || l('逐题核验详情', 'Item review')"
      :subtitle="selected ? `${blind ? shortID(selected.id, 6) : d.arm(selected.arm)} · v${selected.test_rev} · #${selected.repeat_no}` : ''"
      @close="closeReview">
      <Review v-if="current && selected && detail" :key="selected.id" :item="selected" :current="current" :detail="detail"
        :blind="blind" @reviewed="run(refresh)" />
    </PassageDrawer>

    <ConfirmDialog :open="Boolean(confirmOp)"
      :title="confirmOp === 'cancel' ? l('停止本次运行', 'Stop run') : l('重新运行全部题目', 'Retry run')"
      :message="confirmOp === 'cancel' ? l('确定停止当前正在执行的评测任务？已完成的结果仍会保留。', 'Stop the active run? Completed items will be kept.') : l('将使用相同配置创建一次新的评测运行并执行全部题目，确定继续吗？', 'Create a new run with the same configuration for all tests?')"
      :confirm-label="confirmOp === 'cancel' ? l('确认停止', 'Stop') : l('确认重试', 'Retry')"
      :danger="confirmOp === 'cancel'"
      @confirm="execControl" @cancel="confirmOp = ''" />
  </div>
</template>
