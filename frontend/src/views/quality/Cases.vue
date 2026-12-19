<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { listModels, type ModelConfig } from '@/api/model'
import { statusOf, type Anchor, type Detail, type Incident, type Member, type Proposal, type RepairView, type Test, type TestDetail } from '@/api/quality'
import { diagnostics, levels, pathID, shortID, useWorkspace } from './workspace'
import { reasons, useQualityDict } from './useLabels'
import ConfirmDialog, { type DiffBlock } from './ConfirmDialog.vue'
import EvidencePicker from './EvidencePicker.vue'
import TraceView from './TraceView.vue'

const { kb, open, seed, user, busy, error, label: l, run, list, read, send, features, docName, syncQuery, invalidate, signal } = useWorkspace()
const d = useQualityDict()

const sampling = ref({ mode: 'off', version: 0 })
const filters = reactive({ status: '', severity: '', symptom: '', diagnosis: '', source: '', assignee_id: '' })
const cases = ref<Incident[]>([])
const cursor = ref('')
const detail = ref<Detail>()
const evidence = ref<Detail>()
const repairs = ref<RepairView[]>([])
const tests = ref<Test[]>([])
const testCursor = ref('')
const models = ref<ModelConfig[]>([])
const modelsLoaded = ref(false)

const testById = computed(() => new Map(tests.value.map(t => [t.id, t])))

async function addTests(caseID = '', cur = '') {
  const page = await list<Test>('/tests', { case_id: caseID }, cur)
  const used = new Set(tests.value.map(t => t.id))
  tests.value.push(...page.rows.filter(t => t.state === 'approved' && !used.has(t.id)))
  if (!caseID) testCursor.value = page.next || ''
  return page.next
}
function loadMoreTests() {
  void run(async () => { await addTests('', testCursor.value) })
}
function ensureModels() {
  if (modelsLoaded.value || !features.drafts) return
  modelsLoaded.value = true
  void listModels()
    .then(rows => { if (!signal.aborted) models.value = rows })
    .catch(e => {
      if (signal.aborted) return
      if ([401, 403].includes(statusOf(e))) invalidate(statusOf(e))
      else modelsLoaded.value = false
    })
}

const chatModels = computed(() => models.value.filter(m => m.type === 'KnowledgeQA'))
const incident = computed(() => detail.value?.case)
const edit = reactive({ diagnosis: '', severity: '', assignee_id: '', expected: [] as Anchor[] })
const doc = ref('')
const chunk = ref('')
const proposal = ref<Proposal>(blankProposal())
const model = ref('')
const related = ref<string[]>([])
const dismissReason = ref('invalid')
const duplicate = ref('')

// Confirm modal state (replaces native window.confirm)
const confirmState = ref<{
  open: boolean
  title: string
  message: string
  confirmLabel?: string
  danger?: boolean
  diffs?: DiffBlock[]
  action?: () => Promise<void>
}>({ open: false, title: '', message: '' })

function askConfirm(opts: Omit<typeof confirmState.value, 'open'>) {
  confirmState.value = { open: true, ...opts }
}
function closeConfirm() {
  confirmState.value = { open: false, title: '', message: '' }
}
function runConfirm() {
  const fn = confirmState.value.action
  closeConfirm()
  if (fn) void run(fn)
}

const workflowSteps = ['open', 'triaged', 'fixing', 'verifying', 'resolved'] as const
const stepIndex = computed(() => workflowSteps.indexOf((incident.value?.status || '') as typeof workflowSteps[number]))

const next: Record<string, string[]> = {
  open: ['triaged', 'dismissed'], triaged: ['fixing', 'dismissed'], fixing: ['dismissed'],
  verifying: ['fixing'], resolved: ['open'], dismissed: ['open'],
}
const actions: Record<string, string[]> = {
  draft: ['reviewed', 'rejected', 'stale'], reviewed: ['applied', 'rejected', 'stale'],
  applying: ['applied', 'failed', 'stale'], applied: ['verified', 'failed', 'reverted', 'stale'], verified: ['reverted', 'stale'],
}
const samplingOptions = computed(() => [
  ['off', l('关闭采集', 'Off')],
  ['summary', l('仅摘要 (7天)', 'Summary (7d)')],
  ['sampled', l('抽样详情 5% (24h)', 'Sampled 5% (24h)')],
] as const)

