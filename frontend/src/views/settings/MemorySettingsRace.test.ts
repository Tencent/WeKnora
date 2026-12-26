import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { runInNewContext } from 'node:vm'
import { compileScript, compileTemplate, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

const componentFile = new URL('./MemorySettings.vue', import.meta.url)
const source = readFileSync(componentFile, 'utf8')
const { descriptor } = parse(source, { filename: componentFile.pathname })
const script = compileScript(descriptor, { id: 'memory-settings-race' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const template = descriptor.template?.content ?? ''
const compiledTemplate = compileTemplate({
  source: template,
  filename: componentFile.pathname,
  id: 'memory-settings-race',
  compilerOptions: { expressionPlugins: ['typescript'] },
}).code

const PAGE_SIZE = 20
const COUNT_LIMIT = 1

type Kind = 'items' | 'topics' | 'documents'
type Totals = Partial<Record<'active' | 'pending' | 'superseded' | 'archived' | 'tracking' | 'documents', number>>

interface Call {
  name: string
  args: any[]
  settled: boolean
  resolve(value?: unknown): void
  reject(reason?: unknown): void
}

function settings(overrides: Record<string, unknown> = {}) {
  return {
    workspace_enabled: true,
    user_enabled: true,
    effective: true,
    write_mode: 'auto',
    item_count: 0,
    max_items: 100,
    ...overrides,
  }
}

function item(id: string, status = 'active') {
  return { id, kind: 'fact', content: `content-${id}`, topic: '', importance: 3, origin: 'manual', status, valid_from: '' }
}

function topic(id: string) {
  return { id, topic: `topic-${id}`, aliases: [], hits: 1, threshold: 3, last_seen_at: '' }
}

function doc(id: string) {
  return { id, knowledge_id: `k-${id}`, knowledge_base_id: `kb-${id}`, title: `doc-${id}`, hits: 1, last_used_at: '' }
}

const ids = (rows: Array<{ id: string }>) => Array.from(rows, row => row.id)

const defaultResponses: Record<string, (args: any[]) => unknown> = {
  getMemorySettings: () => ({ success: true, data: settings() }),
  listMemoryItems: () => ({ success: true, data: [], total: 0 }),
  listMemoryTopics: () => ({ success: true, data: [], total: 0 }),
  listMemoryDocuments: () => ({ success: true, data: [], total: 0 }),
  updateMemoryEnabled: args => ({ success: true, data: settings({ user_enabled: args[0] }) }),
  clearMemoryItems: () => ({ success: true, removed: 2 }),
  consolidateMemory: () => ({ success: true, data: { merged: 1, demoted: 0, expired: 0 } }),
  exportMemoryItems: () => ({ success: true, total: 0, data: [] }),
}

const apiNames = [
  'clearMemoryItems', 'consolidateMemory', 'createMemoryItem', 'confirmMemoryItem', 'deleteMemoryDocument',
  'deleteMemoryItem', 'deleteMemoryTopic', 'exportMemoryItems', 'getMemorySettings', 'listMemoryDocuments',
  'listMemoryItems', 'listMemoryTopics', 'promoteMemoryTopic', 'rejectMemoryItem', 'updateMemoryEnabled',
  'updateMemoryItem',
]

function mountMemory(t: TestContext) {
  const calls: Call[] = []
  const toasts: Array<{ type: string, message: string }> = []
  const anchors: Array<{ href: string, download: string, clicks: number, click(): void }> = []
  const api: Record<string, (...args: any[]) => Promise<unknown>> = {}
  /** API names that throw synchronously, which escapes the per-request catch blocks. */
  const syncFail = new Set<string>()
  for (const name of apiNames) {
    api[name] = (...args: any[]) => {
      if (syncFail.has(name)) throw new Error(`${name} threw`)
      let resolve!: (value: unknown) => void
      let reject!: (reason?: unknown) => void
      const promise = new Promise<unknown>((res, rej) => {
        resolve = res
        reject = rej
      })
      const call: Call = {
        name,
        args,
        settled: false,
        resolve(value) {
          call.settled = true
          resolve(value === undefined ? (defaultResponses[name]?.(args) ?? { success: true }) : value)
        },
        reject(reason = new Error(`${name} failed`)) {
          call.settled = true
          reject(reason)
        },
      }
      calls.push(call)
      return promise
    }
  }
  const toast = (type: string) => (message: string) => { toasts.push({ type, message }) }
  const testDocument = {
    documentElement: { clientHeight: 900 },
    querySelector: () => null,
    createElement() {
      const anchor = { href: '', download: '', clicks: 0, click() { anchor.clicks += 1 } }
      anchors.push(anchor)
      return anchor
    },
  }
  class TestBlob {
    constructor(readonly parts: unknown[], readonly options: unknown) {}
  }

  const f = fixture(t)
  // The fixture evaluates the SFC in a separate realm, so forward browser globals explicitly.
  const component = f.evaluate(`Object.assign(globalThis, require('test:globals'))\n${script}`, {
    'test:globals': {
      document: testDocument,
      Blob: TestBlob,
      URL: { createObjectURL: () => 'blob:memory', revokeObjectURL() {} },
    },
    vue,
    'vue-router': { useRouter: () => ({ push() {} }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-vue-next': {
      MessagePlugin: { success: toast('success'), error: toast('error'), warning: toast('warning'), info: toast('info') },
    },
    '@/api/memory': api,
  }).default
  const { vm, close } = f.mount(component)

  const pending = (predicate: (call: Call) => boolean) => calls.filter(call => !call.settled && predicate(call))
  const isList = (kind: Kind, status?: string) => (call: Call) => {
    const names: Record<Kind, string> = { items: 'listMemoryItems', topics: 'listMemoryTopics', documents: 'listMemoryDocuments' }
    return call.name === names[kind]
      && call.args[0]?.limit === PAGE_SIZE
      && (status === undefined || call.args[0]?.status === status)
  }
  const isCount = (name: string, status?: string) => (call: Call) =>
    call.name === name && call.args[0]?.limit === COUNT_LIMIT && (status === undefined || call.args[0]?.status === status)
  const named = (name: string) => calls.filter(call => call.name === name)

  const h = {
    vm,
    close,
    calls,
    toasts,
    anchors,
    syncFail,
    named,
    lists: (kind: Kind, status?: string) => calls.filter(isList(kind, status)),
    pendingLists: (kind: Kind, status?: string) => pending(isList(kind, status)),
    /** The nth loadCounts invocation's requests, for one status or tracking/documents. */
    countCall(key: keyof Totals, index: number) {
      const matcher = key === 'tracking' ? isCount('listMemoryTopics')
        : key === 'documents' ? isCount('listMemoryDocuments')
          : isCount('listMemoryItems', key)
      return calls.filter(matcher)[index]
    },
    async settleCounts(index: number, totals: Totals) {
      for (const key of ['active', 'pending', 'superseded', 'archived', 'tracking', 'documents'] as const) {
        h.countCall(key, index).resolve({ success: true, data: [], total: totals[key] ?? 0 })
      }
      await flush()
    },
    /** Resolve every request still waiting with its default response. */
    async drain() {
      for (let round = 0; round < 5; round += 1) {
        const open = calls.filter(call => !call.settled)
        if (open.length === 0) break
        open.forEach(call => call.resolve())
        await flush()
      }
    },
    /** Settle the mounted load and drop the request log so tests only see what they trigger. */
    async boot(options: { items?: ReturnType<typeof item>[], total?: number, settings?: Record<string, unknown> } = {}) {
      calls[0].resolve({ success: true, data: settings(options.settings) })
      await flush()
      const first = h.pendingLists('items', 'active')[0]
      first.resolve({ success: true, data: options.items ?? [], total: options.total ?? options.items?.length ?? 0 })
      await h.drain()
      calls.length = 0
    },
    /** Switch to a tab and settle every request it started. */
    async goTo(tab: string, rows: Array<{ id: string }> = [], total = rows.length) {
      const navigation = vm.handleTabChange(tab)
      const kind: Kind = tab === 'tracking' ? 'topics' : tab === 'documents' ? 'documents' : 'items'
      h.pendingLists(kind).at(-1)!.resolve({ success: true, data: rows, total })
      // Keep the badge counts consistent with what the list just reported.
      pending(isCount('listMemoryTopics')).forEach(call => call.resolve({
        success: true, data: [], total: tab === 'tracking' ? total : vm.trackingCount,
      }))
      pending(isCount('listMemoryDocuments')).forEach(call => call.resolve({
        success: true, data: [], total: tab === 'documents' ? total : vm.documentCount,
      }))
      await h.drain()
      await navigation
      calls.length = 0
    },
  }
  return h
}

type Harness = ReturnType<typeof mountMemory>

function state(vm: any) {
  return {
    items: ids(vm.items),
    topics: ids(vm.topics),
    documents: ids(vm.documents),
    total: vm.total,
    trackingTotal: vm.trackingTotal,
    documentTotal: vm.documentTotal,
    trackingCount: vm.trackingCount,
    documentCount: vm.documentCount,
    counts: { ...vm.counts },
    tab: vm.tab,
    page: vm.page,
    loading: vm.loading,
    creating: vm.creating,
    clearing: vm.clearing,
    consolidating: vm.consolidating,
    exporting: vm.exporting,
    enabledSaving: vm.enabledSaving,
    savingEditId: vm.savingEditId,
    busyIds: Array.from(vm.busyIds as Set<string>).sort(),
    editingId: vm.editingId,
    addVisible: vm.addVisible,
    draftKind: vm.draftKind,
    draftContent: vm.draftContent,
    editingContent: vm.editingContent,
    editingImportance: vm.editingImportance,
    userEnabled: vm.userEnabled,
    settings: vm.settings ? { ...vm.settings } : null,
  }
}

/**
 * Open the add popup and the edit popup of row a1 with non-default drafts, so a
 * state snapshot can prove that no late work resets or rewrites them.
 * The add popup is opened first: its watcher clears the draft on every open.
 */
async function openNonDefaultDrafts(h: Harness) {
  h.vm.addVisible = true
  await flush()
  h.vm.draftKind = 'preference'
  h.vm.draftContent = 'draft-unmount'
  h.vm.editingId = 'a1'
  h.vm.editingContent = 'edit-unmount'
  h.vm.editingImportance = 5
}

test('tab switches drop the slow previous tab and keep loading until the newest request settles', async t => {
  const h = mountMemory(t)
  await h.boot({ items: [item('a0')] })
  void h.vm.handleTabChange('active')
  void h.vm.handleTabChange('pending')
  const [slow, fast] = h.pendingLists('items')
  assert.deepEqual([slow.args[0].status, fast.args[0].status], ['active', 'pending'])

  slow.resolve({ success: true, data: [item('a1')], total: 1 })
  await flush()
  assert.deepEqual(ids(h.vm.items), ['a0'], 'the stale response must not be written')
  assert.equal(h.vm.loading, true, 'an old request must not clear the newest loading state')

  fast.resolve({ success: true, data: [item('p1', 'pending')], total: 1 })
  await flush()
  assert.deepEqual(ids(h.vm.items), ['p1'])
  assert.equal(h.vm.loading, false)

  void h.vm.handleTabChange('active')
  void h.vm.handleTabChange('pending')
  const [slow2, fast2] = h.pendingLists('items')
  fast2.resolve({ success: true, data: [item('p2', 'pending')], total: 1 })
  await flush()
  slow2.resolve({ success: true, data: [item('a2')], total: 1 })
  await flush()
  assert.deepEqual(ids(h.vm.items), ['p2'], 'a late active response must lose to the newer pending tab')
  assert.equal(h.vm.loading, false)
})

test('a stale page failure keeps the current list, counts and loading state', async t => {
  const h = mountMemory(t)
  await h.boot({ items: [item('a1')] })
  void h.vm.handlePageChange(2)
  void h.vm.handlePageChange(3)
  let [stale, current] = h.pendingLists('items')
  assert.deepEqual([stale.args[0].offset, current.args[0].offset], [PAGE_SIZE, PAGE_SIZE * 2])
  stale.reject()
  await flush()
  assert.deepEqual(ids(h.vm.items), ['a1'])
  assert.equal(h.vm.loading, true)
  current.resolve({ success: true, data: [item('a3')], total: 45 })
  await flush()
  assert.deepEqual(ids(h.vm.items), ['a3'])
  assert.equal(h.vm.loading, false)

  await h.goTo('tracking', [topic('t1')], 5)
  void h.vm.handlePageChange(2)
  void h.vm.handlePageChange(3);
  [stale, current] = h.pendingLists('topics')
  stale.reject()
  await flush()
  assert.deepEqual(ids(h.vm.topics), ['t1'], 'a stale failure must not clear topics')
  assert.equal(h.vm.trackingCount, 5, 'a stale failure must not zero the tracking count')
  assert.equal(h.vm.documentCount, 0)
  assert.equal(h.vm.loading, true)
  current.resolve({ success: true, data: [topic('t3')], total: 6 })
  await flush()
  assert.deepEqual(ids(h.vm.topics), ['t3'])
  assert.equal(h.vm.trackingCount, 6)
  assert.equal(h.vm.loading, false)

  await h.goTo('documents', [doc('d1')], 4)
  void h.vm.handlePageChange(2)
  void h.vm.handlePageChange(3);
  [stale, current] = h.pendingLists('documents')
  stale.reject()
  await flush()
  assert.deepEqual(ids(h.vm.documents), ['d1'])
  assert.equal(h.vm.documentCount, 4)
  assert.equal(h.vm.trackingCount, 6, 'a documents failure must not touch the tracking count')
  current.resolve({ success: true, data: [doc('d3')], total: 7 })
  await flush()
  assert.equal(h.vm.documentCount, 7)
})

test('the newest loadCounts wins and counts shared with list loads never overwrite newer data', async t => {
  const h = mountMemory(t)
  await h.boot()
  void h.vm.reload()
  void h.vm.reload()
  await h.settleCounts(1, { active: 7, pending: 2, superseded: 1, archived: 1, tracking: 5, documents: 6 })
  await h.settleCounts(0, { active: 3, pending: 9, superseded: 9, archived: 9, tracking: 1, documents: 1 })
  assert.deepEqual({ ...h.vm.counts }, { active: 7, pending: 2, superseded: 1, archived: 1 })
  assert.equal(h.vm.trackingCount, 5)
  assert.equal(h.vm.documentCount, 6)

  // The counts request is newer than the tracking list: its total must survive the late list.
  await h.goTo('tracking', [topic('t1')], 5)
  void h.vm.reload()
  h.pendingLists('topics')[0].resolve({ success: true, data: [topic('t2')], total: 9 })
  await h.settleCounts(0, { tracking: 11, documents: 12 })
  assert.deepEqual(ids(h.vm.topics), ['t2'])
  assert.equal(h.vm.trackingCount, 11)
  assert.equal(h.vm.documentCount, 12)

  // The tracking list is newer than the counts request: the late counts must not clobber its total.
  void h.vm.loadCounts()
  void h.vm.handlePageChange(2)
  h.pendingLists('topics')[0].resolve({ success: true, data: [topic('t3')], total: 9 })
  await flush()
  assert.equal(h.vm.trackingCount, 9)
  await h.settleCounts(1, { active: 4, tracking: 2, documents: 3 })
  assert.equal(h.vm.trackingCount, 9)
  assert.equal(h.vm.documentCount, 3)
  assert.equal(h.vm.counts.active, 4, 'status counts only have one writer and still update')

  await h.goTo('documents', [doc('d1')], 3)
  void h.vm.loadCounts()
  void h.vm.handlePageChange(2)
  h.pendingLists('documents')[0].resolve({ success: true, data: [doc('d2')], total: 8 })
  await flush()
  await h.settleCounts(0, { tracking: 5, documents: 1 })
  assert.equal(h.vm.documentCount, 8)
  assert.equal(h.vm.trackingCount, 5)
})

test('loadSettings cannot overwrite a newer switch save and the switch locks while saving', async t => {
  const h = mountMemory(t)
  await h.boot({ settings: { user_enabled: false, effective: false } })
  assert.equal(h.vm.canWrite, false)
  assert.match(template, /:disabled="!settings \|\| !settings\.workspace_enabled \|\| enabledSaving"/)
  assert.match(template, /:loading="enabledSaving"/)

  void h.vm.loadSettings()
  const [before] = h.named('getMemorySettings')
  h.vm.userEnabled = true
  const saving = h.vm.handleEnabledChange(true)
  assert.equal(h.vm.enabledSaving, true)
  void h.vm.handleEnabledChange(false)
  assert.equal(h.named('updateMemoryEnabled').length, 1, 'a second toggle while saving must be ignored')

  void h.vm.loadSettings()
  const [, during] = h.named('getMemorySettings')
  before.resolve({ success: true, data: settings({ user_enabled: false, effective: false }) })
  during.resolve({ success: true, data: settings({ user_enabled: false, effective: false }) })
  await flush()
  assert.equal(h.vm.userEnabled, true)
  assert.equal(h.vm.settings.effective, false, 'reads that overlap the save are discarded')

  h.named('updateMemoryEnabled')[0].resolve()
  await saving
  assert.equal(h.vm.userEnabled, true)
  assert.equal(h.vm.settings.user_enabled, true)
  assert.equal(h.vm.canWrite, true)
  assert.equal(h.vm.enabledSaving, false)

  // A read that began before the save and resolves after it is still stale.
  void h.vm.loadSettings()
  const late = h.named('getMemorySettings').at(-1)!
  const second = h.vm.handleEnabledChange(false)
  h.named('updateMemoryEnabled')[1].resolve()
  await second
  late.resolve({ success: true, data: settings({ user_enabled: true }) })
  await flush()
  assert.equal(h.vm.userEnabled, false)
  assert.equal(h.vm.settings.user_enabled, false)
  assert.deepEqual(h.toasts.map(toast => toast.type), ['success', 'success'])
})

test('a failed switch save rolls back to the last confirmed value, not the negation', async t => {
  const h = mountMemory(t)
  await h.boot({ settings: { user_enabled: true } })
  const saving = h.vm.handleEnabledChange(true)
  h.named('updateMemoryEnabled')[0].reject(new Error('boom'))
  await saving
  assert.equal(h.vm.userEnabled, true, 'the confirmed value is true, so !value would be wrong')
  assert.equal(h.vm.enabledSaving, false)
  assert.deepEqual(h.toasts.map(toast => toast.type), ['error'])

  h.vm.userEnabled = false
  const again = h.vm.handleEnabledChange(false)
  h.named('updateMemoryEnabled')[1].reject(new Error('boom'))
  await again
  assert.equal(h.vm.userEnabled, true)
})

for (const view of ['tracking', 'documents'] as const) {
  for (const action of ['save', 'delete'] as const) {
    test(`${action} followed by a switch to ${view} refreshes that view without a status query`, async t => {
      const h = mountMemory(t)
      await h.boot({ items: [item('a1'), item('a2')] })
      let mutation: Promise<void>
      if (action === 'save') {
        h.vm.startEdit(h.vm.items[0])
        mutation = h.vm.handleSaveEdit(h.vm.items[0])
      } else {
        mutation = h.vm.handleDelete(h.vm.items[0])
      }
      const call = h.named(action === 'save' ? 'updateMemoryItem' : 'deleteMemoryItem')[0]
      void h.vm.handleTabChange(view)
      call.resolve()
      await flush()
      await h.drain()
      await mutation
      const statuses = h.named('listMemoryItems').map(request => request.args[0].status)
      assert.ok(!statuses.includes(view), `listMemoryItems was called with ${view}`)
      const target = view === 'tracking' ? 'listMemoryTopics' : 'listMemoryDocuments'
      assert.equal(h.named(target).filter(request => request.args[0].limit === PAGE_SIZE).length, 2)
      assert.equal(h.vm.tab, view)
    })
  }
}

test('saving row A while opening row B keeps B open and duplicate submits send one request', async t => {
  const h = mountMemory(t)
  await h.boot({ items: [item('a1'), item('a2')] })
  const [a, b] = h.vm.items
  h.vm.startEdit(a)
  h.vm.editingContent = 'edited a'
  const saving = h.vm.handleSaveEdit(a)
  void h.vm.handleSaveEdit(a)
  void h.vm.handleSaveEdit(b)
  assert.equal(h.named('updateMemoryItem').length, 1, 'Ctrl+Enter and button clicks share one lock')
  assert.equal(h.vm.savingEditId, 'a1')
  assert.match(template, /:disabled="!editingContent\.trim\(\) \|\| Boolean\(savingEditId\)"/)
  assert.match(template, /:loading="savingEditId === item\.id"/)

  h.vm.closeEdit('a1')
  assert.equal(h.vm.editingId, 'a1', 'a row that is saving cannot be closed')
  h.vm.startEdit(b)
  assert.equal(h.vm.savingEditId, 'a1')
  h.vm.closeEdit('a2')
  assert.equal(h.vm.editingId, '', 'the global save lock of A must not trap B in an open popup (cancel / Esc)')
  h.vm.startEdit(b)
  assert.equal(h.vm.editingId, 'a2')
  h.named('updateMemoryItem')[0].resolve()
  await flush()
  assert.equal(h.vm.editingId, 'a2', 'the save of A must not close the popup for B')
  await h.drain()
  await saving
  assert.equal(h.vm.savingEditId, '')
  assert.deepEqual(h.toasts.map(toast => toast.type), ['success'])
})

test('navigation clears the edit state and refreshes drop a row that disappeared', async t => {
  const h = mountMemory(t)
  await h.boot({ items: [item('a1'), item('a2')] })
  h.vm.startEdit(h.vm.items[0])
  await h.goTo('tracking', [topic('t1')])
  assert.equal(h.vm.editingId, '')
  await h.goTo('active', [item('a1'), item('a2')])
  assert.equal(h.vm.editingId, '', 'coming back must not reopen the popup')

  h.vm.startEdit(h.vm.items[0])
  void h.vm.handlePageChange(2)
  assert.equal(h.vm.editingId, '')
  await h.drain()
  h.calls.length = 0

  await h.goTo('active', [item('a1'), item('a2')])
  h.vm.startEdit(h.vm.items[1])
  void h.vm.loadList()
  h.pendingLists('items')[0].resolve({ success: true, data: [item('a1')], total: 1 })
  await flush()
  assert.equal(h.vm.editingId, '', 'the edited row is gone from the refreshed list')

  // The row that is mid-save is kept until its own save settles.
  h.vm.startEdit(h.vm.items[0])
  const saving = h.vm.handleSaveEdit(h.vm.items[0])
  void h.vm.loadList()
  h.pendingLists('items').at(-1)!.resolve({ success: true, data: [item('a9')], total: 1 })
  await flush()
  assert.equal(h.vm.editingId, 'a1')
  h.named('updateMemoryItem')[0].resolve()
  await flush()
  await h.drain()
  await saving
  assert.equal(h.vm.editingId, '')
})

test('create and promote keep the tab the user moved to and only an unmoved tab returns to active', async t => {
  const h = mountMemory(t)
  await h.boot({ items: [item('a1')] })
  h.vm.draftContent = 'remember me'
  const creating = h.vm.handleCreate()
  void h.vm.handleCreate()
  assert.equal(h.named('createMemoryItem').length, 1, 'create is locked while submitting')
  assert.equal(h.vm.creating, true)
  assert.match(template, /:disabled="!draftContent\.trim\(\) \|\| creating"/)
  void h.vm.handleTabChange('pending')
  h.named('createMemoryItem')[0].resolve()
  await flush()
  assert.equal(h.vm.tab, 'pending', 'the tab the user chose is not hijacked')
  assert.ok(h.pendingLists('items', 'pending').length >= 1)
  await h.drain()
  await creating
  assert.equal(h.vm.creating, false)
  assert.ok(h.named('getMemorySettings').length >= 1, 'settings are reloaded after a create')
  assert.equal(h.vm.draftContent, '')

  // With no navigation in between, the add flow still lands on active.
  h.vm.draftContent = 'second'
  const plain = h.vm.handleCreate()
  h.named('createMemoryItem')[1].resolve()
  await flush()
  assert.equal(h.vm.tab, 'active')
  await h.drain()
  await plain

  await h.goTo('tracking', [topic('t1')])
  const promoting = h.vm.handlePromoteTopic(h.vm.topics[0])
  void h.vm.handlePromoteTopic(h.vm.topics[0])
  assert.equal(h.named('promoteMemoryTopic').length, 1)
  void h.vm.handleTabChange('documents')
  h.named('promoteMemoryTopic')[0].resolve()
  await flush()
  assert.equal(h.vm.tab, 'documents')
  assert.ok(h.pendingLists('documents').length >= 1)
  await h.drain()
  await promoting

  await h.goTo('tracking', [topic('t2')])
  const direct = h.vm.handlePromoteTopic(h.vm.topics[0])
  h.named('promoteMemoryTopic').at(-1)!.resolve()
  await flush()
  assert.equal(h.vm.tab, 'active')
  await h.drain()
  await direct
})

test('a reopened add popup keeps its new draft when an older create succeeds', async t => {
  const h = mountMemory(t)
  await h.boot()
  h.vm.addVisible = true
  await flush()
  h.vm.draftContent = 'old'
  const creating = h.vm.handleCreate()
  h.vm.addVisible = false
  await flush()
  h.vm.addVisible = true
  await flush()
  assert.equal(h.vm.draftContent, '', 'opening the popup starts a fresh draft')
  h.vm.draftContent = 'new'
  h.named('createMemoryItem')[0].resolve()
  await flush()
  await h.drain()
  await creating
  assert.equal(h.vm.draftContent, 'new')
  assert.equal(h.vm.addVisible, true)
})

const rowActions = [
  ['confirmMemoryItem', 'handleConfirm', () => item('p1', 'pending')],
  ['rejectMemoryItem', 'handleReject', () => item('p1', 'pending')],
  ['promoteMemoryTopic', 'handlePromoteTopic', () => topic('t1')],
  ['deleteMemoryTopic', 'handleDismissTopic', () => topic('t1')],
  ['deleteMemoryDocument', 'handleStopTrackingDocument', () => doc('d1')],
  ['deleteMemoryItem', 'handleDelete', () => item('a1')],
] as const

for (const [apiName, handler, make] of rowActions) {
  test(`${handler} locks per row id and releases the lock on success and failure`, async t => {
    const h = mountMemory(t)
    await h.boot()
    const row = make()
    const first = h.vm[handler](row)
    void h.vm[handler](row)
    assert.equal(h.named(apiName).length, 1, 'double click sends one request')
    assert.equal(h.vm.busyIds.has(row.id), true)
    void h.vm[handler]({ ...row, id: 'other' })
    assert.equal(h.named(apiName).length, 2, 'other rows are independent')

    h.named(apiName)[0].reject(new Error('nope'))
    h.named(apiName)[1].reject(new Error('nope'))
    await first
    await flush()
    assert.equal(h.vm.busyIds.has(row.id), false)
    assert.equal(h.vm.busyIds.has('other'), false)
    assert.deepEqual(h.toasts.map(toast => toast.type), ['error', 'error'])

    const retry = h.vm[handler](row)
    h.named(apiName)[2].resolve()
    await flush()
    await h.drain()
    await retry
    assert.equal(h.vm.busyIds.has(row.id), false)
    assert.equal(h.toasts.at(-1)!.type, 'success')
  })
}

test('templates bind row actions and global actions to their locks', () => {
  assert.match(template, /:disabled="!canWrite \|\| busyIds\.has\(item\.id\)"/)
  assert.match(template, /:disabled="!canWrite \|\| busyIds\.has\(topic\.id\)"/)
  assert.match(template, /:disabled="busyIds\.has\(doc\.id\)"/)
  assert.match(template, /:disabled="clearing \|\| \(totalAll === 0 && trackingCount === 0 && documentCount === 0\)"/)
  assert.match(template, /:loading="clearing"/)
  assert.match(template, /:loading="exporting"/)
  assert.match(template, /:loading="consolidating"/)
})

test('clear, consolidate and export ignore re-entry while running', async t => {
  const h = mountMemory(t)
  await h.boot()
  const clearing = h.vm.handleClear()
  void h.vm.handleClear()
  assert.equal(h.named('clearMemoryItems').length, 1)
  assert.equal(h.vm.clearing, true)
  h.named('clearMemoryItems')[0].resolve()
  await flush()
  await h.drain()
  await clearing
  assert.equal(h.vm.clearing, false)
  assert.ok(h.named('getMemorySettings').length >= 1)

  const consolidating = h.vm.handleConsolidate()
  void h.vm.handleConsolidate()
  assert.equal(h.named('consolidateMemory').length, 1)
  h.named('consolidateMemory')[0].resolve()
  await flush()
  await h.drain()
  await consolidating
  assert.equal(h.vm.consolidating, false)

  const exporting = h.vm.handleExport()
  void h.vm.handleExport()
  assert.equal(h.named('exportMemoryItems').length, 1)
  assert.equal(h.vm.exporting, true)
  h.named('exportMemoryItems')[0].resolve()
  await exporting
  assert.equal(h.vm.exporting, false)
  assert.equal(h.anchors.length, 1)
  assert.equal(h.anchors[0].clicks, 1)
})

test('a consolidate refresh happens after the toast and a failed export reports an error', async t => {
  const h = mountMemory(t)
  await h.boot()
  const consolidating = h.vm.handleConsolidate()
  h.named('consolidateMemory')[0].resolve()
  await flush()
  assert.deepEqual(h.toasts.map(toast => toast.type), ['success'], 'the toast does not wait for the refresh')
  await h.drain()
  await consolidating

  const exporting = h.vm.handleExport()
  h.named('exportMemoryItems')[0].reject(new Error('export failed'))
  await exporting
  assert.equal(h.toasts.at(-1)!.type, 'error')
  assert.equal(h.anchors.length, 0)
})

test('an export that finishes after unmount does not create or click a download link', async t => {
  const h = mountMemory(t)
  await h.boot({ items: [item('a1')], total: 1 })
  await openNonDefaultDrafts(h)
  const exporting = h.vm.handleExport()
  h.close()
  const before = state(h.vm)
  h.named('exportMemoryItems')[0].resolve()
  await exporting
  assert.equal(h.anchors.length, 0)
  assert.equal(h.vm.exporting, true, 'the export lock stays frozen after unmount')
  assert.deepEqual(state(h.vm), before)
  await h.vm.handleExport()
  assert.equal(h.named('exportMemoryItems').length, 1, 'an unmounted component starts no export')
})

test('an export that fails after unmount stays silent', async t => {
  const failing = mountMemory(t)
  await failing.boot({ items: [item('a1')], total: 1 })
  await openNonDefaultDrafts(failing)
  const failed = failing.vm.handleExport()
  failing.close()
  const before = state(failing.vm)
  failing.named('exportMemoryItems')[0].reject(new Error('late'))
  await failed
  assert.deepEqual(failing.toasts, [], 'a read that fails after unmount stays silent')
  assert.equal(failing.vm.exporting, true)
  assert.deepEqual(state(failing.vm), before)
})

type UnmountCase = {
  name: string
  api: string
  start: (h: Harness) => Promise<unknown>
  toast: string
  /** True while the in-flight lock this scenario takes is still held. */
  lock?: (vm: any) => boolean
}

const unmountCases: UnmountCase[] = [
  { name: 'create', api: 'createMemoryItem', toast: 'success', lock: vm => vm.creating, start: async h => { h.vm.draftContent = 'x'; return h.vm.handleCreate() } },
  { name: 'enable switch', api: 'updateMemoryEnabled', toast: 'success', lock: vm => vm.enabledSaving, start: h => h.vm.handleEnabledChange(false) },
  { name: 'save edit', api: 'updateMemoryItem', toast: 'success', lock: vm => vm.savingEditId === 'a1', start: async h => {
    h.vm.startEdit(h.vm.items[0])
    h.vm.editingContent = 'edited-unmount'
    h.vm.editingImportance = 4
    return h.vm.handleSaveEdit(h.vm.items[0])
  } },
  { name: 'delete', api: 'deleteMemoryItem', toast: 'success', lock: vm => vm.busyIds.has('a1'), start: h => h.vm.handleDelete(h.vm.items[0]) },
  { name: 'clear', api: 'clearMemoryItems', toast: 'success', lock: vm => vm.clearing, start: h => h.vm.handleClear() },
  { name: 'consolidate', api: 'consolidateMemory', toast: 'success', lock: vm => vm.consolidating, start: h => h.vm.handleConsolidate() },
  { name: 'confirm', api: 'confirmMemoryItem', toast: 'success', lock: vm => vm.busyIds.has('a1'), start: h => h.vm.handleConfirm(h.vm.items[0]) },
  { name: 'reject', api: 'rejectMemoryItem', toast: 'success', lock: vm => vm.busyIds.has('a1'), start: h => h.vm.handleReject(h.vm.items[0]) },
  { name: 'promote', api: 'promoteMemoryTopic', toast: 'success', lock: vm => vm.busyIds.has('t1'), start: h => h.vm.handlePromoteTopic(topic('t1')) },
  { name: 'dismiss', api: 'deleteMemoryTopic', toast: 'success', lock: vm => vm.busyIds.has('t1'), start: h => h.vm.handleDismissTopic(topic('t1')) },
  { name: 'stop tracking', api: 'deleteMemoryDocument', toast: 'success', lock: vm => vm.busyIds.has('d1'), start: h => h.vm.handleStopTrackingDocument(doc('d1')) },
]

for (const outcome of ['success', 'failure'] as const) {
  for (const scenario of unmountCases) {
    test(`${scenario.name} ${outcome} after unmount keeps its toast but starts no work and writes no state`, async t => {
      const h = mountMemory(t)
      await h.boot({ items: [item('a1')], total: 1 })
      await openNonDefaultDrafts(h)
      const run = scenario.start(h)
      h.close()
      // Taken after the lock was acquired and the component went away: from here
      // on every ref, lock and set must stay frozen.
      const before = state(h.vm)
      const requests = h.calls.length
      const call = h.named(scenario.api)[0]
      if (outcome === 'success') call.resolve()
      else call.reject(new Error('late failure'))
      await run
      await flush()
      assert.equal(h.calls.length, requests, 'no reload, loadSettings or other request after unmount')
      assert.deepEqual(h.toasts.map(toast => toast.type), [outcome === 'success' ? scenario.toast : 'error'])
      assert.deepEqual(state(h.vm), before)
      if (scenario.name === 'create') assert.equal(h.vm.draftContent, 'x')
      if (scenario.lock) assert.equal(scenario.lock(h.vm), true, 'the lock taken before unmount stays frozen')
      assert.deepEqual(ids(h.vm.items), ['a1'])
      assert.deepEqual(ids(h.vm.topics), [])
      assert.deepEqual(ids(h.vm.documents), [])
    })
  }
}

test('unmount while the initial settings load is pending never reloads the list', async t => {
  const h = mountMemory(t)
  assert.equal(h.calls.length, 1)
  h.close()
  h.calls[0].resolve({ success: true, data: settings() })
  await flush()
  assert.equal(h.calls.length, 1)
  assert.equal(h.vm.settings, null)
})

test('unmount discards late reads and further navigation starts nothing', async t => {
  const h = mountMemory(t)
  await h.boot({ items: [item('a1')], total: 1 })
  void h.vm.reload()
  void h.vm.loadSettings()
  await openNonDefaultDrafts(h)
  const before = state(h.vm)
  h.close()
  const requests = h.calls.length
  h.pendingLists('items')[0].resolve({ success: true, data: [item('late')], total: 9 })
  await h.settleCounts(0, { active: 9, tracking: 9, documents: 9 })
  h.named('getMemorySettings')[0].resolve({ success: true, data: settings({ user_enabled: false }) })
  await flush()
  assert.deepEqual(state(h.vm), { ...before, loading: before.loading })
  assert.equal(h.vm.loading, true, 'a late response must not close the loading state either')
  await h.vm.handleTabChange('pending')
  await h.vm.handlePageChange(2)
  await h.vm.reload()
  assert.equal(h.calls.length, requests)
  assert.deepEqual(h.toasts, [])
})

test('a failing refresh after a successful mutation is never reported as a failed mutation', async t => {
  const h = mountMemory(t)
  await h.boot({ items: [item('a1')], total: 1 })
  const deleting = h.vm.handleDelete(h.vm.items[0])
  h.named('deleteMemoryItem')[0].resolve()
  await flush()
  for (const call of h.calls.filter(request => !request.settled && request.name !== 'deleteMemoryItem')) {
    call.reject(new Error('refresh failed'))
  }
  await flush()
  await h.drain()
  await deleting
  assert.deepEqual(h.toasts.map(toast => toast.type), ['success'])
  assert.equal(h.vm.busyIds.has('a1'), false)
})

// ---------------------------------------------------------------------------
// Round 2
// ---------------------------------------------------------------------------

/** The compiled vnode props object of the textarea inside the edit popup. */
function editTextareaProps() {
  const popup = compiledTemplate.indexOf('memory-edit-popup')
  const start = compiledTemplate.indexOf('_createVNode(_component_t_textarea, {', popup)
  const end = compiledTemplate.indexOf('}, null, 8', start)
  assert.ok(popup >= 0 && start > popup && end > start, 'the edit textarea must be present in the compiled template')
  return compiledTemplate.slice(start, end)
}

/** Rebuild the exact listener the compiled template attaches to the edit textarea. */
function editKeydownListener(h: Harness, row: unknown) {
  const expression = /onKeydown: (.+)/.exec(editTextareaProps())?.[1].trim()
  assert.ok(expression, 'the edit textarea must have an onKeydown listener')
  return runInNewContext(`(${expression})`, { _ctx: h.vm, item: row }) as (value: string, context: { e: unknown }) => void
}

function keyEvent(init: Record<string, unknown>) {
  const event: any = {
    key: 'Enter', ctrlKey: false, metaKey: false, prevented: 0,
    preventDefault() { event.prevented += 1 },
    ...init,
  }
  return event
}

test('the edit textarea compiles to a single keydown function, never an array of handlers', () => {
  const props = editTextareaProps()
  assert.equal(props.match(/onKeydown/g)?.length, 1)
  assert.doesNotMatch(props, /onKeydown:\s*\[/, 'TDesign calls the prop directly, so an array throws ".call is not a function"')
  assert.match(props, /onKeydown: \(_value, context\) => _ctx\.handleEditKeydown\(context\.e, item\)/)
  assert.doesNotMatch(template, /@keydown\.enter/)
})

test('Ctrl+Enter and Meta+Enter save once through the real TDesign (value, { e }) keydown call', async t => {
  const h = mountMemory(t)
  await h.boot({ items: [item('a1')] })
  const row = h.vm.items[0]
  h.vm.startEdit(row)
  h.vm.editingContent = 'edited'
  const keydown = editKeydownListener(h, row)

  const plain = keyEvent({ key: 'Enter' })
  keydown('edited', { e: plain })
  keydown('edited', { e: keyEvent({ key: 'a', ctrlKey: true }) })
  keydown('edited', { e: keyEvent({ key: 'Escape', metaKey: true }) })
  assert.equal(h.named('updateMemoryItem').length, 0, 'only Ctrl/Cmd+Enter saves')
  assert.equal(plain.prevented, 0, 'a plain Enter keeps inserting a newline')

  const ctrl = keyEvent({ ctrlKey: true })
  keydown('edited', { e: ctrl })
  keydown('edited', { e: keyEvent({ ctrlKey: true }) })
  keydown('edited', { e: keyEvent({ metaKey: true }) })
  assert.equal(ctrl.prevented, 1)
  assert.equal(h.named('updateMemoryItem').length, 1, 'repeated presses while saving send one request')
  const [savedId, saved] = h.named('updateMemoryItem')[0].args
  assert.equal(savedId, 'a1')
  assert.equal(saved.content, 'edited')
  assert.equal(saved.importance, 3)

  h.named('updateMemoryItem')[0].resolve()
  await flush()
  await h.drain()
  assert.equal(h.vm.savingEditId, '')

  h.vm.startEdit(row)
  h.vm.editingContent = 'edited again'
  keydown('edited again', { e: keyEvent({ metaKey: true }) })
  assert.equal(h.named('updateMemoryItem').length, 2, 'Meta+Enter saves as well')
  assert.equal(h.named('updateMemoryItem')[1].args[1].content, 'edited again')
})

for (const view of ['tracking', 'documents'] as const) {
  const kind: Kind = view === 'tracking' ? 'topics' : 'documents'
  const row = () => (view === 'tracking' ? topic('x') : doc('x'))
  const badge = (vm: any) => (view === 'tracking' ? vm.trackingCount : vm.documentCount)
  const pager = (vm: any) => (view === 'tracking' ? vm.trackingTotal : vm.documentTotal)

  test(`${view} pager total follows its own list while the other count requests are still in flight`, async t => {
    const h = mountMemory(t)
    await h.boot()
    await h.goTo(view, [row()], 3)
    assert.equal(h.vm.listTotal, 3)

    void h.vm.reload()
    h.pendingLists(kind)[0].resolve({ success: true, data: [row()], total: 41 })
    await flush()
    assert.ok(h.calls.some(call => !call.settled && call.name === 'listMemoryItems'), 'status counts are still pending')
    assert.equal(h.vm.listTotal, 41, 'the pager must not wait for or lose to the badge counts')
    assert.equal(pager(h.vm), 41)
    assert.equal(badge(h.vm), 3, 'the badge only changes when its own counts request settles')

    await h.settleCounts(0, { tracking: 44, documents: 45 })
    assert.equal(h.vm.listTotal, 41)
    assert.equal(h.vm.trackingCount, 44)
    assert.equal(h.vm.documentCount, 45)
    await h.drain()

    // A failed list zeroes the pager immediately too, even though a newer counts request owns the badge.
    h.calls.length = 0
    void h.vm.reload()
    h.pendingLists(kind)[0].reject(new Error('down'))
    await flush()
    assert.equal(h.vm.listTotal, 0)
    assert.equal(pager(h.vm), 0)
    assert.equal(badge(h.vm), view === 'tracking' ? 44 : 45)
    assert.deepEqual(h.vm.topics.length + h.vm.documents.length, 0)
  })

  test(`an older ${view} list settling after a newer loadCounts cannot overwrite the badge`, async t => {
    const h = mountMemory(t)
    await h.boot()
    await h.goTo(view, [row()], 3)

    void h.vm.loadList()
    const older = h.pendingLists(kind).at(-1)!
    void h.vm.loadCounts()
    await h.settleCounts(0, { tracking: 11, documents: 12 })
    assert.equal(h.vm.trackingCount, 11)
    assert.equal(h.vm.documentCount, 12)

    older.resolve({ success: true, data: [row()], total: 9 })
    await flush()
    assert.equal(badge(h.vm), view === 'tracking' ? 11 : 12, 'the newer counts request owns the badge')
    assert.equal(h.vm.listTotal, 9, 'the list still owns the pager')

    // The same order with a failing older list must not zero the newer badge.
    void h.vm.loadList()
    const failing = h.pendingLists(kind).at(-1)!
    void h.vm.loadCounts()
    await h.settleCounts(1, { tracking: 21, documents: 22 })
    failing.reject(new Error('late'))
    await flush()
    assert.equal(badge(h.vm), view === 'tracking' ? 21 : 22)
    assert.equal(h.vm.listTotal, 0)
  })
}

type View = 'active' | 'pending' | 'tracking' | 'documents'

interface WriteCase {
  name: string
  api: string
  view: View
  /** Where a user who did not navigate ends up after the write. */
  landing: View
  rows: () => Array<{ id: string }>
  start: (h: Harness) => Promise<unknown>
}

const writeCases: WriteCase[] = [
  { name: 'promote topic', api: 'promoteMemoryTopic', view: 'tracking', landing: 'active', rows: () => [topic('t1')], start: async h => h.vm.handlePromoteTopic(h.vm.topics[0]) },
  { name: 'dismiss topic', api: 'deleteMemoryTopic', view: 'tracking', landing: 'tracking', rows: () => [topic('t1')], start: async h => h.vm.handleDismissTopic(h.vm.topics[0]) },
  { name: 'stop tracking document', api: 'deleteMemoryDocument', view: 'documents', landing: 'documents', rows: () => [doc('d1')], start: async h => h.vm.handleStopTrackingDocument(h.vm.documents[0]) },
  { name: 'confirm guess', api: 'confirmMemoryItem', view: 'pending', landing: 'pending', rows: () => [item('p1', 'pending')], start: async h => h.vm.handleConfirm(h.vm.items[0]) },
  { name: 'reject guess', api: 'rejectMemoryItem', view: 'pending', landing: 'pending', rows: () => [item('p1', 'pending')], start: async h => h.vm.handleReject(h.vm.items[0]) },
  { name: 'create', api: 'createMemoryItem', view: 'active', landing: 'active', rows: () => [item('a1')], start: async h => { h.vm.draftContent = 'x'; return h.vm.handleCreate() } },
  { name: 'clear', api: 'clearMemoryItems', view: 'active', landing: 'active', rows: () => [item('a1')], start: async h => h.vm.handleClear() },
  { name: 'consolidate', api: 'consolidateMemory', view: 'active', landing: 'active', rows: () => [item('a1')], start: async h => h.vm.handleConsolidate() },
]

const kindOf = (view: View): Kind => (view === 'tracking' ? 'topics' : view === 'documents' ? 'documents' : 'items')
const statusOf = (view: View) => (kindOf(view) === 'items' ? view : undefined)
const LISTS = ['listMemoryItems', 'listMemoryTopics', 'listMemoryDocuments']
const pageRequests = (calls: Call[]) => calls.filter(call => LISTS.includes(call.name) && call.args[0]?.limit === PAGE_SIZE)
const countRequests = (calls: Call[]) => calls.filter(call => LISTS.includes(call.name) && call.args[0]?.limit === COUNT_LIMIT)

/** Mount on the case's view with a full second page available. */
async function mountOn(t: TestContext, c: WriteCase) {
  const h = mountMemory(t)
  await h.boot({ items: [item('a1')], total: 45 })
  if (c.view !== 'active') await h.goTo(c.view, c.rows(), 45)
  return h
}

/** Settle everything that is in flight except the write under test. */
async function settleOthers(h: Harness, api: string) {
  for (let round = 0; round < 5; round += 1) {
    const open = h.calls.filter(call => !call.settled && call.name !== api)
    if (open.length === 0) return
    open.forEach(call => call.resolve())
    await flush()
  }
}

const moves = {
  page: (c: WriteCase) => ({
    go: (h: Harness) => h.vm.handlePageChange(2),
    tab: c.view, page: 2, kind: kindOf(c.view), status: statusOf(c.view), offset: PAGE_SIZE,
  }),
  tab: () => ({
    go: (h: Harness) => h.vm.handleTabChange('superseded'),
    tab: 'superseded', page: 1, kind: 'items' as Kind, status: 'superseded' as string | undefined, offset: 0,
  }),
}

for (const c of writeCases) {
  for (const move of ['page', 'tab'] as const) {
    test(`${c.name} that settles after the user ${move === 'page' ? 'went to page 2' : 'switched tab'} keeps that view and refreshes it at its offset`, async t => {
      const h = await mountOn(t, c)
      const expected = moves[move](c)
      const run = c.start(h)
      const navigation = expected.go(h)
      await settleOthers(h, c.api)
      await navigation
      assert.equal(h.vm.tab, expected.tab)
      assert.equal(h.vm.page, expected.page)

      const before = h.calls.length
      h.named(c.api)[0].resolve()
      await flush()
      const added = h.calls.slice(before)
      const lists = pageRequests(added)
      assert.equal(lists.length, 1, 'the write must refresh the view the user is looking at, exactly once')
      assert.equal(lists[0].name, { items: 'listMemoryItems', topics: 'listMemoryTopics', documents: 'listMemoryDocuments' }[expected.kind])
      assert.equal(lists[0].args[0].status, expected.status)
      assert.equal(lists[0].args[0].offset, expected.offset, 'the offset must not fall back to page 1')
      assert.equal(countRequests(added).length, 6, 'the badge counts are refreshed too')
      assert.equal(h.vm.tab, expected.tab)
      assert.equal(h.vm.page, expected.page)

      await h.drain()
      await run
      assert.equal(h.vm.tab, expected.tab, 'the tab the user chose is never overwritten')
      assert.equal(h.vm.page, expected.page, 'the page the user chose is never reset')
    })
  }

  test(`${c.name} without navigation restarts from page one on ${c.landing}`, async t => {
    const h = await mountOn(t, c)
    const paging = h.vm.handlePageChange(2)
    h.pendingLists(kindOf(c.view), statusOf(c.view)).at(-1)!.resolve({ success: true, data: c.rows(), total: 45 })
    await paging
    assert.equal(h.vm.page, 2)
    h.calls.length = 0

    const run = c.start(h)
    h.named(c.api)[0].resolve()
    await flush()
    assert.equal(h.vm.tab, c.landing)
    assert.equal(h.vm.page, 1)
    const lists = pageRequests(h.calls)
    assert.equal(lists.length, 1)
    assert.equal(lists[0].args[0].offset, 0)
    assert.equal(lists[0].args[0].status, statusOf(c.landing))
    await h.drain()
    await run
  })

  test(`${c.name}: a refresh that throws is logged and never shown as a failed write`, async t => {
    const errors = t.mock.method(console, 'error', () => {})
    const h = await mountOn(t, c)
    // loadCounts calls this outside every per-request catch, so the whole refresh rejects.
    h.syncFail.add('listMemoryTopics')
    const run = c.start(h)
    h.named(c.api)[0].resolve()
    await flush()
    for (const call of h.calls.filter(request => !request.settled && request.name !== c.api)) {
      call.reject(new Error('refresh failed'))
    }
    await flush()
    h.syncFail.clear()
    await h.drain()
    await run
    assert.ok(h.toasts.length >= 1)
    assert.ok(h.toasts.every(toast => toast.type !== 'error'), `unexpected error toast: ${JSON.stringify(h.toasts)}`)
    assert.ok(h.toasts.every(toast => !toast.message.includes('saveFailed')))
    assert.ok(
      errors.mock.calls.some(call => call.arguments[0] === 'Failed to refresh memories after change:'),
      'the refresh failure is logged',
    )
    assert.equal(h.vm.busyIds.size, 0)
    assert.deepEqual([h.vm.creating, h.vm.clearing, h.vm.consolidating], [false, false, false])
  })
}

test('a failed list refresh closes the edit draft so the row cannot pop it open when it comes back', async t => {
  t.mock.method(console, 'error', () => {})
  const h = mountMemory(t)
  await h.boot({ items: [item('a1'), item('a2')] })
  const [a1, a2] = h.vm.items
  h.vm.startEdit(a1)
  h.vm.editingContent = 'draft'
  void h.vm.loadList()
  h.pendingLists('items')[0].reject(new Error('down'))
  await flush()
  assert.deepEqual(ids(h.vm.items), [])
  assert.equal(h.vm.editingId, '')

  void h.vm.loadList()
  h.pendingLists('items')[0].resolve({ success: true, data: [a1, a2], total: 2 })
  await flush()
  assert.deepEqual(ids(h.vm.items), ['a1', 'a2'])
  assert.equal(h.vm.editingId, '', 'the stale draft must not reappear')

  // The row that is mid-save keeps its popup until its own save settles.
  h.vm.startEdit(a1)
  const saving = h.vm.handleSaveEdit(a1)
  void h.vm.loadList()
  h.pendingLists('items')[0].reject(new Error('down again'))
  await flush()
  assert.equal(h.vm.editingId, 'a1')
  h.named('updateMemoryItem')[0].resolve()
  await flush()
  await h.drain()
  await saving
  assert.equal(h.vm.editingId, '')
  assert.equal(h.vm.savingEditId, '')
})

const consolidateOutcomes = [
  { name: 'merged rows', result: { merged: 2, demoted: 0, expired: 0 }, type: 'success', message: 'memorySettings.consolidateSuccess' },
  { name: 'too_few_items', result: { merged: 0, demoted: 0, expired: 0, skipped: 'too_few_items' }, type: 'info', message: 'memorySettings.consolidateTooFewItems' },
  { name: 'no_candidates', result: { merged: 0, demoted: 0, expired: 0, skipped: 'no_candidates' }, type: 'info', message: 'memorySettings.consolidateNoCandidates' },
  { name: 'model_declined', result: { merged: 0, demoted: 0, expired: 0, skipped: 'model_declined' }, type: 'info', message: 'memorySettings.consolidateModelDeclined' },
  { name: 'too_soon', result: { merged: 0, demoted: 0, expired: 0, skipped: 'too_soon' }, type: 'info', message: 'memorySettings.consolidateTooSoon' },
  { name: 'nothing changed', result: { merged: 0, demoted: 0, expired: 0 }, type: 'info', message: 'memorySettings.consolidateNothing' },
  { name: 'an unknown skip reason', result: { merged: 0, demoted: 0, expired: 0, skipped: 'brand_new_reason' }, type: 'info', message: 'memorySettings.consolidateNothing' },
  { name: 'model_unavailable', result: { merged: 0, demoted: 0, expired: 0, skipped: 'model_unavailable' }, type: 'warning', message: 'memorySettings.consolidateModelUnavailable' },
] as const

for (const outcome of consolidateOutcomes) {
  test(`consolidate (${outcome.name}) shows its ${outcome.type} toast and refreshes while mounted`, async t => {
    const h = mountMemory(t)
    await h.boot({ items: [item('a1')], total: 1 })
    const run = h.vm.handleConsolidate()
    h.named('consolidateMemory')[0].resolve({ success: true, data: outcome.result })
    await flush()
    assert.deepEqual(h.toasts, [{ type: outcome.type, message: outcome.message }])
    assert.equal(pageRequests(h.calls).filter(call => !call.settled).length, 1, 'the list is refreshed after the toast')
    await h.drain()
    await run
    assert.equal(h.vm.consolidating, false)
  })

  test(`consolidate (${outcome.name}) after unmount still shows its ${outcome.type} toast but freezes all local state`, async t => {
    const h = mountMemory(t)
    await h.boot({ items: [item('a1')], total: 1 })
    await openNonDefaultDrafts(h)
    const run = h.vm.handleConsolidate()
    h.close()
    const before = state(h.vm)
    const requests = h.calls.length
    h.named('consolidateMemory')[0].resolve({ success: true, data: outcome.result })
    await run
    await flush()
    assert.deepEqual(h.toasts, [{ type: outcome.type, message: outcome.message }])
    assert.equal(h.calls.length, requests, 'no reload after unmount')
    assert.equal(h.vm.consolidating, true, 'the lock is not released after unmount')
    assert.deepEqual(state(h.vm), before)
  })
}
