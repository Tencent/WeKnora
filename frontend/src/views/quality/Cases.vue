<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import type { Anchor, Detail, Incident, Member, Proposal, RepairView, Test, TestDetail } from '@/api/quality'
import { diagnostics, levels, pathID, useWorkspace } from './workspace'
import { reasons } from './useLabels'
import EvidencePicker from './EvidencePicker.vue'
import TraceView from './TraceView.vue'

const { kb, open, seed, user, busy, error, label: l, run, list, read, send, features } = useWorkspace()
const sampling = ref({ mode: 'off', version: 0 })
const filters = reactive({ status: '', severity: '', symptom: '', diagnosis: '', source: '', assignee_id: '' })
const cases = ref<Incident[]>([])
const cursor = ref('')
const detail = ref<Detail>()
const evidence = ref<Detail>()
const repairs = ref<RepairView[]>([])
const tests = ref<Test[]>([])
const testCursor = ref('')
async function addTests(caseID = '', cursor = '') {
  const page = await list<Test>('/tests', { case_id: caseID }, cursor)
  const used = new Set(tests.value.map(t => t.id))
  tests.value.push(...page.rows.filter(t => t.state === 'approved' && !used.has(t.id)))
  if (!caseID) testCursor.value = page.next || ''
  return page.next
}
function loadMoreTests() {
  void run(async () => { await addTests('', testCursor.value) })
}
const incident = computed(() => detail.value?.case)
const edit = reactive({ diagnosis: '', severity: '', assignee_id: '', expected: [] as Anchor[] })
const doc = ref('')
const chunk = ref('')
const proposal = ref<Proposal>(blankProposal())
const model = ref('')
const related = ref<string[]>([])
const dismissReason = ref('invalid')
const duplicate = ref('')
const next: Record<string, string[]> = {
  open: ['triaged', 'dismissed'], triaged: ['fixing', 'dismissed'], fixing: ['dismissed'],
  verifying: ['fixing'], resolved: ['open'], dismissed: ['open'],
}
const actions: Record<string, string[]> = {
  draft: ['reviewed', 'rejected', 'stale'], reviewed: ['applied', 'rejected', 'stale'],
  applying: ['applied', 'failed', 'stale'], applied: ['verified', 'failed', 'reverted', 'stale'], verified: ['reverted','stale'],
}
function blankProposal(): Proposal {
  return { kind: 'chunk', target_ref: '', text: '', evidence: [], required_tests: [] }
}
function name(symptom: string) {
  const pair = reasons[symptom as keyof typeof reasons]
  return pair ? l(pair[0], pair[1]) : symptom
}
async function inbox(more = false) {
  if (!more) { cases.value = []; detail.value = undefined; evidence.value = undefined }
  const page = await list<Incident>('/cases', { ...filters }, more ? cursor.value : '')
  cases.value.push(...page.rows)
  cursor.value = page.next || ''
}
function path(id: string) { return '/cases/' + pathID(id) }
async function show(id: string) {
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
  Object.assign(edit, { diagnosis: row.diagnosis || 'insufficient', severity: row.severity, assignee_id: row.assignee_id || user, expected: [...(row.expected ?? [])] })
  detail.value = value
  const pos = cases.value.findIndex(v => v.id === id)
  if (pos >= 0) cases.value[pos] = row
  if (features.evaluation) {
    repairs.value = await read<RepairView[]>(path(id) + '/repairs')
    if (row.status === 'fixing') {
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
  if (seed.incident) await show(seed.incident.id)
}))
function sample(mode: string) {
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
function reapprove(v: RepairView, member: Member) {
  void run(async () => {
    const url = '/tests/' + pathID(member.test_id)
    const [pinned, latest] = await Promise.all([
      read<TestDetail>(url + '?rev=' + member.rev), read<TestDetail>(url),
    ])
    if (latest.snapshot.rev <= member.rev) {
      error.value = l('先在回归评测中打开该题，仅更新证据并保存新版本。', 'Edit only the evidence and save a new revision in Evaluations first.')
      return
    }
    const diff = [latest.snapshot.spec.question, 'v' + member.rev + ' → v' + latest.snapshot.rev,
      JSON.stringify(pinned.snapshot.spec.expect.evidence), JSON.stringify(latest.snapshot.spec.expect.evidence)]
    if (!window.confirm([l('核实新证据并解除旧复测关联？请重新保存套件并复测。', 'Approve new evidence and unlink prior verification? Update the suite and verify again.'), ...diff].join('\n'))) return
    await send('/repairs/' + pathID(v.repair.id) + '/transitions', {
      to: 'relabel', revision: v.current.revision, relabel: { ...member, required:true, rev:latest.snapshot.rev },
    }, v.repair.version)
    await show(incident.value!.id)
  })
}
function transition(r: RepairView, to: string) {
  if (to === 'reverify' && !window.confirm(l('解除当前验证并重新打开关联案例？', 'Clear the verification and reopen the linked case?'))) return
  if (to === 'apply' && !window.confirm(l('确认把已审批的差异写入当前知识库？发布后请检查索引并登记实际版本。', 'Write the approved change to this knowledge base? Check the index and register the resulting version afterwards.'))) return
  void run(async () => {
    const current = { revision: r.current.revision }
    const base = '/repairs/' + pathID(r.repair.id)
    if (to === 'apply') await send(base + '/apply', current, r.repair.version)
    else await send(base + '/transitions', { ...current, to }, r.repair.version)
    await show(incident.value!.id)
  })
}
</script>

<template>
  <div class="qs-stack">
    <div class="qs-card qs-title">
      <div>
        <h2>{{ l('空间诊断采集', 'Workspace diagnostics') }}</h2>
        <small>{{ l('摘要保留 7 天。抽样模式额外记录约 5% 的详细路径，保留 24 小时。启用前需配置指纹密钥。', 'Summaries last 7 days. Sampled mode also retains about 5% of detailed paths for 24 hours. A fingerprint key is required.') }}</small>
      </div>
      <select :disabled="busy" :value="sampling.mode" :aria-label="l('空间采集', 'Collection')" @change="sample(($event.target as HTMLSelectElement).value)">
        <option value="off">{{ l('关闭', 'Off') }}</option><option value="summary">{{ l('摘要', 'Summary') }}</option>
        <option value="sampled">{{ l('抽样详情', 'Sampled details') }}</option>
      </select>
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <div class="qs-layout">
      <aside class="qs-card qs-stack">
        <div class="qs-title">
          <h2>{{ l('待分诊与历史案例', 'Shared cases') }}</h2>
          <button :disabled="busy" @click="run(() => inbox())">{{ l('刷新', 'Refresh') }}</button>
        </div>
        <form class="qs-stack" @submit.prevent="run(() => inbox())">
          <div class="qs-split">
            <select v-model="filters.status" :aria-label="l('状态', 'Status')"><option value="">{{ l('全部状态', 'All states') }}</option><option v-for="s in Object.keys(next)" :key="s">{{ s }}</option></select>
            <select v-model="filters.symptom" :aria-label="l('现象', 'Symptom')"><option value="">{{ l('全部现象', 'All symptoms') }}</option><option v-for="(_, key) in reasons" :key="key" :value="key">{{ name(key) }}</option></select>
          </div>
          <details>
            <summary>{{ l('更多筛选', 'More filters') }}</summary>
            <div class="qs-grid">
              <select v-for="(values, key) in { severity: levels, diagnosis: diagnostics, source: ['detail','summary','manual_no_trace'] }" :key="key" v-model="filters[key]" :aria-label="key">
                <option value="">{{ key }}</option><option v-for="opt in values" :key="opt">{{ opt }}</option>
              </select>
              <input v-model="filters.assignee_id" :placeholder="l('负责人 ID', 'Assignee ID')" />
            </div>
          </details>
          <button :disabled="busy">{{ l('筛选', 'Filter') }}</button>
        </form>
        <div v-if="cases.length" class="qs-list">
          <button v-for="row in cases" :key="row.id" :class="['qs-tile', { active: row.id === incident?.id }]" :disabled="busy" @click="run(() => show(row.id))">
            <span class="qs-title"><strong>{{ name(row.symptom) }}</strong><span class="qs-badge">{{ row.status }}</span></span>
            <small>{{ row.severity }} · {{ new Date(row.updated_at).toLocaleString() }}</small>
            <code>{{ row.id }}</code>
          </button>
        </div>
        <button v-if="cursor" :disabled="busy" @click="run(() => inbox(true))">{{ l('加载更多', 'Load more') }}</button>
        <p v-else-if="!cases.length" class="qs-muted">{{ busy ? l('加载中…', 'Loading…') : l('没有匹配的已分享案例。', 'No matching shared cases.') }}</p>
      </aside>
      <div v-if="!detail || !incident" class="qs-empty qs-card">
        <h2>{{ l('从用户确认分享的问题开始', 'Start with a shared question') }}</h2>
        <p>{{ l('选择一条案例，查看用户提交的摘录并核对证据。仅评价的消息不会显示在这里。', 'Choose a case to review the submitted excerpts and evidence. Private votes stay out of this list.') }}</p>
      </div>
      <div v-else class="qs-stack">
        <section class="qs-stack qs-card">
          <div class="qs-title"><h2>{{ name(incident.symptom) }} · {{ incident.status }}</h2><code>v{{ incident.version }}</code></div>
          <div v-for="source in detail.sources" :key="source.id" class="qs-stack">
            <div class="quote">{{ source.submission?.question }}</div>
            <p v-if="source.submission?.answer">{{ source.submission.answer }}</p>
            <p v-if="source.submission?.comment">{{ source.submission.comment }}</p>
            <small>{{ source.projection_state }} · {{ l('到期', 'Expires') }} {{ new Date(source.expires_at).toLocaleDateString() }}</small>
            <div class="qs-line">
              <button @click="open('probe', { question: source.submission?.question, anchor: incident.expected?.[0], incident, source: source.id })">{{ l('用当前配置重跑', 'Try current settings') }}</button>
              <button v-if="features.evaluation" class="primary" @click="open('runs', { question: source.submission?.question, anchor: incident.expected?.[0], incident, source: source.id })">{{ l('转为回归题', 'Create regression test') }}</button>
            </div>
          </div>
          <button :disabled="busy" @click="run(async () => { evidence = await read(path(incident!.id) + '/evidence') })">{{ l('查看已分享的历史诊断', 'Show shared historical evidence') }}</button>
          <template v-for="source in evidence?.sources" :key="source.id">
            <small v-if="!source.projection?.length">{{ l('无可见历史证据', 'No visible historical evidence') }} · {{ source.projection_state }}</small>
            <small v-if="source.projection?.length">{{ l('历史诊断 · 仅展示当时获准分享的检索阶段', 'Historical diagnostics · shared stages only') }}</small>
            <TraceView v-for="(snap, i) in source.projection" :key="i" :trace="snap" />
          </template>
        </section>
        <section class="qs-card qs-stack">
          <h2>{{ l('分诊', 'Triage') }}</h2>
          <template v-if="['open', 'triaged', 'fixing'].includes(incident.status)">
            <div class="qs-grid">
              <label>{{ l('根因', 'Diagnosis') }}<select v-model="edit.diagnosis"><option v-for="v in diagnostics" :key="v">{{ v }}</option></select></label>
              <label>{{ l('严重度', 'Severity') }}<select v-model="edit.severity"><option v-for="v in levels" :key="v">{{ v }}</option></select></label>
              <label>{{ l('负责人 ID', 'Assignee ID') }}<input v-model="edit.assignee_id" /></label>
            </div>
            <h3>{{ l('期望证据', 'Expected sources') }}</h3>
            <EvidencePicker @pick="edit.expected.push($event)" />
            <div v-for="(item, i) in edit.expected" :key="i" class="qs-line"><code>{{ item.knowledge_id }} / {{ item.chunk_id }}</code><button class="link" @click="edit.expected.splice(i, 1)">×</button></div>
            <div class="qs-line"><input v-model="doc" class="grow" :placeholder="l('文档 ID', 'Document ID')" /><input class="grow" v-model="chunk" :placeholder="l('片段 ID', 'Chunk ID')" /><button :disabled="!doc" @click="addAnchor">＋</button></div>
            <button class="primary" :disabled="busy" @click="save">{{ l('保存分诊信息', 'Save triage') }}</button>
          </template>
          <div v-if="next[incident.status]?.includes('dismissed')" class="qs-line">
            <select v-model="dismissReason"><option value="invalid">{{ l('误报', 'Invalid') }}</option><option value="not_knowledge">{{ l('非知识问题', 'Outside knowledge base') }}</option><option value="duplicate">{{ l('重复', 'Duplicate') }}</option></select>
            <input v-if="dismissReason === 'duplicate'" v-model="duplicate" :placeholder="l('关联案例 ID', 'Duplicate of')" />
          </div>
          <div class="qs-line">
            <button v-for="key in next[incident.status]" :key="key" :disabled="busy" @click="move(key)">{{ incident.status }} → {{ key }}</button>
          </div>
          <details><summary>{{ l('处理记录', 'Timeline') }}</summary>
            <div v-for="evt in detail.timeline" :key="evt.seq" class="qs-title"><span>{{ evt.action }} · {{ evt.to_state }} {{ evt.reason_code }}</span>
              <button v-if="evt.action === 'verification_bound' && evt.ref_id && features.evaluation" class="link"
                @click="open('runs', { incident, run:evt.ref_id })">{{ l('关单报告', 'Closing report') }} · {{ evt.ref_id.slice(0,8) }}</button>
              <small>{{ new Date(evt.created_at).toLocaleString() }}</small></div>
          </details>
        </section>
        <section v-if="features.evaluation && (incident.status === 'fixing' || repairs.length)" class="qs-card qs-stack">
          <div class="qs-title"><h2>{{ l('修复与验证', 'Repair and verify') }}</h2><router-link :to="{ name:'knowledgeBaseDetail', params:{kbId: kb.id} }">{{ l('打开知识库编辑器', 'Open editor') }} ↗</router-link></div>
          <small>{{ l('先提交并审批差异，再编辑原资料。确认实际版本和索引状态后才能登记。回滚请在原编辑器生成新版本。', 'Approve the proposal before editing the original. Check the new revision and index before registration. Use the original editor to revert.') }}</small>
          <article v-for="v in repairs" :key="v.repair.id" class="section qs-stack">
            <div class="qs-title"><strong>{{ v.repair.kind }} · {{ v.repair.state }}</strong><code>{{ v.repair.target_ref }}</code></div>
            <div v-if="v.repair.draft?.original" class="quote danger">− {{ v.repair.draft.original }}</div>
            <div v-if="v.repair.draft" class="quote">＋ {{ v.repair.draft.text }}</div>
            <small>{{ v.repair.draft?.base_rev?.slice(0,10) }} → {{ v.current.revision?.slice(0,10) }} · {{ v.current.ready ? l('可用','Ready') : l('未就绪','Not ready') }}</small>
            <div v-for="m in v.repair.required_tests" :key="m.test_id" class="qs-line">
              <small>{{ l('必测题', 'Required') }} · {{ m.test_id }} · v{{ m.rev }}</small>
              <button v-if="v.repair.state === 'applied' && incident.status === 'verifying'" class="link"
                :disabled="busy" @click="open('runs', { incident, editTest:m.test_id })">{{ l('重新标注', 'Relabel') }}</button>
              <button v-if="v.repair.state === 'applied' && incident.status === 'verifying'" class="link"
                :disabled="busy" @click="reapprove(v,m)">{{ l('核准新证据版本', 'Reapprove evidence') }}</button>
            </div>
            <div class="qs-line">
              <button v-for="key in actions[v.repair.state]" :key="key" :disabled="busy" @click="transition(v,key)">→ {{ key }}</button>
              <button v-if="features.apply && v.repair.state === 'reviewed' && v.repair.draft?.original && ['chunk','wiki'].includes(v.repair.kind)" :disabled="busy" @click="transition(v, 'apply')">{{ l('写入已审批的修改', 'Apply approved edit') }}</button>
              <button v-if="v.repair.state === 'applied' && incident.status === 'fixing'" class="primary" @click="move('verifying', v.repair.id)">{{ l('进入验证', 'Begin verification') }}</button>
              <button v-if="v.repair.state === 'applied' && incident.status === 'verifying'" @click="open('runs', { repair:v.repair.id, requiredTests:v.repair.required_tests, incident })">{{ l('创建复测', 'Verify current version') }}</button>
              <button v-if="v.repair.state === 'verified' && ['resolved','verifying'].includes(incident.status)" :disabled="busy" @click="transition(v,'reverify')">{{ l('解除验证并重新复测', 'Reopen for verification') }}</button>
              <button v-if="v.repair.verification_run_id" @click="open('runs',{ run:v.repair.verification_run_id, incident })">{{ l('查看复测报告', 'View report') }}</button>
              <button v-if="v.repair.state === 'verified' && incident.status === 'verifying'" class="primary" @click="move('resolved', v.repair.id)">{{ l('确认解决', 'Resolve') }}</button>
            </div>
          </article>
          <form v-if="incident.status === 'fixing'" class="section qs-stack" @submit.prevent="propose()">
            <h3>{{ l('新建议', 'New proposal') }}</h3>
            <div class="qs-grid">
              <select v-model="proposal.kind" @change="proposal.target_ref = proposal.kind === 'policy' ? kb.id : ''"><option v-for="key in ['chunk','faq','wiki','document','policy']" :key="key">{{ key }}</option></select>
              <input required v-model="proposal.target_ref" :placeholder="l('目标资源 ID', 'Resource ID')" />
            </div>
            <div v-if="features.drafts && ['faq','chunk','wiki'].includes(proposal.kind)" class="qs-line">
              <input v-model="model" :placeholder="l('生成模型 ID', 'Chat model ID')" />
              <button type="button" :disabled="busy || !model || !proposal.target_ref || !incident.expected?.length" @click="propose(true)">{{ l('按已存证据生成草稿', 'Draft from saved evidence') }}</button>
            </div>
            <div v-if="proposal.original" class="quote">{{ proposal.original }}</div>
            <textarea v-model="proposal.text" required maxlength="8000" :placeholder="l('修改建议或替换内容', 'Proposed change or replacement')" />
            <small>{{ l('选择必测题，至少包含一条来自本案例的题。', 'Choose required tests including one derived from this case.') }}</small>
            <div class="qs-list">
              <label v-for="t in tests" :key="t.id" class="check"><input type="checkbox" :value="t.id" v-model="related" />{{ t.id }} · v{{ t.current_rev }}</label>
            </div>
            <button v-if="testCursor" type="button" :disabled="busy" @click="loadMoreTests">{{ l('加载更多对照题', 'Load more controls') }}</button>
            <button :disabled="busy || !related.length">{{ l('提交审批', 'Submit for approval') }}</button>
          </form>
        </section>
      </div>
    </div>
  </div>
</template>