function blankProposal(): Proposal {
  return { kind: 'chunk', target_ref: '', text: '', evidence: [], required_tests: [] }
}
function name(symptom: string) {
  return d.symptom(symptom)
}
async function inbox(more = false) {
  if (!more) { cases.value = []; detail.value = undefined; evidence.value = undefined }
  const page = await list<Incident>('/cases', { ...filters }, more ? cursor.value : '')
  cases.value.push(...page.rows)
  cursor.value = page.next || ''
}
function path(id: string) { return '/cases/' + pathID(id) }
async function show(id: string) {
  closeConfirm()
  detail.value = undefined
  evidence.value = undefined
  repairs.value = []
  tests.value = []
  testCursor.value = ''
  related.value = []
  proposal.value = blankProposal()
  doc.value = chunk.value = duplicate.value = ''
  const value = await read<Detail>(path(id))
  const row = value.case
  if (row.kb_id && row.kb_id !== kb.id) {
    invalidate(404)
    return
  }
  Object.assign(edit, { diagnosis: row.diagnosis || 'insufficient', severity: row.severity, assignee_id: row.assignee_id || user, expected: [...(row.expected ?? [])] })
  detail.value = value
  syncQuery({ tab: 'cases', case: id })
  const pos = cases.value.findIndex(v => v.id === id)
  if (pos >= 0) cases.value[pos] = { ...cases.value[pos], ...row }
  if (features.evaluation) {
    repairs.value = await read<RepairView[]>(path(id) + '/repairs')
    if (row.status === 'fixing') {
      ensureModels()
      let after: string | undefined
      do { after = await addTests(id, after) } while (after)
      await addTests()
      related.value = tests.value.filter(t => t.case_id === id).map(t => t.id)
    }
  }
}
onMounted(() => run(async () => {
  sampling.value = await read('/sampling')
  await inbox()
  const initialId = seed.incident?.id || seed.caseId
  if (initialId) await show(initialId)
}))
function sample(mode: string) {
  if (mode === sampling.value.mode) return
  void run(async () => {
    await send('/sampling', { mode }, sampling.value.version, 'put')
    sampling.value = await read('/sampling')
  })
}
function save() {
  const c = incident.value!
  void run(async () => {
    await send(path(c.id), edit, c.version, 'patch')
    await show(c.id)
  })
}
function move(to: string, refID = '') {
  const c = incident.value!
  const reason = to === 'open' ? 'reopen' : to === 'dismissed' ? dismissReason.value : ''
  void run(async () => {
    await send(path(c.id) + '/transitions', { to, reason, ref_id: reason === 'duplicate' ? duplicate.value : refID }, c.version)
    await show(c.id)
  })
}
function addAnchor() {
  if (!doc.value.trim()) return
  edit.expected.push({ knowledge_id: doc.value.trim(), chunk_id: chunk.value.trim() || undefined })
  chunk.value = doc.value = ''
}
function propose(suggest = false) {
  const c = incident.value!
  void run(async () => {
    if (suggest) {
      proposal.value = await send<Proposal>(path(c.id) + '/drafts', {
        kind: proposal.value.kind, target_ref: proposal.value.target_ref,
        evidence: c.expected || [], model_id: model.value,
      })
      return
    }
    const required = tests.value.filter(v => related.value.includes(v.id))
      .map(v => ({ test_id: v.id, rev: v.current_rev, required: true }))
    await send(path(c.id) + '/repairs', { ...proposal.value, evidence: c.expected || [], required_tests: required }, c.version)
    await show(c.id)
  })
}

