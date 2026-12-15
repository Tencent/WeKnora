<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import type { Member, RecordID, Run, Suite, SuiteDetail, Test, TestDetail } from '@/api/quality'
import { pathID, useWorkspace } from './workspace'
import TestEditor from './TestEditor.vue'
import RunEditor from './RunEditor.vue'
import Report from './Report.vue'

const { busy, error, seed, kb, open, label: l, run, read, list, send } = useWorkspace()
const tests = ref<Test[]>([])
const suites = ref<Suite[]>([])
const runs = ref<Run[]>([])
const cursors = ref({ tests:'', suites:'', runs:'' })
const active = ref<'test' | 'suite' | 'launch' | 'report'>(seed.question ? 'test' : seed.repair ? 'suite' : 'report')
const test = ref<TestDetail>()
const suite = ref<SuiteDetail>()
const required = seed.requiredTests ?? []
const pending = ref<Member[]>([])
const selection = ref<Member[]>(required.map(m => ({ ...m, required: true })))
const absent = computed(() => required.filter(m => !suite.value?.snapshot.members.some(v => v.test_id === m.test_id && v.rev === m.rev && v.required)))
function supplement() {
  for (const m of [...pending.value, ...required]) select(m.test_id, m.rev, true)
  active.value = 'suite'
}
const title = ref('')
const report = ref(seed.run || '')
const nonce = ref(0)
const fresh = ref(false)
const nav = computed(() => [
  ['test', l('题目', 'Tests')], ['suite', l('套件', 'Suites')], ['launch', l('运行', 'Launch')], ['report', l('报告', 'Reports')],
] as [typeof active.value, string][])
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
    active.value = 'test'
    return
  }
  if (!report.value && runs.value.length) report.value = runs.value[0].id
  if (!tests.value.length && !seed.run && !seed.repair) active.value = 'test'
}))
function edit(row?: Test) {
  void run(async () => {
    test.value = row ? await read<TestDetail>('/tests/' + pathID(row.id)) : undefined
    active.value = 'test'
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
    open('cases', { incident:seed.incident })
    return
  }
  pending.value = [...pending.value.filter(m => m.test_id !== row.id), { test_id: row.id, rev: row.version, required: true }]
  select(row.id, row.version, true)
  active.value = 'suite'
  test.value = undefined
  fresh.value = true
  nonce.value++
  void run(async () => load('tests', tests.value))
}
async function choose(row?: RecordID, launch = false) {
  suite.value = row ? await read<SuiteDetail>('/suites/' + pathID(row.id)) : undefined
  title.value = suite.value?.suite.name || ''
  selection.value = suite.value?.snapshot.members.map(m => ({ ...m })) || []
  active.value = launch ? 'launch' : 'suite'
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
function show(id: string) {
  report.value = id
  active.value = 'report'
  void run(async () => load('runs', runs.value))
}
</script>
<template>
  <div class="qs-layout">
    <aside class="qs-card qs-stack">
      <div class="qs-line">
        <button v-for="[key, name] in nav" :key="key" :disabled="busy" :class="{primary:key === active}" @click="active = key">{{ name }}</button>
      </div>
      <button v-if="seed.incident" class="link" @click="open('cases',{incident:seed.incident})">← {{ l('返回关联案例', 'Back to case') }}</button>
      <p v-if="error" role="alert">{{ error }}</p>
      <template v-if="active === 'test'">
        <button :disabled="busy" @click="edit()">+ {{ l('新建题目', 'New test') }}</button>
        <div class="qs-list">
          <button v-for="t in tests" :key="t.id" class="qs-tile" :class="{active:test?.test.id === t.id}" :disabled="busy || t.state !== 'approved'" @click="edit(t)">
            <span>v{{ t.current_rev }} · {{ t.state }} {{ t.case_id ? l('· 来自案例', '· Case') : '' }}</span><code>{{ t.id }}</code>
          </button>
        </div>
        <button v-if="cursors.tests" :disabled="busy" @click="run(() => load('tests',tests,true))">{{ l('更多题目', 'More tests') }}</button>
      </template>
      <template v-else-if="active === 'report'">
        <button :disabled="busy" @click="run(() => load('runs',runs))">{{ l('刷新记录', 'Refresh history') }}</button>
        <div class="qs-list">
          <button v-for="v in runs" :key="v.id" class="qs-tile" :class="{active:v.id === report}" @click="report = v.id">
            <strong>{{ suites.find(s => s.id === v.suite_id)?.name || v.mode }} · v{{ v.suite_rev }}</strong>
            <small>{{ v.profile }} · {{ new Date(v.created_at).toLocaleString() }}</small>
            <span>{{ v.status }} · {{ v.verdict }}</span>
          </button>
        </div>
        <button v-if="cursors.runs" :disabled="busy" @click="run(() => load('runs',runs,true))">{{ l('更多运行', 'More runs') }}</button>
      </template>
      <template v-else>
        <button :disabled="busy" @click="run(() => choose())">+ {{ l('新建套件', 'New suite') }}</button>
        <div class="qs-list">
          <button v-for="v in suites" :key="v.id" class="qs-tile" :class="{active:suite?.suite.id === v.id}"
            :disabled="busy" @click="run(() => choose(v,active === 'launch'))">
            <strong>{{ v.name }} · v{{ v.current_rev }}</strong><code>{{ v.id }}</code>
          </button>
        </div>
        <button v-if="cursors.suites" :disabled="busy" @click="run(() => load('suites',suites,true))">{{ l('更多套件', 'More suites') }}</button>
      </template>
    </aside>
    <TestEditor v-if="active === 'test'" :key="nonce" :detail="test" :fresh="fresh" @saved="saved" />
    <form v-else-if="active === 'suite'" class="qs-card qs-stack" @submit.prevent="save">
      <h2>{{ suite ? l('更新套件版本', 'Revise suite') : l('创建评测套件', 'Create suite') }}</h2>
      <p v-if="required.length" class="qs-note">{{ l('已登记的必测版本', 'Required versions') }} · {{ required.length }} · {{ l('可继续加入稳定对照题。', 'Add stable controls as needed.') }}</p>
      <button v-if="suite && (pending.length || absent.length)" type="button" @click="supplement">{{ l('并入刚保存的题目和必测版本', 'Add saved tests and required versions') }}</button>
      <label>{{ l('套件名称', 'Suite name') }}<input v-model.trim="title" maxlength="96" required /></label>
      <h3>{{ l('已选题目', 'Pinned revisions') }} · {{ selection.length }} / 100</h3>
      <div v-for="m in selection" :key="m.test_id" class="qs-line">
        <code class="grow">{{ m.test_id }} · v{{ m.rev }}</code>
        <label class="check"><input v-model="m.required" type="checkbox" />{{ l('必测', 'Required') }}</label>
        <button type="button" class="link" @click="select(m.test_id,m.rev,false)">{{ l('移除', 'Remove') }}</button>
      </div>
      <div class="qs-list section">
        <label v-for="t in tests.filter(t => t.state === 'approved')" :key="t.id" class="check">
          <input type="checkbox" :checked="selection.some(m => m.test_id === t.id && m.rev === t.current_rev)"
            @change="select(t.id,t.current_rev,($event.target as HTMLInputElement).checked)" />
          <code>{{ t.id }} · v{{ t.current_rev }}</code>
        </label>
      </div>
      <button v-if="cursors.tests" type="button" :disabled="busy" @click="run(() => load('tests',tests,true))">{{ l('更多题目', 'More tests') }}</button>
      <button class="primary" :disabled="busy || !selection.length || selection.length > 100">{{ l('保存版本并配置评测', 'Save revision and configure run') }}</button>
    </form>
    <div v-else-if="active === 'launch' && suite && absent.length" class="qs-card qs-stack">
      <strong>{{ l('套件缺少必测版本', 'Missing required versions') }}</strong>
      <code v-for="m in absent" :key="m.test_id">{{ m.test_id }} · v{{ m.rev }}</code>
      <button @click="supplement">{{ l('补齐并检查套件', 'Add required tests and review suite') }}</button>
    </div>
    <RunEditor v-else-if="active === 'launch' && suite" :key="suite.suite.id" :suite="suite" @started="show" />
    <Report v-else-if="active === 'report' && report" :key="report" :id="report" @started="show" />
    <div v-else class="qs-card qs-empty">
      <h2>{{ active === 'launch' ? l('选择一个评测套件', 'Choose a suite') : l('暂无运行记录', 'No runs yet') }}</h2>
      <p>{{ l('先保存题目，再把固定版本编入套件，最后运行对比或复测。', 'Save tests, pin revisions in a suite, then compare or verify.') }}</p>
    </div>
  </div>
</template>
