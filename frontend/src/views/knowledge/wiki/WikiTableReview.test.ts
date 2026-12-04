import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import * as vue from 'vue'
import { compileScript, parse } from '@vue/compiler-sfc'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

const checked = '2026-12-05T00:00:00Z'
function deferred<T = unknown>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
function response(slug = 'spec/private', extra: Record<string, unknown> = {}) {
  return { success: true, data: { review_id: 'review-a', checked_at: checked, group_id: 'group-a',
    status: 'metadata_only', total: 1, unassociated: false,
    entries: [{ status: 'retained_protected_page_unchanged', reference: {
      protected_slug: slug, protected_page_id: 'private-page', protected_version: 7,
      generation_input_version: 0, checkpoint_key: 'private-checkpoint', result_sha256: 'private-result',
    } }], ...extra } }
}
function mount(t: TestContext, get: (...args: string[]) => Promise<unknown>) {
  const harness = fixture(t)
  const file = new URL('./WikiTableReview.vue', import.meta.url)
  const { descriptor } = parse(readFileSync(file, 'utf8'), { filename: file.pathname })
  const source = compileScript(descriptor, { id: 'strict-review-test' }).content
    .replace('__expose();', '')
    .replace('return __returned__', '__expose(__returned__); return __returned__')
  const component = harness.evaluate(source, {
    vue, 'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/wiki': { getStrictWikiTableReview: get },
  }).default
  component.render = () => null
  const props = vue.reactive({ knowledgeBaseId: 'kb-a', canEdit: true,
    blockedReason: 'strict_table_review_required', reviewId: 'review-a', checkedAt: checked })
  const child = vue.shallowRef<any>()
  // Root props are not treated as mutable component props by this harness.
  // A real reactive parent drives the child's prop updates and watcher epochs.
  const mounted = harness.mount({ setup: () => () => vue.h(component, { ...props, ref: child }) })
  return { props, get vm() { return child.value }, close: mounted.close }
}

test('strict review is manual, single-flight and keeps only bounded display metadata', async t => {
  const pending = deferred()
  const calls: string[][] = []
  const panel = mount(t, async (...args) => { calls.push(args); return pending.promise })
  assert.equal(calls.length, 0)
  const first = panel.vm.loadReview()
  await panel.vm.loadReview()
  assert.equal(calls.length, 1)
  assert.deepEqual(calls[0], ['kb-a', checked, 'review-a', ''])
  pending.resolve(response())
  await first
  assert.equal(panel.vm.busy, false)
  assert.deepEqual(JSON.parse(JSON.stringify(panel.vm.data.entries[0].reference)), {
    protected_slug: 'spec/private', protected_version: 7, generation_input_version: 0,
  })
  assert.ok(!JSON.stringify(panel.vm.data).includes('private-checkpoint'))
  assert.ok(!JSON.stringify(panel.vm.data).includes('private-result'))
})

test('ineligible management scopes cannot issue a request', async t => {
  for (const [key, value] of [
    ['knowledgeBaseId', ''], ['canEdit', false], ['blockedReason', 'other'], ['reviewId', ''], ['checkedAt', ''],
  ] as const) {
    await t.test(key, async child => {
      let calls = 0
      const panel = mount(child, async () => { calls++; return response() })
      ;(panel.props as Record<string, unknown>)[key] = value
      await flush()
      await panel.vm.loadReview()
      assert.equal(calls, 0)
      assert.equal(panel.vm.data, null)
    })
  }
})

test('strict review replaces pages of at most32 entries and clears previous metadata on failure', async t => {
  const calls: string[][] = []
  const first = response('page-one', { total: 64, next_cursor: 'cursor-two',
    entries: Array.from({ length: 32 }, () => response('page-one').data.entries[0]) })
  const second = response('page-two', { total: 64,
    entries: Array.from({ length: 32 }, () => response('page-two').data.entries[0]) })
  const responses = [first, second]
  const panel = mount(t, async (...args) => {
    calls.push(args)
    const value = responses.shift()
    if (!value) throw new Error('private provider body must never be displayed')
    return value
  })
  await panel.vm.loadReview()
  await panel.vm.loadNext()
  assert.equal(calls[1]?.[3], 'cursor-two')
  assert.equal(panel.vm.data.entries.length, 32)
  assert.ok(!JSON.stringify(panel.vm.data).includes('page-one'))
  await panel.vm.loadReview()
  assert.equal(panel.vm.data, null)
  assert.equal(panel.vm.failed, true)
})

