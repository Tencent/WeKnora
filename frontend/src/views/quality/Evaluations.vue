<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { Member, RecordID, Run, Suite, SuiteDetail, Test, TestDetail } from '@/api/quality'
import { pathID, shortID, useWorkspace } from './workspace'
import { useQualityDict } from './useLabels'
import TestEditor from './TestEditor.vue'
import RunEditor from './RunEditor.vue'
import Report from './Report.vue'

const { busy, error, seed, kb, open, label: l, run, read, list, send, syncQuery } = useWorkspace()
const d = useQualityDict()

const tests = ref<Test[]>([])
const suites = ref<Suite[]>([])
const runs = ref<Run[]>([])
const cursors = ref({ tests: '', suites: '', runs: '' })
const active = ref<'test' | 'suite' | 'launch' | 'report'>(
  seed.sub || (seed.question ? 'test' : seed.repair ? 'suite' : 'report'),
)
const test = ref<TestDetail>()
const suite = ref<SuiteDetail>()
const required = seed.requiredTests ?? []
const pending = ref<Member[]>([])
const selection = ref<Member[]>(required.map(m => ({ ...m, required: true })))
const testFilter = ref('')

const testMap = computed(() => new Map(tests.value.map(t => [t.id, t])))
const filteredApprovedTests = computed(() => {
  const kw = testFilter.value.trim().toLowerCase()
  return tests.value.filter(t => t.state === 'approved' && (
    !kw || (t.question || '').toLowerCase().includes(kw) || t.id.toLowerCase().includes(kw)
  ))
})

const absent = computed(() => required.filter(m => !suite.value?.snapshot.members.some(v => v.test_id === m.test_id && v.rev === m.rev && v.required)))
function supplement() {
  for (const m of [...pending.value, ...required]) select(m.test_id, m.rev, true)
  setActive('suite')
}
const title = ref('')
const report = ref(seed.run || '')
const nonce = ref(0)
const fresh = ref(false)
const nav = computed(() => [
  ['test', l('题目', 'Tests')], ['suite', l('套件', 'Suites')], ['launch', l('运行', 'Launch')], ['report', l('报告', 'Reports')],
] as [typeof active.value, string][])

function setActive(next: typeof active.value) {
  active.value = next
  syncQuery({ tab: 'runs', sub: next === 'report' ? undefined : next, run: next === 'report' ? (report.value || undefined) : undefined })
}

async function load<T>(key: keyof typeof cursors.value, target: T[], more = false) {
  const page = await list<T>('/' + key, {}, more ? cursors.value[key] : '')
  if (!more) target.length = 0
  target.push(...page.rows)
  if (key === 'runs' && runs.value.some(v => v.id === report.value && v.status === 'revoked')) report.value = ''
  cursors.value[key] = page.next || ''
}

onMounted(() => run(async () => {
  await Promise.all([load('tests', tests.value), load('suites', suites.value), load('runs', runs.value)])
  if (seed.editTest) {
    test.value = await read<TestDetail>('/tests/' + pathID(seed.editTest))
    setActive('test')
    return
  }
  if (!report.value && runs.value.length) report.value = runs.value[0].id
  if (!tests.value.length && !seed.run && !seed.repair && !seed.sub) active.value = 'test'
}))

function edit(row?: Test) {
  void run(async () => {
    test.value = row ? await read<TestDetail>('/tests/' + pathID(row.id)) : undefined
    setActive('test')
    fresh.value = !row
    nonce.value++
  })
}

function select(id: string, rev: number, value: boolean) {
  selection.value = selection.value.filter(v => v.test_id !== id)
  if (value) selection.value.push({ test_id: id, rev, required: true })
}

function saved(row: RecordID) {
  if (seed.editTest === row.id && seed.incident) {
    open('cases', { incident: seed.incident })
    return
  }
  pending.value = [...pending.value.filter(m => m.test_id !== row.id), { test_id: row.id, rev: row.version, required: true }]
  select(row.id, row.version, true)
  setActive('suite')
  test.value = undefined
  fresh.value = true
  nonce.value++
  void run(async () => load('tests', tests.value))
}

async function choose(row?: RecordID, launch = false) {
  suite.value = row ? await read<SuiteDetail>('/suites/' + pathID(row.id)) : undefined
  title.value = suite.value?.suite.name || ''
  selection.value = suite.value?.snapshot.members.map(m => ({ ...m })) || []
  setActive(launch ? 'launch' : 'suite')
  if (!row) supplement()
}

function save() {
  void run(async () => {
    const current = suite.value?.suite
    const out = await send(current ? '/suites/' + pathID(current.id) + '/versions' : '/suites',
      { name: title.value, kb_id: kb.id, members: selection.value }, current?.version)
    pending.value = []
    await Promise.all([load('suites', suites.value), choose(out, true)])
  })
}