function formatEvidenceSet(ev: { all_of?: { any_of: Anchor[] }[] }) {
  const groups = ev.all_of || []
  if (!groups.length) return l('无期望证据', 'No expected evidence')
  return groups.map((g, gi) =>
    `${l('证据组', 'Group')} ${gi + 1}: ` +
    g.any_of.map(a => `${docName(a.knowledge_id)}${a.chunk_id ? ' / ' + shortID(a.chunk_id, 12) : ''}${a.revision != null ? ' (v' + a.revision + ')' : ''}`).join(' | '),
  ).join('\n')
}

function reapprove(v: RepairView, member: Member) {
  void run(async () => {
    const url = '/tests/' + pathID(member.test_id)
    const [pinned, latest] = await Promise.all([
      read<TestDetail>(url + '?rev=' + member.rev), read<TestDetail>(url),
    ])
    if (latest.snapshot.rev <= member.rev) {
      error.value = l('请先在回归评测中打开该题，更新证据并保存新版本后再核准。', 'Edit the evidence and save a new revision in Evaluations first.')
      return
    }
    askConfirm({
      title: l('核准新证据版本', 'Reapprove updated evidence'),
      message: l('核实新证据后将解除旧复测关联，需重新保存套件并运行复测。', 'Approving new evidence unlinks prior verification. Update the suite and verify again.'),
      confirmLabel: l('确认核准', 'Approve evidence'),
      diffs: [{
        label: `${latest.snapshot.spec.question} (v${member.rev} → v${latest.snapshot.rev})`,
        before: formatEvidenceSet(pinned.snapshot.spec.expect.evidence),
        after: formatEvidenceSet(latest.snapshot.spec.expect.evidence),
      }],
      action: async () => {
        await send('/repairs/' + pathID(v.repair.id) + '/transitions', {
          to: 'relabel', revision: v.current.revision, relabel: { ...member, required: true, rev: latest.snapshot.rev },
        }, v.repair.version)
        await show(incident.value!.id)
      },
    })
  })
}

function transition(r: RepairView, to: string) {
  const exec = async () => {
    const current = { revision: r.current.revision }
    const base = '/repairs/' + pathID(r.repair.id)
    if (to === 'apply') await send(base + '/apply', current, r.repair.version)
    else await send(base + '/transitions', { ...current, to }, r.repair.version)
    await show(incident.value!.id)
  }
  if (to === 'reverify') {
    askConfirm({
      title: l('解除当前验证并重新复测', 'Reopen for verification'),
      message: l('将清除当前验证结论并把关联案例退回验证阶段，确定继续吗？', 'This clears the current verification and reopens the linked case. Continue?'),
      confirmLabel: l('确认解除', 'Reopen'),
      danger: true,
      action: exec,
    })
    return
  }
  if (to === 'apply') {
    askConfirm({
      title: l('写入已审批的知识修改', 'Apply approved edit'),
      message: l('确认将以下已审批差异写入当前知识库？写入后请等待索引完成再发起复测。', 'Write the approved change below to this knowledge base? Wait for indexing before verification.'),
      confirmLabel: l('确认写入', 'Apply edit'),
      diffs: r.repair.draft ? [{
        label: `${d.repairKind(r.repair.kind)} · ${docName(r.repair.target_ref)}`,
        before: r.repair.draft.original,
        after: r.repair.draft.text,
      }] : undefined,
      action: exec,
    })
    return
  }
  void run(exec)
}
</script>