test('every scope or review prop change clears data and rejects late private responses', async t => {
  for (const [key, value] of [
    ['knowledgeBaseId', 'kb-b'], ['canEdit', false], ['blockedReason', ''],
    ['reviewId', 'review-b'], ['checkedAt', '2026-12-05T00:00:01Z'],
  ] as const) {
    await t.test(key, async child => {
      const pending = deferred()
      let calls = 0
      const panel = mount(child, async () => { calls++; return calls === 1 ? response() : pending.promise })
      await panel.vm.loadReview()
      assert.ok(panel.vm.data)
      const request = panel.vm.loadReview()
      ;(panel.props as Record<string, unknown>)[key] = value
      await flush()
      assert.equal(panel.vm.data, null)
      pending.resolve(response('must-not-return'))
      await request
      assert.equal(panel.vm.data, null)
      assert.equal(panel.vm.failed, false)
    })
  }
})

test('ABA scope changes cannot restore an old result or clear a newer busy state', async t => {
  const old = deferred(), fresh = deferred()
  let calls = 0
  const panel = mount(t, async () => (++calls === 1 ? old.promise : fresh.promise))
  const before = panel.vm.loadReview()
  panel.props.knowledgeBaseId = 'kb-b'
  await flush()
  panel.props.knowledgeBaseId = 'kb-a'
  await flush()
  const after = panel.vm.loadReview()
  old.resolve(response('old-private'))
  await before
  assert.equal(panel.vm.data, null)
  assert.equal(panel.vm.busy, true)
  fresh.resolve(response('new-private'))
  await after
  assert.equal(panel.vm.data.entries[0].reference.protected_slug, 'new-private')
})

test('unmount clears retained metadata and ignores requests that settle later', async t => {
  const pending = deferred()
  const panel = mount(t, async () => pending.promise)
  const vm = panel.vm
  const request = vm.loadReview()
  panel.close()
  pending.resolve(response('unmounted-private'))
  await request
  assert.equal(vm.data, null)
  assert.equal(vm.busy, false)
})

test('missing source and unassociated legacy evidence never expose returned identifiers', async t => {
  for (const status of ['unavailable', 'source_unverified']) {
    await t.test(status, async child => {
      const panel = mount(child, async () => response('must-be-hidden', { status, unassociated: true }))
      await panel.vm.loadReview()
      assert.equal(panel.vm.data.entries.length, 0)
      assert.ok(!JSON.stringify(panel.vm.data).includes('must-be-hidden'))
    })
  }
  await t.test('per-entry source denial', async child => {
    const entry = response('must-be-hidden').data.entries[0]
    const panel = mount(child, async () => response('', { entries: [{ ...entry, status: 'source_changed_or_unverified' }] }))
    await panel.vm.loadReview()
    assert.equal(panel.vm.data.entries[0].reference, undefined)
    assert.ok(!JSON.stringify(panel.vm.data).includes('must-be-hidden'))
  })
})

test('stale identities, oversized pages and repeated cursors fail closed', async t => {
  for (const invalid of [
    response('private', { review_id: 'other' }), response('private', { checked_at: 'other' }),
    response('private', { total: 33, entries: Array.from({ length: 33 }, () => response().data.entries[0]) }),
  ]) {
    await t.test('invalid response', async child => {
      const panel = mount(child, async () => invalid)
      await panel.vm.loadReview()
      assert.equal(panel.vm.data, null)
      assert.equal(panel.vm.failed, true)
    })
  }
  await t.test('cursor cycle', async child => {
    const panel = mount(child, async () => response('private', { next_cursor: 'same' }))
    await panel.vm.loadReview()
    await panel.vm.loadNext()
    assert.equal(panel.vm.data, null)
    assert.equal(panel.vm.failed, true)
  })
})

test('strict review endpoint encodes exact identity and opaque cursor as read-only query parameters', async t => {
  const harness = fixture(t)
  let url = ''
  const api = harness.evaluate('const URLSearchParams = require("test:url").URLSearchParams;\n' +
    readFileSync(new URL('../../../api/wiki/index.ts', import.meta.url), 'utf8'), {
    'test:url': { URLSearchParams },
    '../../utils/request': { get: async (value: string) => { url = value; return {} } },
  })
  await api.getStrictWikiTableReview('kb/a', '2026-12-05T00:00:00+08:00', 'review?x', 'a&b=1')
  const parsed = new URL(url, 'https://fixture.invalid')
  assert.equal(parsed.pathname, '/api/v1/knowledgebase/kb%2Fa/wiki/table-review')
  assert.equal(parsed.searchParams.get('checked_at'), '2026-12-05T00:00:00+08:00')
  assert.equal(parsed.searchParams.get('review_id'), 'review?x')
  assert.equal(parsed.searchParams.get('cursor'), 'a&b=1')
})
