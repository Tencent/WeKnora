import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'

const source = readFileSync(new URL('./WikiBrowser.vue', import.meta.url), 'utf8')
const start = source.indexOf('async function loadGraph()')
const end = source.indexOf('// loadEgoGraph fetches', start)
const loader = ts.transpileModule(source.slice(start, end), {
  compilerOptions: { target: ts.ScriptTarget.ES2022 },
}).outputText

function setup(getWikiGraph: (kbId: string) => Promise<unknown>) {
  const state = {
    props: { knowledgeBaseId: 'kb-old', view: 'graph' },
    graphLoadGeneration: 0,
    graphOverviewFailed: { value: false },
    graphLoading: { value: false },
    graphReady: { value: false },
    graphMode: { value: 'overview' },
    graphCenter: { value: '' },
    graphData: { value: null as unknown },
    graphFilterSelectsNothing: () => false,
    graphFilterTypesToArray: () => undefined,
    GRAPH_OVERVIEW_LIMIT: 500,
    nextTick: () => Promise.resolve(),
    renderGraph() { state.graphReady.value = true },
    getWikiGraph,
    route: { query: {} },
    setGraphSearchDefaultFromNodes() {},
    resetBloomGenerations() {},
    console: { error() {} },
  }
  const load = runInNewContext(`${loader}\nloadGraph`, state) as () => Promise<void>
  return { state, load }
}

test('an overview failure exposes retry and a successful retry clears the error', async () => {
  let fail = true
  const graph = { nodes: [{ slug: 'entity/support' }], edges: [] }
  const { state, load } = setup(async () => {
    if (fail) throw new Error('temporarily unavailable')
    return graph
  })
  await load()
  assert.equal(state.graphOverviewFailed.value, true)
  assert.equal(state.graphLoading.value, false)
  assert.equal(state.graphReady.value, false)
  fail = false
  await load()
  assert.equal(state.graphOverviewFailed.value, false)
  assert.equal(state.graphReady.value, true)
  assert.equal(state.graphData.value, graph)
})

test('a stale failure cannot replace a newer graph after changing the knowledge base', async () => {
  let rejectOld = (_error: Error) => {}
  const pending = new Promise((_, reject) => { rejectOld = reject })
  const graph = { nodes: [{ slug: 'entity/new' }], edges: [] }
  const { state, load } = setup(kbId => kbId === 'kb-old' ? pending : Promise.resolve(graph))
  const oldRequest = load()
  state.props.knowledgeBaseId = 'kb-new'
  await load()
  rejectOld(new Error('deleted knowledge base'))
  await oldRequest
  assert.equal(state.graphOverviewFailed.value, false)
  assert.equal(state.graphLoading.value, false)
  assert.equal(state.graphData.value, graph)
})

test('a late successful response from the previous knowledge base cannot replace the new graph', async () => {
  let resolveOld = (_value: unknown) => {}
  const pending = new Promise(resolve => { resolveOld = resolve })
  const graph = { nodes: [{ slug: 'entity/new' }], edges: [] }
  const { state, load } = setup(kbId => kbId === 'kb-old' ? pending : Promise.resolve(graph))
  const oldRequest = load()
  state.props.knowledgeBaseId = 'kb-new'
  await load()
  resolveOld({ nodes: [{ slug: 'entity/old' }], edges: [] })
  await oldRequest
  assert.equal(state.graphData.value, graph)
})