<template>
  <div class="qs-stack">
    <div class="qs-card qs-title">
      <div class="qs-stack-sm">
        <h2>{{ l('空间诊断采集', 'Workspace diagnostics') }}</h2>
        <small>{{ l('摘要保留 7 天；抽样模式额外记录约 5% 的完整检索路径（保留 24 小时），开启前需配置指纹密钥。', 'Summaries last 7 days; sampled mode retains ~5% full traces for 24 hours. A fingerprint key is required.') }}</small>
      </div>
      <div class="qs-segmented" role="group" :aria-label="l('空间采集模式', 'Collection mode')">
        <button v-for="[modeVal, modeLabel] in samplingOptions" :key="modeVal" type="button"
          :disabled="busy" :class="{ active: sampling.mode === modeVal }" @click="sample(modeVal)">
          {{ modeLabel }}
        </button>
      </div>
    </div>

    <p v-if="error" role="alert">{{ error }}</p>

    <div class="qs-layout">
      <aside class="qs-card qs-stack">
        <div class="qs-title">
          <div class="qs-line">
            <h2>{{ l('案例池', 'Shared cases') }}</h2>
            <span class="qs-badge">{{ cases.length }}</span>
          </div>
          <button type="button" class="qs-btn-sm" :disabled="busy" @click="run(() => inbox())">{{ l('刷新', 'Refresh') }}</button>
        </div>
        <form class="qs-stack-sm" @submit.prevent="run(() => inbox())">
          <div class="qs-split">
            <select v-model="filters.status" :aria-label="l('状态', 'Status')">
              <option value="">{{ l('全部状态', 'All states') }}</option>
              <option v-for="s in Object.keys(next)" :key="s" :value="s">{{ d.caseStatus(s) }}</option>
            </select>
            <select v-model="filters.symptom" :aria-label="l('现象', 'Symptom')">
              <option value="">{{ l('全部现象', 'All symptoms') }}</option>
              <option v-for="(_, key) in reasons" :key="key" :value="key">{{ name(key) }}</option>
            </select>
          </div>
          <details>
            <summary>{{ l('更多筛选条件', 'More filters') }}</summary>
            <div class="qs-grid">
              <select v-model="filters.severity" :aria-label="l('严重度', 'Severity')">
                <option value="">{{ l('全部严重度', 'All severities') }}</option>
                <option v-for="opt in levels" :key="opt" :value="opt">{{ d.severity(opt) }}</option>
              </select>
              <select v-model="filters.diagnosis" :aria-label="l('根因', 'Diagnosis')">
                <option value="">{{ l('全部根因', 'All diagnoses') }}</option>
                <option v-for="opt in diagnostics" :key="opt" :value="opt">{{ d.diagnosis(opt) }}</option>
              </select>
              <select v-model="filters.source" :aria-label="l('诊断来源', 'Diagnostics')">
                <option value="">{{ l('全部诊断类型', 'All diagnostics') }}</option>
                <option value="detail">{{ d.projectionState('detail') }}</option>
                <option value="summary">{{ d.projectionState('summary') }}</option>
                <option value="manual_no_trace">{{ d.projectionState('manual_no_trace') }}</option>
              </select>
              <input v-model="filters.assignee_id" :placeholder="l('负责人 ID', 'Assignee ID')" />
            </div>
          </details>
          <button type="submit" :disabled="busy">{{ l('应用筛选', 'Filter') }}</button>
        </form>

        <div v-if="cases.length" class="qs-list">
          <button v-for="row in cases" :key="row.id" type="button"
            :class="['qs-tile', { active: row.id === incident?.id }]" :disabled="busy" @click="run(() => show(row.id))">
            <span class="qs-tile-title">{{ row.question || name(row.symptom) }}</span>
            <div class="qs-line">
              <span class="qs-badge" :class="'qs-badge--' + d.caseStatusTone(row.status)">{{ d.caseStatus(row.status) }}</span>
              <span class="qs-badge" :class="'qs-badge--' + d.severityTone(row.severity)">{{ d.severity(row.severity) }}</span>
              <span class="qs-badge">{{ name(row.symptom) }}</span>
            </div>
            <div class="qs-title">
              <small>{{ new Date(row.updated_at).toLocaleString() }}</small>
              <code>{{ shortID(row.id) }}</code>
            </div>
          </button>
        </div>
        <button v-if="cursor" type="button" :disabled="busy" @click="run(() => inbox(true))">{{ l('加载更多', 'Load more') }}</button>
        <p v-else-if="!cases.length" class="qs-muted">{{ busy ? l('加载中…', 'Loading…') : l('当前条件下暂无已分享案例。', 'No matching shared cases.') }}</p>
      </aside>

      <div v-if="!detail || !incident" class="qs-empty qs-card">
        <h2>{{ l('从用户主动分享的问题开始排障', 'Start with a shared question') }}</h2>
        <p>{{ l('在左侧选择一条案例查看用户提交的问题摘录与诊断轨迹。未勾选分享的个人评价默认保持私有，不会出现在这里。', 'Choose a case to inspect submitted excerpts and shared diagnostics. Private votes never appear here.') }}</p>
      </div>

      <div v-else class="qs-stack">
        <!-- Workflow header & submission card -->
        <section class="qs-stack qs-card">
          <div class="qs-title">
            <div class="qs-line">
              <h2>{{ name(incident.symptom) }}</h2>
              <span class="qs-badge" :class="'qs-badge--' + d.caseStatusTone(incident.status)">{{ d.caseStatus(incident.status) }}</span>
              <span class="qs-badge" :class="'qs-badge--' + d.severityTone(incident.severity)">{{ d.severity(incident.severity) }}</span>
            </div>
            <span class="qs-mono-pill">{{ shortID(incident.id) }} · v{{ incident.version }}</span>
          </div>

          <div v-if="stepIndex >= 0" class="qs-stepper" :aria-label="l('处理进度', 'Workflow progress')">
            <template v-for="(step, idx) in workflowSteps" :key="step">
              <span v-if="idx > 0" class="qs-step-line" aria-hidden="true" />
              <span class="qs-step" :class="{ done: idx < stepIndex, current: idx === stepIndex }">
                <span class="qs-step-dot">{{ idx < stepIndex ? '✓' : idx + 1 }}</span>
                <span>{{ d.caseStatus(step) }}</span>
              </span>
            </template>
          </div>

          <div v-for="source in detail.sources" :key="source.id" class="qs-stack-sm section">
            <div class="qs-title">
              <span class="qs-badge" :class="'qs-badge--' + d.projectionStateTone(source.projection_state)">
                {{ d.projectionState(source.projection_state) }}
              </span>
              <small>{{ l('分享到期：', 'Expires: ') }}{{ new Date(source.expires_at).toLocaleDateString() }}</small>
            </div>
            <div class="quote">{{ source.submission?.question }}</div>
            <p v-if="source.submission?.answer"><strong>{{ l('答复摘录：', 'Answer excerpt: ') }}</strong>{{ source.submission.answer }}</p>
            <p v-if="source.submission?.comment"><strong>{{ l('用户说明：', 'User note: ') }}</strong>{{ source.submission.comment }}</p>
            <div class="qs-line">
              <button type="button" @click="open('probe', { question: source.submission?.question, anchor: incident.expected?.[0], incident, source: source.id })">
                {{ l('用当前配置重跑', 'Try current settings') }}
              </button>
              <button v-if="features.evaluation" type="button" class="primary"
                @click="open('runs', { question: source.submission?.question, anchor: incident.expected?.[0], incident, source: source.id })">
                {{ l('转为回归题', 'Create regression test') }}
              </button>
            </div>
          </div>

          <div class="qs-line">
            <button type="button" :disabled="busy" @click="run(async () => { evidence = await read(path(incident!.id) + '/evidence') })">
              {{ l('查看已分享的历史诊断', 'Show shared historical evidence') }}
            </button>
          </div>
          <template v-for="source in evidence?.sources" :key="source.id">
            <small v-if="!source.projection?.length">{{ l('无可见历史诊断', 'No visible historical evidence') }} · {{ d.projectionState(source.projection_state) }}</small>
            <small v-if="source.projection?.length">{{ l('历史诊断 · 仅展示当时获准分享的检索阶段', 'Historical diagnostics · shared stages only') }}</small>
            <TraceView v-for="(snap, i) in source.projection" :key="i" :trace="snap" />
          </template>
        </section>

        <!-- Triage section -->
        <section class="qs-card qs-stack">
          <h2>{{ l('问题分诊', 'Triage') }}</h2>
          <template v-if="['open', 'triaged', 'fixing'].includes(incident.status)">
            <div class="qs-grid">
              <label>{{ l('根因归类', 'Diagnosis') }}
                <select v-model="edit.diagnosis">
                  <option v-for="v in diagnostics" :key="v" :value="v">{{ d.diagnosis(v) }}</option>
                </select>
              </label>
              <label>{{ l('严重程度', 'Severity') }}
                <select v-model="edit.severity">
                  <option v-for="v in levels" :key="v" :value="v">{{ d.severity(v) }}</option>
                </select>
              </label>
              <label>{{ l('负责人 ID', 'Assignee ID') }}
                <input v-model="edit.assignee_id" />
              </label>
            </div>
            <h3>{{ l('期望证据', 'Expected sources') }}</h3>
            <EvidencePicker @pick="edit.expected.push($event)" />
            <div v-for="(item, i) in edit.expected" :key="i" class="qs-line">
              <strong>{{ docName(item.knowledge_id) }}</strong>
              <code v-if="item.chunk_id">{{ shortID(item.chunk_id, 12) }}</code>
              <button type="button" class="link" :aria-label="l('移除证据', 'Remove')" @click="edit.expected.splice(i, 1)">×</button>
            </div>
            <div class="qs-line">
              <input v-model="doc" class="qs-grow" :placeholder="l('或手动输入文档 ID', 'Or enter document ID')" />
              <input v-model="chunk" class="qs-grow" :placeholder="l('片段 ID（可选）', 'Chunk ID (optional)')" />
              <button type="button" :disabled="!doc" @click="addAnchor">＋</button>
            </div>
            <div class="qs-line">
              <button type="button" class="primary" :disabled="busy" @click="save">{{ l('保存分诊信息', 'Save triage') }}</button>
            </div>
          </template>

          <div class="qs-line section">
            <template v-if="next[incident.status]?.includes('dismissed')">
              <select v-model="dismissReason" :aria-label="l('忽略原因', 'Dismiss reason')">
                <option value="invalid">{{ l('误报 / 无效反馈', 'Invalid') }}</option>
                <option value="not_knowledge">{{ l('非知识库问题', 'Outside knowledge base') }}</option>
                <option value="duplicate">{{ l('重复案例', 'Duplicate') }}</option>
              </select>
              <input v-if="dismissReason === 'duplicate'" v-model="duplicate" :placeholder="l('关联主案例 ID', 'Duplicate of')" />
            </template>
            <button v-for="key in next[incident.status]" :key="key" type="button"
              :class="key === 'triaged' || key === 'fixing' ? 'primary' : ''" :disabled="busy" @click="move(key)">
              {{ d.caseTransition(key) }}
            </button>
          </div>
          <details>
            <summary>{{ l('处理记录', 'Timeline') }} ({{ detail.timeline.length }})</summary>
            <div class="qs-stack-sm">
              <div v-for="evt in detail.timeline" :key="evt.seq" class="qs-title">
                <div class="qs-line">
                  <span>{{ d.timelineAction(evt.action) }}</span>
                  <span v-if="evt.to_state" class="qs-badge" :class="'qs-badge--' + d.caseStatusTone(evt.to_state)">
                    {{ d.caseStatus(evt.to_state) }}
                  </span>
                  <small v-if="evt.reason_code">{{ evt.reason_code }}</small>
                  <button v-if="evt.action === 'verification_bound' && evt.ref_id && features.evaluation" type="button" class="link"
                    @click="open('runs', { incident, run: evt.ref_id })">
                    {{ l('查看关单报告', 'Closing report') }} ({{ shortID(evt.ref_id) }})
                  </button>
                </div>
                <small>{{ new Date(evt.created_at).toLocaleString() }}</small>
              </div>
            </div>
          </details>
        </section>

        <!-- Repairs & verification section -->
        <section v-if="features.evaluation && (incident.status === 'fixing' || repairs.length)" class="qs-card qs-stack">
          <div class="qs-title">
            <h2>{{ l('修复与复测验收', 'Repair and verify') }}</h2>
            <router-link :to="{ name: 'knowledgeBaseDetail', params: { kbId: kb.id } }">{{ l('打开知识库编辑器', 'Open editor') }} ↗</router-link>
          </div>
          <small>{{ l('先提交并审批修改建议，再编辑原资料或执行条件写；确认新版本与索引就绪后再发起复测。', 'Approve a proposal before editing. Verify the new revision and index state before launching verification.') }}</small>

          <article v-for="v in repairs" :key="v.repair.id" class="section qs-stack-sm">
            <div class="qs-title">
              <div class="qs-line">
                <strong>{{ d.repairKind(v.repair.kind) }}</strong>
                <span class="qs-badge" :class="'qs-badge--' + d.repairStateTone(v.repair.state)">{{ d.repairState(v.repair.state) }}</span>
                <span class="qs-mono-pill">{{ docName(v.repair.target_ref) }}</span>
              </div>
              <span class="qs-badge" :class="v.current.ready ? 'qs-badge--ok' : 'qs-badge--warn'">
                {{ v.current.ready ? l('索引就绪', 'Index ready') : l('索引未就绪', 'Not ready') }}
              </span>
            </div>
            <div v-if="v.repair.draft" class="qs-diff-pair">
              <div v-if="v.repair.draft.original" class="qs-diff qs-diff--del">
                <span class="qs-diff-tag">{{ l('原内容', 'Original') }}</span>
                <pre>{{ v.repair.draft.original }}</pre>
              </div>
              <div class="qs-diff qs-diff--add">
                <span class="qs-diff-tag">{{ l('建议修改', 'Proposed') }}</span>
                <pre>{{ v.repair.draft.text }}</pre>
              </div>
            </div>
            <small v-if="v.repair.draft?.base_rev || v.current.revision">
              {{ l('版本：', 'Revision: ') }}{{ shortID(v.repair.draft?.base_rev, 10) }} → {{ shortID(v.current.revision, 10) }}
            </small>
            <div v-for="m in v.repair.required_tests" :key="m.test_id" class="qs-line">
              <span class="qs-badge qs-badge--info">{{ l('必测题', 'Required') }}</span>
              <span>{{ testById.get(m.test_id)?.question || shortID(m.test_id) }} · v{{ m.rev }}</span>
              <button v-if="v.repair.state === 'applied' && incident.status === 'verifying'" type="button" class="link"
                :disabled="busy" @click="open('runs', { incident, editTest: m.test_id })">{{ l('重新标注', 'Relabel') }}</button>
              <button v-if="v.repair.state === 'applied' && incident.status === 'verifying'" type="button" class="link"
                :disabled="busy" @click="reapprove(v, m)">{{ l('核准新证据版本', 'Reapprove evidence') }}</button>
            </div>
            <div class="qs-line">
              <button v-for="key in actions[v.repair.state]" :key="key" type="button" class="qs-btn-sm" :disabled="busy" @click="transition(v, key)">
                {{ d.repairAction(key) }}
              </button>
              <button v-if="features.apply && v.repair.state === 'reviewed' && v.repair.draft?.original && ['chunk', 'wiki'].includes(v.repair.kind)"
                type="button" class="qs-btn-sm primary" :disabled="busy" @click="transition(v, 'apply')">
                {{ l('写入已审批的修改', 'Apply approved edit') }}
              </button>
              <button v-if="v.repair.state === 'applied' && incident.status === 'fixing'" type="button" class="primary" @click="move('verifying', v.repair.id)">
                {{ l('进入验证', 'Begin verification') }}
              </button>
              <button v-if="v.repair.state === 'applied' && incident.status === 'verifying'" type="button" class="primary"
                @click="open('runs', { repair: v.repair.id, requiredTests: v.repair.required_tests, incident })">
                {{ l('创建复测', 'Verify current version') }}
              </button>
              <button v-if="v.repair.state === 'verified' && ['resolved', 'verifying'].includes(incident.status)"
                type="button" class="qs-btn-sm" :disabled="busy" @click="transition(v, 'reverify')">
                {{ l('解除验证并重新复测', 'Reopen for verification') }}
              </button>
              <button v-if="v.repair.verification_run_id" type="button" class="qs-btn-sm"
                @click="open('runs', { run: v.repair.verification_run_id, incident })">
                {{ l('查看复测报告', 'View report') }}
              </button>
              <button v-if="v.repair.state === 'verified' && incident.status === 'verifying'" type="button" class="primary"
                @click="move('resolved', v.repair.id)">
                {{ l('确认解决', 'Resolve') }}
              </button>
            </div>
          </article>

          <form v-if="incident.status === 'fixing'" class="section qs-stack-sm" @submit.prevent="propose()">
            <h3>{{ l('提交修复建议', 'New repair proposal') }}</h3>
            <div class="qs-grid">
              <label>{{ l('修改对象类型', 'Target kind') }}
                <select v-model="proposal.kind" @change="proposal.target_ref = proposal.kind === 'policy' ? kb.id : ''">
                  <option v-for="key in ['chunk', 'faq', 'wiki', 'document', 'policy']" :key="key" :value="key">{{ d.repairKind(key) }}</option>
                </select>
              </label>
              <label>{{ l('目标资源 ID', 'Target resource ID') }}
                <input required v-model="proposal.target_ref" :placeholder="l('分块 / Wiki / 文档 ID', 'Chunk / Wiki / Document ID')" />
              </label>
            </div>
            <div v-if="features.drafts && ['faq', 'chunk', 'wiki'].includes(proposal.kind)" class="qs-line">
              <select v-model="model" class="qs-grow" :aria-label="l('生成草稿模型', 'Draft model')" @focus="ensureModels">
                <option value="">{{ l('选择草稿生成模型', 'Select chat model for drafting') }}</option>
                <option v-for="m in chatModels" :key="m.id" :value="m.id">{{ m.display_name || m.name }}</option>
              </select>
              <button type="button" :disabled="busy || !model || !proposal.target_ref || !incident.expected?.length" @click="propose(true)">
                {{ l('按已存证据生成草稿', 'Draft from saved evidence') }}
              </button>
            </div>
            <div v-if="proposal.original" class="qs-diff qs-diff--del">
              <span class="qs-diff-tag">{{ l('当前原文', 'Current text') }}</span>
              <pre>{{ proposal.original }}</pre>
            </div>
            <textarea v-model="proposal.text" required maxlength="8000" :placeholder="l('填写修改建议或替换后的正文内容', 'Proposed change or replacement text')" />
            <small>{{ l('选择必测回归题（至少包含一条来自本案例的题目）：', 'Select required tests (must include at least one from this case):') }}</small>
            <div class="qs-list">
              <label v-for="t in tests" :key="t.id" class="check">
                <input type="checkbox" :value="t.id" v-model="related" />
                <span>{{ t.question || shortID(t.id) }}</span>
                <span class="qs-badge">v{{ t.current_rev }}</span>
                <span v-if="t.cohort" class="qs-badge" :class="'qs-badge--' + d.cohortTone(t.cohort)">{{ d.cohort(t.cohort) }}</span>
              </label>
            </div>
            <div class="qs-line">
              <button v-if="testCursor" type="button" class="qs-btn-sm" :disabled="busy" @click="loadMoreTests">{{ l('加载更多对照题', 'Load more controls') }}</button>
              <button type="submit" class="primary" :disabled="busy || !related.length">{{ l('提交审批', 'Submit for approval') }}</button>
            </div>
          </form>
        </section>
      </div>
    </div>

    <ConfirmDialog :open="confirmState.open" :title="confirmState.title" :message="confirmState.message"
      :confirm-label="confirmState.confirmLabel" :danger="confirmState.danger" :diffs="confirmState.diffs"
      @confirm="runConfirm" @cancel="closeConfirm" />
  </div>
</template>
