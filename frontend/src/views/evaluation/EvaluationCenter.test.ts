import assert from 'node:assert/strict'
import { test, type TestContext } from 'node:test'
import { readFileSync } from 'node:fs'
import * as vue from 'vue'
import { parse, compileScript } from '@vue/compiler-sfc'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import { evaluationABReport } from '../../utils/evaluationReport.ts'
import { comparisonRows } from '../../utils/evaluationComparison.ts'

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

function mount(t: TestContext, api: Record<string, unknown> = {}, loadKB: () => Promise<any> = async () => ({ data: [] })) {
  const f = fixture(t)
  const downloads: string[] = []
  let requestSequence = 0
  const auth = vue.reactive({ effectiveTenantId: 1, isSystemAdmin: false, currentTenantRole: 'admin' })
  const file = process.env.EVALUATION_CENTER_TEST_SOURCE || new URL('./EvaluationCenter.vue', import.meta.url)
  const { descriptor } = parse(readFileSync(file, 'utf8'))
  const source = 'import { document, URL, Blob, crypto } from "@test/browser";\n' +
    compileScript(descriptor, { id: 'evaluation-center-test' }).content
    .replace('__expose();', '')
    .replace('return __returned__', '__expose(__returned__); return __returned__')
  const compiled = f.evaluate(source, {
    vue,
    '@test/browser': {
      Blob, crypto: { randomUUID: () => `test-request-${++requestSequence}` },
      URL: { createObjectURL: () => 'blob:test', revokeObjectURL() {} },
      document: { hidden: false, createElement: () => {
        const anchor = { href: '', download: '', click() { downloads.push(anchor.download) } }
        return anchor
      } },
    },
    '@/stores/auth': { useAuthStore: () => auth },
    '@/api/evaluation': { comparisonRows, evaluationAPI: {
      datasets: async () => ({ data: [] }), list: async () => ({ data: [] }),
      detail: async (id: string) => ({ data: { id }, items: [] }),
      start: async () => ({ data: { id: 'started' } }), control: async () => ({}),
      importDataset: async () => ({ evaluation_dataset_id: 'jsonl:imported:version' }),
      exportDataset: async () => ({ data: { questions_jsonl: 'private', corpus_jsonl: 'private' } }),
      ...api,
    } },
    '@/api/knowledge-base': { listKnowledgeBases: loadKB },
    '@/utils/evaluationReport': { evaluationABReport },
    '@/views/evaluation/EvaluationItemAnalysis.vue': { default: {} },
  })
  return { auth, downloads, ...f.mount(compiled.default) }
}

test('evaluation model templates cannot return from a previous workspace', async t => {
  const old = deferred<any>()
  let calls = 0
  const { vm, auth } = mount(t, {}, () => ++calls === 1 ? old.promise : Promise.resolve({ data: [{ id: 'current' }] }))
  await flush()
  auth.effectiveTenantId = 2
  await flush()
  old.resolve({ data: [{ id: 'private-old' }] })
  await flush()
  assert.equal(vm.knowledgeBases.some((kb: any) => kb.id === 'private-old'), false)
  assert.equal(vm.knowledgeBases[0]?.id, 'current')
})

test('evaluation detail keeps the last selected run within the same workspace', async t => {
  const first = deferred<any>(), second = deferred<any>()
  const { vm } = mount(t, { detail: (id: string) => id === 'first' ? first.promise : second.promise })
  await flush()
  const a = vm.select('first'), b = vm.select('second')
  second.resolve({ data: { id: 'second' }, items: [{ index: 2 }] })
  await b
  first.resolve({ data: { id: 'first' }, items: [{ index: 1 }] })
  await a
  assert.equal(vm.selected.id, 'second')
  assert.equal(vm.items[0].index, 2)
})

test('evaluation JSONL reads and imports cannot populate another workspace', async t => {
  const file = deferred<string>(), imported = deferred<any>()
  const { vm, auth } = mount(t, { importDataset: () => imported.promise })
  await flush()
  const reading = vm.readFile({ target: { files: [{ size: 10, text: () => file.promise }] } }, 'questions')
  vm.corpus = 'old corpus'
  const importing = vm.importDataset()
  auth.effectiveTenantId = 2
  await flush()
  file.resolve('private old JSONL')
  imported.resolve({ evaluation_dataset_id: 'jsonl:old-workspace:version' })
  await Promise.all([reading, importing])
  assert.equal(vm.questions, '')
  assert.equal(vm.corpus, '')
  assert.equal(vm.config.dataset_id, '')
  assert.equal(vm.error, '')
})

