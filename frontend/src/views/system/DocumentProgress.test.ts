import assert from 'node:assert/strict'
import { test, type TestContext } from 'node:test'
import { readFileSync } from 'node:fs'
import * as vue from 'vue'
import { parse, compileScript } from '@vue/compiler-sfc'
import { fixture as baseFixture, flush } from '../../test-utils/vueFixture.ts'

// Use the native fixture, adding only this component's script compilation.
function fixture(t: TestContext) {
  const f = baseFixture(t)
  return {
    ...f,
    component(file: URL, dependencies: Record<string, unknown>, props = {}) {
      const { descriptor } = parse(readFileSync(file, 'utf8'), { filename: file.pathname })
      const script = compileScript(descriptor, { id: 'document-progress-test' }).content
        .replace('__expose();', '')
        .replace('return __returned__', '__expose(__returned__); return __returned__')
      const compiled = f.evaluate(script, { vue, ...dependencies }, name => {
        if (name.endsWith('.vue')) return { default: {} }
        assert.fail(`Unexpected document progress dependency: ${name}`)
      })
      return f.mount(compiled.default, props)
    },
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}
const page = (id = '', total = id ? 1 : 0) => ({ data: { documents: id ? [{ id }] : [], total, page: 1, page_size: 25 } })
function dependencies(overrides: Record<string, unknown> = {}, messages: Array<{ kind: string; params?: object }> = []) {
  return {
    'vue-i18n': { useI18n: () => ({ t: (key: string, params?: object) => {
      if (params && (key.endsWith('.started') || key.endsWith('.startError'))) messages.push({ kind: key, params })
      return key
    } }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {} } },
    '@/api/system/documentProgress': {
      listDocumentProgress: async () => page(),
      getDocumentProgress: async () => ({ data: { document: { id: 'doc' }, failures: [] } }),
      startDocumentWiki: async () => ({ data: { requested: 1, started: 1, already_queued: 0 } }),
      ...overrides,
    },
  }
}

test('a current silent response releases an older visible refresh spinner', async t => {
  const f = fixture(t)
  const first = deferred<ReturnType<typeof page>>()
  const latest = deferred<ReturnType<typeof page>>()
  let calls = 0
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    listDocumentProgress: () => (++calls === 1 ? first.promise : latest.promise),
  }))
  assert.equal(vm.loading, true)
  const refresh = vm.reload(false)
  latest.resolve(page('latest'))
  await refresh
  const busyAfterCurrentResponse = vm.loading
  first.resolve(page('obsolete'))
  await flush()
  assert.equal(busyAfterCurrentResponse, false)
  assert.equal(vm.loading, false)
  assert.equal(vm.documents[0].id, 'latest')
})

test('stale list responses cannot overwrite newer document progress', async t => {
  const f = fixture(t)
  const first = deferred<ReturnType<typeof page>>()
  const second = deferred<ReturnType<typeof page>>()
  let calls = 0
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    listDocumentProgress: () => (++calls === 1 ? first.promise : second.promise),
  }))
  const refresh = vm.reload()
  second.resolve(page('current'))
  await refresh
  first.resolve(page('stale'))
  await flush()
  assert.equal(vm.documents[0].id, 'current')
  assert.equal(vm.loading, false)
})

test('detail requests keep the latest document and ignore results after unmount', async t => {
  const f = fixture(t)
  const first = deferred<any>()
  const second = deferred<any>()
  const { vm, close } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    getDocumentProgress: (id: string) => id === 'first' ? first.promise : second.promise,
  }))
  const old = vm.openDetail('first')
  const latest = vm.openDetail('second')
  second.resolve({ data: { document: { id: 'second' }, failures: [] } })
  await latest
  close()
  first.resolve({ data: { document: { id: 'first' }, failures: [] } })
  await old
  assert.equal(vm.detail.document.id, 'second')
})

test('Wiki starts validate counts, retain search scope and suppress duplicate clicks', async t => {
  const f = fixture(t)
  const accepted = deferred<any>()
  const writes: object[] = []
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    startDocumentWiki: (body: object) => { writes.push(JSON.parse(JSON.stringify(body))); return accepted.promise },
  }))
  vm.count = 101
  await vm.startWiki()
  assert.equal(writes.length, 0)
  vm.count = 2
  vm.searchDraft = '  scoped document  '
  vm.applySearch()
  const start = vm.startWiki()
  await vm.startWiki()
  assert.deepEqual(writes, [{ count: 2, search: 'scoped document' }])
  accepted.resolve({ data: { requested: 2, started: 2, already_queued: 0 } })
  await start
  vm.status = 'failed'
  await vm.startWiki()
  assert.equal(writes.length, 1)
})

test('single-document starts send only the selected identity and count one', async t => {
  const f = fixture(t)
  const writes: object[] = []
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    startDocumentWiki: async (body: object) => {
      writes.push(JSON.parse(JSON.stringify(body)))
      return { data: { requested: 1, started: 1, already_queued: 0 } }
    },
  }))
  vm.count = 25
  await vm.startWiki('selected-doc')
  assert.deepEqual(writes, [{ count: 1, knowledge_id: 'selected-doc' }])
})