function openReport(id: string) {
  report.value = id
  setActive('report')
}

function show(id: string) {
  openReport(id)
  void run(async () => load('runs', runs.value))
}

function testLabel(id: string) {
  return testMap.value.get(id)?.question || shortID(id, 12)
}
</script>

<template>
  <div class="qs-layout">
    <aside class="qs-card qs-stack">
      <div class="qs-segmented" role="tablist" :aria-label="l('评测步骤', 'Evaluation views')">
        <button v-for="[key, name] in nav" :key="key" type="button" :disabled="busy"
          :class="{ active: key === active }" @click="setActive(key)">{{ name }}</button>
      </div>
      <button v-if="seed.incident" type="button" class="link" @click="open('cases', { incident: seed.incident })">
        ← {{ l('返回关联案例', 'Back to case') }}
      </button>
      <p v-if="error" role="alert">{{ error }}</p>

      <template v-if="active === 'test'">
        <button type="button" class="primary" :disabled="busy" @click="edit()">+ {{ l('新建题目', 'New test') }}</button>
        <div class="qs-list">
          <button v-for="t in tests" :key="t.id" type="button" class="qs-tile"
            :class="{ active: test?.test.id === t.id }" :disabled="busy || t.state !== 'approved'" @click="edit(t)">
            <span class="qs-tile-title">{{ t.question || shortID(t.id, 12) }}</span>
            <div class="qs-line">
              <span class="qs-badge">v{{ t.current_rev }}</span>
              <span class="qs-badge" :class="'qs-badge--' + d.testStateTone(t.state)">{{ d.testState(t.state) }}</span>
              <span v-if="t.cohort" class="qs-badge" :class="'qs-badge--' + d.cohortTone(t.cohort)">{{ d.cohort(t.cohort) }}</span>
              <span v-if="t.case_id" class="qs-badge qs-badge--info">{{ l('来自案例', 'Case') }}</span>
            </div>
            <code>{{ shortID(t.id, 12) }}</code>
          </button>
        </div>
        <button v-if="cursors.tests" type="button" class="qs-btn-sm" :disabled="busy" @click="run(() => load('tests', tests, true))">
          {{ l('加载更多题目', 'More tests') }}
        </button>
      </template>

      <template v-else-if="active === 'report'">
        <div class="qs-title">
          <small>{{ l('历史运行记录', 'Run history') }} ({{ runs.length }})</small>
          <button type="button" class="qs-btn-sm" :disabled="busy" @click="run(() => load('runs', runs))">{{ l('刷新记录', 'Refresh history') }}</button>
        </div>
        <div class="qs-list">
          <button v-for="v in runs" :key="v.id" type="button" class="qs-tile" :class="{ active: v.id === report }" @click="openReport(v.id)">
            <strong class="qs-tile-title">{{ suites.find(s => s.id === v.suite_id)?.name || d.runMode(v.mode) }} · v{{ v.suite_rev }}</strong>
            <div class="qs-line">
              <span class="qs-badge" :class="'qs-badge--' + d.runStatusTone(v.status)">{{ d.runStatus(v.status) }}</span>
              <span v-if="v.verdict" class="qs-badge" :class="'qs-badge--' + d.verdictTone(v.verdict)">{{ d.verdict(v.verdict) }}</span>
            </div>
            <small>{{ d.profile(v.profile) }} · {{ new Date(v.created_at).toLocaleString() }}</small>
          </button>
        </div>
        <button v-if="cursors.runs" type="button" class="qs-btn-sm" :disabled="busy" @click="run(() => load('runs', runs, true))">
          {{ l('加载更多运行', 'More runs') }}
        </button>
      </template>

      <template v-else>
        <button type="button" class="primary" :disabled="busy" @click="run(() => choose())">+ {{ l('新建套件', 'New suite') }}</button>
        <div class="qs-list">
          <button v-for="v in suites" :key="v.id" type="button" class="qs-tile" :class="{ active: suite?.suite.id === v.id }"
            :disabled="busy" @click="run(() => choose(v, active === 'launch'))">
            <strong class="qs-tile-title">{{ v.name }}</strong>
            <div class="qs-title">
              <span class="qs-badge">v{{ v.current_rev }}</span>
              <code>{{ shortID(v.id, 12) }}</code>
            </div>
          </button>
        </div>
        <button v-if="cursors.suites" type="button" class="qs-btn-sm" :disabled="busy" @click="run(() => load('suites', suites, true))">
          {{ l('加载更多套件', 'More suites') }}
        </button>
      </template>
    </aside>

    <TestEditor v-if="active === 'test'" :key="nonce" :detail="test" :fresh="fresh" @saved="saved" />

    <form v-else-if="active === 'suite'" class="qs-card qs-stack" @submit.prevent="save">
      <h2>{{ suite ? l('更新套件版本', 'Revise suite') : l('创建评测套件', 'Create suite') }}</h2>
      <p v-if="required.length" class="qs-note qs-note--info">
        {{ l('已登记的必测版本', 'Required versions') }} · {{ required.length }} · {{ l('可继续加入稳定对照题以防止退化。', 'Add stable controls to catch regressions.') }}
      </p>
      <div v-if="suite && (pending.length || absent.length)" class="qs-line">
        <button type="button" @click="supplement">{{ l('并入刚保存的题目和必测版本', 'Add saved tests and required versions') }}</button>
      </div>
      <label>{{ l('套件名称', 'Suite name') }}
        <input v-model.trim="title" maxlength="96" required :placeholder="l('例如：差旅报销回归套件', 'e.g. Travel policy regression suite')" />
      </label>

      <div class="qs-stack-sm">
        <div class="qs-title">
          <h3>{{ l('已选题目', 'Pinned revisions') }}</h3>
          <span class="qs-badge" :class="selection.length ? 'qs-badge--brand' : ''">{{ selection.length }} / 100</span>
        </div>
        <div v-if="selection.length" class="qs-stack-sm">
          <div v-for="m in selection" :key="m.test_id" class="qs-tile">
            <div class="qs-title">
              <div class="qs-line qs-grow">
                <strong>{{ testLabel(m.test_id) }}</strong>
                <span class="qs-badge">v{{ m.rev }}</span>
              </div>
              <div class="qs-line">
                <label class="check"><input v-model="m.required" type="checkbox" />{{ l('必测', 'Required') }}</label>
                <button type="button" class="link" @click="select(m.test_id, m.rev, false)">{{ l('移除', 'Remove') }}</button>
              </div>
            </div>
          </div>
        </div>
        <small v-else>{{ l('请从下方题库中勾选至少一道回归题。', 'Select at least one test below.') }}</small>
      </div>

      <div class="qs-stack-sm section">
        <div class="qs-title">
          <h3>{{ l('从题库添加', 'Add from test library') }}</h3>
          <input v-model="testFilter" :placeholder="l('搜索题目关键词…', 'Filter tests…')" style="max-width:220px" />
        </div>
        <div class="qs-list">
          <label v-for="t in filteredApprovedTests" :key="t.id" class="check">
            <input type="checkbox" :checked="selection.some(m => m.test_id === t.id && m.rev === t.current_rev)"
              @change="select(t.id, t.current_rev, ($event.target as HTMLInputElement).checked)" />
            <span>{{ t.question || shortID(t.id, 12) }}</span>
            <span class="qs-badge">v{{ t.current_rev }}</span>
            <span v-if="t.cohort" class="qs-badge" :class="'qs-badge--' + d.cohortTone(t.cohort)">{{ d.cohort(t.cohort) }}</span>
          </label>
        </div>
        <button v-if="cursors.tests" type="button" class="qs-btn-sm" :disabled="busy" @click="run(() => load('tests', tests, true))">
          {{ l('加载更多题目', 'More tests') }}
        </button>
      </div>

      <button type="submit" class="primary" :disabled="busy || !selection.length || selection.length > 100">
        {{ l('保存版本并配置评测', 'Save revision and configure run') }}
      </button>
    </form>

    <div v-else-if="active === 'launch' && suite && absent.length" class="qs-card qs-stack">
      <h2>{{ l('套件缺少必测版本', 'Missing required versions') }}</h2>
      <div v-for="m in absent" :key="m.test_id" class="qs-line">
        <span>{{ testLabel(m.test_id) }}</span>
        <span class="qs-badge">v{{ m.rev }}</span>
      </div>
      <button type="button" class="primary" @click="supplement">{{ l('补齐并检查套件', 'Add required tests and review suite') }}</button>
    </div>

    <RunEditor v-else-if="active === 'launch' && suite" :key="suite.suite.id" :suite="suite" @started="show" />
    <Report v-else-if="active === 'report' && report" :key="report" :id="report" @started="show" />
    <div v-else class="qs-card qs-empty">
      <h2>{{ active === 'launch' ? l('请先选择一个评测套件', 'Choose a suite') : l('暂无运行记录', 'No runs yet') }}</h2>
      <p>{{ l('先保存回归题目，再把固定版本编入套件，最后运行对照实验或修复复测。', 'Save tests, pin revisions in a suite, then compare or verify.') }}</p>
    </div>
  </div>
</template>