test('evaluation permission revocation clears visible results and blocks new writes', async t => {
  let writes = 0
  const { vm, auth } = mount(t, { control: async () => { writes++ } })
  await flush()
  vm.runs = [{ id: 'private-run' }]
  vm.selected = { id: 'private-run' }
  vm.items = [{ index: 1 }]
  vm.questions = 'private JSONL'
  auth.currentTenantRole = 'viewer'
  await flush()
  await vm.control('private-run', 'resume')
  assert.equal(writes, 0)
  assert.equal(vm.runs.length, 0)
  assert.equal(vm.selected, undefined)
  assert.equal(vm.items.length, 0)
  assert.equal(vm.questions, '')
})

test('evaluation control suppresses duplicate mutations until the request completes', async t => {
  const result = deferred<any>()
  let writes = 0
  const { vm } = mount(t, { control: () => { writes++; return result.promise } })
  await flush()
  const a = vm.control('run', 'resume'), b = vm.control('run', 'resume')
  result.resolve({})
  await Promise.all([a, b])
  assert.equal(writes, 1)
  assert.equal(vm.busy, false)
})

test('evaluation responses after unmount cannot restore private state', async t => {
  const result = deferred<any>()
  const { vm, close } = mount(t, { detail: () => result.promise })
  await flush()
  const request = vm.select('old')
  close()
  result.resolve({ data: { id: 'private-late' }, items: [{ index: 1 }] })
  await request
  assert.equal(vm.selected, undefined)
  assert.equal(vm.items.length, 0)
})

test('evaluation export is abandoned after a workspace switch', async t => {
  const result = deferred<any>()
  const { vm, auth, downloads } = mount(t, { exportDataset: () => result.promise })
  await flush()
  vm.datasets = [{ dataset_id: 'private', version: 'old', question_count: 1 }]
  vm.config.dataset_id = 'jsonl:private:old'
  const request = vm.exportDataset()
  auth.effectiveTenantId = 2
  await flush()
  result.resolve({ data: { questions_jsonl: 'private', corpus_jsonl: 'private' } })
  await request
  assert.equal(downloads.length, 0)
  assert.equal(vm.error, '')
})

test('evaluation export still downloads both files in the current authorized workspace', async t => {
  const { vm, downloads } = mount(t)
  await flush()
  vm.datasets = [{ dataset_id: 'current', version: 'version', question_count: 1 }]
  vm.config.dataset_id = 'jsonl:current:version'
  await vm.exportDataset()
  assert.deepEqual(downloads, ['current-version-questions.jsonl', 'current-version-corpus.jsonl'])
  assert.equal(vm.error, '')
})

test('evaluation start keeps one idempotent request while the first response is pending', async t => {
  const response = deferred<any>()
  const keys: string[] = []
  const { vm } = mount(t, { start: (_config: unknown, key: string) => { keys.push(key); return response.promise } })
  await flush()
  vm.config.dataset_id = 'jsonl:current:version'
  const first = vm.start(), second = vm.start()
  response.resolve({ data: { id: 'started' } })
  await Promise.all([first, second])
  assert.equal(keys.length, 1)
  assert.equal(vm.pendingKey, '')
  assert.equal(vm.busy, false)
})

test('evaluation ABA workspace switches invalidate older responses despite equal tenant IDs', async t => {
  const response = deferred<any>()
  const { vm, auth } = mount(t, { detail: () => response.promise })
  await flush()
  const request = vm.select('before-switch')
  auth.effectiveTenantId = 2
  auth.effectiveTenantId = 1
  await flush()
  response.resolve({ data: { id: 'private-before-switch' }, items: [] })
  await request
  assert.equal(vm.selected, undefined)
})

test('evaluation JSONL file selection keeps the most recently chosen file', async t => {
  const old = deferred<string>()
  const { vm } = mount(t)
  await flush()
  const first = vm.readFile({ target: { files: [{ size: 10, text: () => old.promise }] } }, 'questions')
  await vm.readFile({ target: { files: [{ size: 10, text: async () => 'current' }] } }, 'questions')
  old.resolve('old')
  await first
  assert.equal(vm.questions, 'current')
})