test('partial queue failures report accepted work and refresh without automatic re-enqueue', async t => {
  const f = fixture(t)
  const messages: Array<{ kind: string; params?: object }> = []
  let writes = 0
  let reads = 0
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    listDocumentProgress: async () => { reads++; return page() },
    startDocumentWiki: async () => { writes++; throw { data: { started: 1 } } },
  }, messages))
  vm.count = 3
  await vm.startWiki()
  assert.equal(writes, 1)
  assert.ok(reads >= 2)
  assert.equal(messages.at(-1)?.kind, 'documentProgress.startError')
  assert.equal((messages.at(-1)?.params as { count: number }).count, 1)
  assert.equal(vm.starting, false)
})

test('shrinking live results clamp pagination before displaying an empty last page', async t => {
  const f = fixture(t)
  const pages: number[] = []
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    listDocumentProgress: async (query: { page: number }) => {
      pages.push(query.page)
      return query.page === 1 ? page('current') : page('', 1)
    },
  }))
  await flush()
  vm.page = 4
  await flush()
  await flush()
  assert.equal(vm.page, 1)
  assert.equal(vm.documents[0].id, 'current')
  assert.deepEqual(pages, [1, 4, 1])
})

test('silent background refresh updates data without flashing loading spinner', async t => {
  const f = fixture(t)
  let calls = 0
  const second = deferred<ReturnType<typeof page>>()
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    listDocumentProgress: () => (++calls === 1 ? Promise.resolve(page('first')) : second.promise),
  }))
  await flush()
  assert.equal(vm.loading, false)
  assert.equal(vm.documents[0].id, 'first')
  const bg = vm.reload(false)
  assert.equal(vm.loading, false)
  second.resolve(page('updated'))
  await bg
  assert.equal(vm.documents[0].id, 'updated')
  assert.equal(vm.loading, false)
})

test('batch start disables on empty results and reflects active search scope safely', async t => {
  const f = fixture(t)
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    listDocumentProgress: async () => page('', 0),
  }))
  await flush()
  assert.equal(vm.batchDisabled, true)
  assert.equal(vm.batchDisabledReason, 'documentProgress.batchDisabledEmpty')
  vm.status = 'failed'
  await flush()
  assert.equal(vm.batchDisabled, true)
  assert.equal(vm.batchDisabledReason, 'documentProgress.batchDisabledStatus')
  vm.status = 'unfinished'
  vm.count = undefined
  assert.equal(vm.safeCount, 1)
  assert.equal(vm.batchConfirmContent, 'documentProgress.confirmBatchAll')
  vm.searchDraft = 'kb-alpha'
  vm.applySearch()
  assert.equal(vm.batchConfirmContent, 'documentProgress.confirmBatchScoped')
})

test('knowledge-base console sends all reads and starts to its explicit scope', async t => {
  const calls: Array<{ action: string; scope?: string; body?: object }> = []
  const f = fixture(t)
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    listDocumentProgress: async (_params: object, scope?: string) => {
      calls.push({ action: 'list', scope }); return page('doc')
    },
    getDocumentProgress: async (_id: string, scope?: string) => {
      calls.push({ action: 'detail', scope }); return { data: { document: { id: 'doc' }, failures: [] } }
    },
    startDocumentWiki: async (body: object, scope?: string) => {
      calls.push({ action: 'start', scope, body: JSON.parse(JSON.stringify(body)) })
      return { data: { started: 1, already_queued: 0 } }
    },
  }), { knowledgeBaseId: 'kb-owned' })
  await flush()
  await vm.openDetail('doc')
  await vm.startWiki('doc')
  assert.ok(calls.some(c => c.action === 'list'))
  assert.ok(calls.some(c => c.action === 'detail'))
  assert.deepEqual(calls.find(c => c.action === 'start')?.body, { count: 1, knowledge_id: 'doc' })
  assert.ok(calls.every(c => c.scope === 'kb-owned'))
})

test('switching KB scope clears private rows and rejects stale list/detail responses', async t => {
  const f = fixture(t)
  const oldList = deferred<ReturnType<typeof page>>()
  const oldDetail = deferred<any>()
  const fresh = deferred<ReturnType<typeof page>>()
  const scopes: string[] = []
  const { vm } = f.component(new URL('./DocumentProgress.vue', import.meta.url), dependencies({
    listDocumentProgress: (_params: object, scope: string) => {
      scopes.push(scope); return scope === 'kb-old' ? oldList.promise : fresh.promise
    },
    getDocumentProgress: () => oldDetail.promise,
  }), { knowledgeBaseId: 'kb-old' })
  const detail = vm.openDetail('old-doc')
  vm.$.props.knowledgeBaseId = 'kb-new'
  await flush()
  assert.equal(vm.documents.length, 0)
  assert.equal(vm.detailVisible, false)
  assert.equal(vm.detail, undefined)
  fresh.resolve(page('new-doc'))
  await flush()
  oldList.resolve(page('private-old-doc'))
  oldDetail.resolve({ data: { document: { id: 'private-old-doc' }, failures: [] } })
  await detail
  await flush()
  assert.equal(vm.documents[0].id, 'new-doc')
  assert.equal(vm.detail, undefined)
  assert.deepEqual(scopes, ['kb-old', 'kb-new'])
})