test('evaluation network retry retains the same idempotency key and configuration', async t => {
  const keys: string[] = []
  const { vm } = mount(t, { start: async (_config: unknown, key: string) => {
    keys.push(key)
    if(keys.length === 1)throw new Error('unknown network result')
    return { data: { id: 'retained-run' } }
  } })
  await flush()
  vm.config.dataset_id = 'jsonl:current:version'
  await vm.start()
  assert.equal(vm.pendingKey, keys[0])
  await vm.start()
  assert.equal(keys.length, 2)
  assert.equal(keys[0], keys[1])
  assert.equal(vm.pendingKey, '')
})

test('evaluation old mutation completion cannot unlock a new workspace request', async t => {
  const first = deferred<any>(), second = deferred<any>()
  let calls = 0
  const { vm, auth } = mount(t, { control: () => ++calls === 1 ? first.promise : second.promise })
  await flush()
  const a = vm.control('old', 'resume')
  auth.effectiveTenantId = 2
  await flush()
  const b = vm.control('current', 'resume')
  first.resolve({})
  await a
  const stillBusy = vm.busy
  second.resolve({})
  await b
  assert.equal(stillBusy, true)
  assert.equal(vm.busy, false)
})

function reportRun(id: string) {
  return {
    id, state: 'succeeded', revision: 1, total: 1, finished: 1,
    config: { dataset_id: 'jsonl:fixed:version', model_config_hash: 'fixed-model', mode: 'hybrid',
      top_k: 5, max_output_tokens: 256, search_errors_required: true, engine_revision: id },
    detail: { metric: { retrieval_metrics: { recall: .5 } } },
  }
}
function reportPage(id: string) {
  return { data: reportRun(id), items: [-1, 0].map(index => ({
    index, run_id: id, invocation_id: id + index, state: 'completed', latency_ms: 5,
    input: index === -1 ? { corpus_sha256: 'a'.repeat(64) } : { question: 'fixed' },
    outcome: { search: [], answer: 'actual retained answer' },
  })) }
}

test('evaluation history navigation retains cross-page A/B snapshots without starting tasks', async t => {
  const cursors: string[] = []
  const { vm, downloads } = mount(t, {
    list: async (before: string) => {
      cursors.push(before)
      return before ? { data: [reportRun('older')], next_cursor: '' }
        : { data: [reportRun('newer')], next_cursor: 'cursor' }
    },
    detail: async (id: string) => reportPage(id),
    start: async () => { throw new Error('history cannot start a task') },
  })
  await flush()
  vm.baseline='newer'
  await vm.nextHistory()
  assert.equal(vm.runs[0].id,'older')
  assert.equal(vm.historyBefore,'cursor')
  vm.candidate='older'
  assert.ok(vm.comparison?.length)
  await vm.exportReport()
  assert.deepEqual(downloads,['knowhub-ab-newer-older.json'])
  await vm.previousHistory()
  assert.equal(vm.historyBefore,'')
  assert.equal(vm.runs[0].id,'newer')
  assert.equal(vm.completed.some((run:any)=>run.id==='older'),true)
  assert.deepEqual(cursors,['','cursor',''])
})

test('evaluation delayed history page cannot return after a workspace switch', async t => {
  const old=deferred<any>()
  const { vm, auth }=mount(t, { list: async (before:string)=>before ? old.promise
    : {data:[reportRun('current')],next_cursor:'cursor'} })
  await flush()
  const paging=vm.nextHistory()
  auth.effectiveTenantId=2
  await flush()
  old.resolve({data:[reportRun('private-old')],next_cursor:'old-next'})
  await paging
  assert.equal(vm.historyBefore,'')
  assert.equal(vm.historyStack.length,0)
  assert.equal(vm.historyNext,'cursor')
  assert.equal(vm.runs[0].id,'current')
  assert.equal(vm.baselineRun,undefined)
  assert.equal(vm.candidateRun,undefined)
})

test('evaluation rejected history navigation retains the last usable page', async t => {
  const { vm }=mount(t,{list:async (before:string)=>{
    if(before)throw new Error('anchor no longer available')
    return {data:[reportRun('retained')],next_cursor:'cursor'}
  }})
  await flush()
  await vm.nextHistory()
  assert.equal(vm.runs[0].id,'retained')
  assert.equal(vm.historyBefore,'')
  assert.equal(vm.historyStack.length,0)
  assert.equal(vm.historyLoading,false)
  assert.match(vm.error,/anchor/)
})

test('evaluation permission loss clears retained cross-page A/B snapshots', async t => {
  const { vm, auth, downloads }=mount(t)
  await flush()
  vm.runs=[reportRun('private-base'),reportRun('private-candidate')]
  vm.baseline='private-base';vm.candidate='private-candidate'
  assert.equal(vm.baselineRun.id,'private-base')
  assert.equal(vm.candidateRun.id,'private-candidate')
  vm.runs=[]
  assert.ok(vm.comparison?.length)
  auth.currentTenantRole='viewer'
  await flush()
  await vm.exportReport()
  assert.equal(vm.baselineRun,undefined)
  assert.equal(vm.candidateRun,undefined)
  assert.equal(vm.completed.length,0)
  assert.deepEqual(downloads,[])
})

test('evaluation confirmed new task returns history to its newest page', async t => {
  const { vm }=mount(t,{
    list:async (before:string)=>({data:[reportRun(before?'older':'newer')],next_cursor:before?'':'cursor'}),
    detail:async(id:string)=>reportPage(id),
  })
  await flush()
  await vm.nextHistory()
  vm.config.dataset_id='jsonl:fixed:version'
  await vm.start()
  assert.equal(vm.historyBefore,'')
  assert.equal(vm.historyStack.length,0)
  assert.equal(vm.runs[0].id,'newer')
  assert.equal(vm.selected.id,'started')
})

test('evaluation A/B report downloads actual retained results without starting a run', async t => {
  let starts = 0
  const reads: string[] = []
  const { vm, downloads } = mount(t, {
    detail: async (id: string) => { reads.push(id); return reportPage(id) },
    start: async () => { starts++; return {} },
  })
  await flush()
  vm.runs = [reportRun('baseline'), reportRun('candidate')]
  vm.baseline = 'baseline'; vm.candidate = 'candidate'
  await vm.exportReport()
  assert.deepEqual(reads, ['baseline', 'candidate'])
  assert.deepEqual(downloads, ['knowhub-ab-baseline-candidat.json'])
  assert.equal(starts, 0)
  assert.equal(vm.busy, false)
  assert.equal(vm.error, '')
})

test('evaluation A/B report cannot download or continue after ABA workspace switches', async t => {
  const response = deferred<any>()
  let reads = 0
  const { vm, auth, downloads } = mount(t, { detail: () => { reads++; return response.promise } })
  await flush()
  vm.runs = [reportRun('baseline'), reportRun('candidate')]
  vm.baseline = 'baseline'; vm.candidate = 'candidate'
  const exporting = vm.exportReport()
  auth.effectiveTenantId = 2; auth.effectiveTenantId = 1
  await flush()
  response.resolve(reportPage('baseline'))
  await exporting
  assert.equal(reads, 1)
  assert.equal(downloads.length, 0)
  assert.equal(vm.error, '')
})

test('evaluation A/B report rejects incomplete pages and reports failure without a file', async t => {
  const { vm, downloads } = mount(t, { detail: async () => ({ data: reportRun('baseline'), items: [] }) })
  await flush()
  vm.runs = [reportRun('baseline'), reportRun('candidate')]
  vm.baseline = 'baseline'; vm.candidate = 'candidate'
  await vm.exportReport()
  assert.equal(downloads.length, 0)
  assert.match(vm.error, /不完整/)
  assert.equal(vm.busy, false)
})

test('origin manifest is retained across pages of one run and cleared across run and workspace changes',async t=>{
  const manifest={contract:'evaluation-passage-origin-v1',run_id:'first',tenant_id:1,entries:[]}
  const {vm,auth}=mount(t,{detail:async(id:string,page:number)=>({data:reportRun(id),
    items:page===0 && id==='first'?[{index:-1,run_id:id,state:'completed',outcome:{origin_manifest:manifest}}]:[]})})
  await flush()
  await vm.select('first',0)
  assert.deepEqual(vm.originManifest,manifest)
  await vm.select('first',20)
  assert.deepEqual(vm.originManifest,manifest)
  await vm.select('second',20)
  assert.equal(vm.originManifest,undefined)
  await vm.select('first',0)
  auth.effectiveTenantId=2;auth.effectiveTenantId=1
  await flush()
  assert.equal(vm.originManifest,undefined)
})
