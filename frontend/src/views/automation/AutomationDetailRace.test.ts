import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { nextTick, ref } from 'vue'
import { change, fixture, flush } from '../../test-utils/vueFixture.ts'
import * as schedule from '../../utils/automationSchedule.ts'

const automationA = {
  id: 'a', name: 'First reminder', instruction: 'Take a break', enabled: true,
  trigger: { type: 'cron', expr: '0 9 * * *', timezone: 'UTC' },
}
const automationB = { ...automationA, id: 'b', name: 'Second reminder', enabled: false }

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

function run(id: string, status = 'running') {
  return { id, status, scheduled_at: '2026-12-02T09:00:00Z', cancel_requested: false }
}

function runPage(data: ReturnType<typeof run>[], total = data.length) {
  return { data, total }
}

function grant(id: string) {
  return { id }
}

function candidate(prompt_id: string) {
  return { prompt_id, label: 'Update document', risk: 'write' }
}

function grantLoad() {
  const grants = deferred<{ data: ReturnType<typeof grant>[] }>()
  const candidates = deferred<{ data: ReturnType<typeof candidate>[] }>()
  return { grants, candidates, resolve(id: string) {
    grants.resolve({ data: [grant(`grant-${id}`)] })
    candidates.resolve({ data: [candidate(`prompt-${id}`)] })
  } }
}

function mockPollTimers(t: TestContext) {
  const active = new Map<ReturnType<typeof setInterval>, ReturnType<typeof setTimeout>>()
  function recur(handle: ReturnType<typeof setInterval>, callback: () => void, delay: number) {
    active.set(handle, setTimeout(() => {
      if (!active.has(handle)) return
      recur(handle, callback, delay)
      callback()
    }, delay))
  }
  const schedule = t.mock.method(globalThis, 'setInterval', ((callback: () => void, delay = 0) => {
    const handle = {} as ReturnType<typeof setInterval>
    recur(handle, callback, delay)
    return handle
  }) as typeof setInterval)
  const clear = t.mock.method(globalThis, 'clearInterval', (handle?: ReturnType<typeof setInterval>) => {
    if (!handle) return
    clearTimeout(active.get(handle))
    active.delete(handle)
  })
  return { schedule, clear }
}

interface ConfirmOptions {
  onConfirm: () => Promise<void>
  onCancel?: () => void
  onClose?: () => void
}

function setup(t: TestContext, api: Record<string, unknown> = {}, options: {
  visible?: boolean
  useAssistantDataChange?: (callback: (changes: ReturnType<typeof change>[]) => void) => void
} = {}) {
  const f = fixture(t)
  const errors: string[] = []
  const successes: string[] = []
  const changes: typeof automationA[] = []
  const dialogs: Array<{
    confirm: () => Promise<void>
    cancel: () => void
    close: () => void
    hidden: boolean
    destroyed: boolean
  }> = []
  const { vm, close } = f.component(new URL('./AutomationDetail.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: ref('en-US') }) },
    'vue-router': { useRouter: () => ({ push() {} }) },
    'tdesign-vue-next': {
      MessagePlugin: {
        error: (message: string) => errors.push(message),
        success: (message: string) => successes.push(message),
        warning() {},
      },
      DialogPlugin: { confirm: ({ onConfirm, onCancel, onClose }: ConfirmOptions) => {
        const dialog = {
          confirm: onConfirm, cancel: () => onCancel?.(), close: () => onClose?.(), hidden: false, destroyed: false,
        }
        dialogs.push(dialog)
        return {
          hide() { dialog.hidden = true },
          destroy() { dialog.hidden = true; dialog.destroyed = true },
        }
      } },
    },
    '@/api/automation': {
      listAutomationRuns: async () => runPage([]),
      listAutomationGrants: async () => ({ data: [] }),
      listAutomationGrantCandidates: async () => ({ data: [] }),
      ...api,
    },
    '@/utils/automationSchedule': schedule,
    ...(options.useAssistantDataChange && { '@/utils/assistantDataChange': { useAssistantDataChange: options.useAssistantDataChange } }),
  }, { visible: options.visible ?? true, automation: automationA,
    onChanged: (automation: typeof automationA) => changes.push(automation),
  })
  async function show(automation: typeof automationA) {
    vm.$.props.automation = automation
    vm.$.props.visible = true
    await flush()
  }
  async function hide() {
    vm.$.props.visible = false
    await nextTick()
  }
  return { vm, close, show, hide, errors, successes, changes, dialogs,
    runIds: () => Array.from(vm.runs, (row: ReturnType<typeof run>) => row.id),
    grantIds: () => Array.from(vm.grants, (row: ReturnType<typeof grant>) => row.id),
    candidateIds: () => Array.from(vm.candidates, (row: ReturnType<typeof candidate>) => row.prompt_id),
  }
}

test('a grant load for A cannot populate B or end its loading state', async t => {
  const a = grantLoad()
  const b = grantLoad()
  const p = setup(t, {
    listAutomationGrants: (id: string) => (id === automationA.id ? a : b).grants.promise,
    listAutomationGrantCandidates: (id: string) => (id === automationA.id ? a : b).candidates.promise,
  })
  await p.show(automationB)
  a.resolve('a')
  await flush()
  assert.deepEqual(p.grantIds(), [])
  assert.deepEqual(p.candidateIds(), [])
  assert.equal(p.vm.grantsLoading, true)
  b.resolve('b')
  await flush()
  assert.deepEqual(p.grantIds(), ['grant-b'])
  assert.deepEqual(p.candidateIds(), ['prompt-b'])
  assert.equal(p.vm.grantsLoading, false)
})

test('an older same-automation grant success cannot overwrite a newer response', async t => {
  const earlier = grantLoad()
  const latest = grantLoad()
  const grantRequests = [earlier.grants.promise, latest.grants.promise]
  const candidateRequests = [earlier.candidates.promise, latest.candidates.promise]
  const p = setup(t, {
    listAutomationGrants: () => grantRequests.shift()!,
    listAutomationGrantCandidates: () => candidateRequests.shift()!,
  }, { visible: false })
  const first = p.vm.loadGrants()
  const second = p.vm.loadGrants()
  latest.resolve('latest')
  await second
  earlier.resolve('earlier')
  await first
  assert.deepEqual(p.grantIds(), ['grant-latest'])
  assert.deepEqual(p.candidateIds(), ['prompt-latest'])
})

test('an older grant error stays silent while a newer request is pending', async t => {
  const earlier = grantLoad()
  const latest = grantLoad()
  const grantRequests = [earlier.grants.promise, latest.grants.promise]
  const candidateRequests = [earlier.candidates.promise, latest.candidates.promise]
  const p = setup(t, {
    listAutomationGrants: () => grantRequests.shift()!,
    listAutomationGrantCandidates: () => candidateRequests.shift()!,
  }, { visible: false })
  const first = p.vm.loadGrants()
  const second = p.vm.loadGrants()
  earlier.grants.reject(new Error('Outdated grants'))
  earlier.candidates.resolve({ data: [] })
  await first
  assert.deepEqual(p.errors, [])
  assert.equal(p.vm.grantsLoading, true)
  latest.resolve('latest')
  await second
  assert.deepEqual(p.grantIds(), ['grant-latest'])
  assert.deepEqual(p.candidateIds(), ['prompt-latest'])
  assert.equal(p.vm.grantsLoading, false)
})

for (const end of ['close', 'unmount'] as const) {
  for (const outcome of ['success', 'failure'] as const) {
    test(`drawer ${end} discards a late grant ${outcome}`, async t => {
      const pending = grantLoad()
      const p = setup(t, {
        listAutomationGrants: () => pending.grants.promise,
        listAutomationGrantCandidates: () => pending.candidates.promise,
      })
      if (end === 'close') await p.hide()
      else p.close()
      const loadingAfterEnd = p.vm.grantsLoading
      if (outcome === 'success') pending.resolve('stale')
      else {
        pending.grants.reject(new Error('Closed grant request'))
        pending.candidates.resolve({ data: [] })
      }
      await flush()
      assert.deepEqual(p.grantIds(), [])
      assert.deepEqual(p.candidateIds(), [])
      assert.deepEqual(p.errors, [])
      assert.equal(p.vm.grantsLoading, loadingAfterEnd)
      if (end === 'close') assert.equal(loadingAfterEnd, false)
    })
  }
}

test('a slow poll skips the next interval tick and still updates history on completion', async t => {
  mockPollTimers(t)
  const pending = deferred<ReturnType<typeof runPage>>()
  const pages = [Promise.resolve(runPage([run('existing')])), pending.promise, Promise.resolve(runPage([run('existing', 'succeeded')]))]
  const list = t.mock.fn(() => pages.shift()!)
  const p = setup(t, { listAutomationRuns: list })
  await flush()
  t.mock.timers.tick(5000)
  await flush()
  assert.equal(list.mock.callCount(), 2)
  t.mock.timers.tick(5000)
  await flush()
  assert.equal(list.mock.callCount(), 2)
  pending.resolve(runPage([run('new'), run('existing', 'awaiting_approval')], 4))
  await flush()
  assert.deepEqual(p.runIds(), ['new', 'existing'])
  assert.equal(p.vm.runs[1].status, 'awaiting_approval')
  assert.equal(p.vm.runsTotal, 4)
  t.mock.timers.tick(5000)
  await flush()
  assert.equal(list.mock.callCount(), 3, 'polling resumes after the slow request settles')
  assert.equal(p.vm.runs[1].status, 'succeeded')
})

test('B can poll while A’s poll is pending and keeps its own lock when A settles', async t => {
  mockPollTimers(t)
  const a = deferred<ReturnType<typeof runPage>>()
  const b = deferred<ReturnType<typeof runPage>>()
  const calls: string[] = []
  const p = setup(t, { listAutomationRuns: (id: string) => {
    calls.push(id)
    if (calls.length === 2) return a.promise
    if (calls.length === 4) return b.promise
    return Promise.resolve(runPage([run(`run-${id}`)]))
  } })
  await flush()
  t.mock.timers.tick(5000)
  await flush()
  assert.deepEqual(calls, ['a', 'a'])
  await p.show(automationB)
  t.mock.timers.tick(5000)
  await flush()
  assert.deepEqual(calls, ['a', 'a', 'b', 'b'])
  a.resolve(runPage([run('stale-a')], 10))
  await flush()
  assert.deepEqual(p.runIds(), ['run-b'])
  assert.equal(p.vm.runsTotal, 1)
  t.mock.timers.tick(5000)
  await flush()
  assert.deepEqual(calls, ['a', 'a', 'b', 'b'], 'A settling must not release B’s poll lock')
  b.resolve(runPage([run('run-b', 'succeeded')], 3))
  await flush()
  assert.equal(p.vm.runs[0].status, 'succeeded')
  assert.equal(p.vm.runsTotal, 3)
})

for (const newer of ['forced refresh', 'history reload'] as const) {
  test(`an older poll settling last cannot overwrite a newer ${newer}`, async t => {
    mockPollTimers(t)
    const old = deferred<ReturnType<typeof runPage>>()
    const fresh = deferred<ReturnType<typeof runPage>>()
    const pages = [Promise.resolve(runPage([run('existing')])), old.promise, fresh.promise]
    const list = t.mock.fn(() => pages.shift()!)
    const p = setup(t, { listAutomationRuns: list })
    await flush()
    t.mock.timers.tick(5000)
    await flush()
    assert.equal(list.mock.callCount(), 2)
    const latest = newer === 'forced refresh' ? p.vm.refreshActive(true) : p.vm.loadRuns(true)
    assert.equal(list.mock.callCount(), 3)
    fresh.resolve(runPage([run('new'), run('existing', 'succeeded')], 5))
    await latest
    old.resolve(runPage([run('existing', 'queued')], 1))
    await flush()
    assert.deepEqual(p.runIds(), ['new', 'existing'])
    assert.equal(p.vm.runs[1].status, 'succeeded')
    assert.equal(p.vm.runsTotal, 5)
  })
}

test('only the newest history reload can update rows, notify or end loading', async t => {
  const oldData = deferred<ReturnType<typeof runPage>>()
  const oldError = deferred<ReturnType<typeof runPage>>()
  const fresh = deferred<ReturnType<typeof runPage>>()
  const pages = [oldData.promise, oldError.promise, fresh.promise]
  const p = setup(t, { listAutomationRuns: () => pages.shift()! }, { visible: false })
  const first = p.vm.loadRuns(true)
  const second = p.vm.loadRuns(true)
  const latest = p.vm.loadRuns(true)
  oldError.reject(new Error('Outdated history'))
  await second
  assert.deepEqual(p.errors, [])
  assert.equal(p.vm.runsLoading, true)
  fresh.resolve(runPage([run('fresh')], 2))
  await latest
  oldData.resolve(runPage([run('old')]))
  await first
  assert.deepEqual(p.runIds(), ['fresh'])
  assert.equal(p.vm.runsTotal, 2)
  assert.equal(p.vm.runsLoading, false)
})

test('repeated load-more clicks send one request for the pending page', async t => {
  const pending = deferred<ReturnType<typeof runPage>>()
  const requestedPages: number[] = []
  const p = setup(t, { listAutomationRuns: (_id: string, page: number) => {
    requestedPages.push(page)
    return page === 1 ? Promise.resolve(runPage([run('first')], 2)) : pending.promise
  } })
  await flush()
  const first = p.vm.loadRuns(false)
  const repeated = p.vm.loadRuns(false)
  pending.resolve(runPage([run('second')], 2))
  await Promise.all([first, repeated])
  assert.deepEqual(requestedPages, [1, 2])
  assert.deepEqual(p.runIds(), ['first', 'second'])
})

test('appending history skips IDs already shown and duplicate IDs in the new page', async t => {
  const pages = [runPage([run('first')], 4), runPage([run('first'), run('second'), run('second')], 4)]
  const p = setup(t, { listAutomationRuns: async () => pages.shift()! })
  await flush()
  await p.vm.loadRuns(false)
  assert.deepEqual(p.runIds(), ['first', 'second'])
  assert.equal(p.vm.runsTotal, 4)
  assert.equal(p.vm.runsPage, 2)
})

test('an old run-now response leaves the next automation’s history, popup and busy state intact', async t => {
  const a = deferred<{ data: ReturnType<typeof run> }>()
  const b = deferred<{ data: typeof automationB }>()
  const p = setup(t, {
    runAutomationNow: () => a.promise,
    resumeAutomation: () => b.promise,
    listAutomationRuns: async (id: string) => runPage([run(`history-${id}`)], 3),
  })
  await flush()
  const first = p.vm.runNow()
  await p.show(automationB)
  p.vm.grantsVisible = true
  const current = p.vm.toggle()
  a.resolve({ data: run('old-manual') })
  await first
  assert.deepEqual(p.runIds(), ['history-b'])
  assert.equal(p.vm.runsTotal, 3)
  assert.equal(p.vm.grantsVisible, true)
  assert.equal(p.vm.busy, 'toggle')
  assert.deepEqual(p.successes, ['automation.messages.queued'])
  b.resolve({ data: { ...automationB, enabled: true } })
  await current
  assert.equal(p.vm.busy, '')
})

test('a submitted run can notify after unmount without inserting into history', async t => {
  const pending = deferred<{ data: ReturnType<typeof run> }>()
  const p = setup(t, { runAutomationNow: () => pending.promise }, { visible: false })
  const started = p.vm.runNow()
  p.close()
  pending.resolve({ data: run('manual') })
  await started
  assert.deepEqual(p.runIds(), [])
  assert.equal(p.vm.runsTotal, 0)
  assert.equal(p.vm.busy, '')
  assert.deepEqual(p.successes, ['automation.messages.queued'])
})

test('run-now preserves the fresher row and total when a poll already found its run', async t => {
  const pending = deferred<{ data: ReturnType<typeof run> }>()
  const pages = [runPage([run('history', 'succeeded')]), runPage([run('manual'), run('history', 'succeeded')], 4)]
  const p = setup(t, {
    listAutomationRuns: async () => pages.shift()!,
    runAutomationNow: () => pending.promise,
  })
  await flush()
  const started = p.vm.runNow()
  await p.vm.refreshActive(true)
  pending.resolve({ data: run('manual', 'queued') })
  await started
  assert.deepEqual(p.runIds(), ['manual', 'history'])
  assert.equal(p.vm.runs[0].status, 'running')
  assert.equal(p.vm.runsTotal, 4)
})

test('cancel sends one mutation per run and allows another run to be cancelled in parallel', async t => {
  const firstRun = run('first')
  const secondRun = run('second')
  const firstResult = deferred<{ data: ReturnType<typeof run> }>()
  const secondResult = deferred<{ data: ReturnType<typeof run> }>()
  const cancelCalls: string[] = []
  const p = setup(t, { cancelAutomationRun: (id: string) => {
    cancelCalls.push(id)
    return id === firstRun.id ? firstResult.promise : secondResult.promise
  } }, { visible: false })
  p.vm.runs = [firstRun, secondRun]
  const first = p.vm.cancel(firstRun)
  const repeat = p.vm.cancel(firstRun)
  const second = p.vm.cancel(secondRun)
  assert.deepEqual(cancelCalls, ['first', 'second'])
  assert.deepEqual(Array.from(p.vm.cancellingRunIds), ['first', 'second'])
  firstResult.resolve({ data: { ...firstRun, cancel_requested: true } })
  await Promise.all([first, repeat])
  assert.deepEqual(Array.from(p.vm.cancellingRunIds), ['second'])
  await p.vm.cancel(p.vm.runs[0])
  assert.deepEqual(cancelCalls, ['first', 'second'])
  secondResult.resolve({ data: { ...secondRun, cancel_requested: true } })
  await second
  assert.equal(p.vm.runs[1].cancel_requested, true)
  assert.equal(p.vm.cancellingRunIds.size, 0)
})

test('a cancellation from the first A view cannot replace a fresher row after A → B → A', async t => {
  const pending = deferred<{ data: ReturnType<typeof run> }>()
  const original = run('run-a')
  let current = original
  const p = setup(t, {
    listAutomationRuns: async (id: string) => runPage([id === automationA.id ? current : run('run-b')]),
    cancelAutomationRun: () => pending.promise,
  })
  await flush()
  const started = p.vm.cancel(original)
  await p.show(automationB)
  current = { ...original, status: 'succeeded' }
  await p.show(automationA)
  pending.resolve({ data: { ...original, cancel_requested: true } })
  await started
  assert.equal(p.vm.runs[0].status, 'succeeded')
  assert.equal(p.vm.runs[0].cancel_requested, false)
  assert.equal(p.vm.cancellingRunIds.size, 0)
})

for (const outcome of ['success', 'failure'] as const) {
  test(`unmount isolates a late cancellation ${outcome} from local state`, async t => {
    const pending = deferred<{ data: ReturnType<typeof run> }>()
    const original = run('running')
    const p = setup(t, { cancelAutomationRun: () => pending.promise }, { visible: false })
    p.vm.runs = [original]
    const started = p.vm.cancel(original)
    p.close()
    if (outcome === 'success') pending.resolve({ data: { ...original, cancel_requested: true } })
    else pending.reject(new Error('Closed cancellation'))
    await started
    assert.equal(p.vm.runs[0].cancel_requested, false)
    assert.deepEqual(p.errors, outcome === 'failure' ? ['Closed cancellation'] : [])
    assert.equal(p.vm.cancellingRunIds?.size, 0)
  })
}

test('a completed toggle still updates the parent without clearing the next automation’s busy state', async t => {
  const pause = deferred<{ data: typeof automationA }>()
  const resume = deferred<{ data: typeof automationB }>()
  const p = setup(t, { pauseAutomation: () => pause.promise, resumeAutomation: () => resume.promise }, { visible: false })
  await flush()
  const started = p.vm.toggle()
  await p.show(automationB)
  const current = p.vm.toggle()
  const pausedA = { ...automationA, enabled: false }
  pause.resolve({ data: pausedA })
  await started
  assert.deepEqual(p.changes, [pausedA])
  assert.equal(p.vm.busy, 'toggle')
  const resumedB = { ...automationB, enabled: true }
  resume.resolve({ data: resumedB })
  await current
  assert.deepEqual(p.changes, [pausedA, resumedB])
  assert.equal(p.vm.busy, '')
})

for (const transition of ['switch', 'close', 'close request', 'unmount'] as const) {
  test(`drawer ${transition} dismisses an open grant confirmation and prevents stale submission`, async t => {
    const add = t.mock.fn(async (_id: string, _promptId: string) => {})
    const p = setup(t, { addAutomationGrant: add })
    await flush()
    p.vm.allow(candidate('old-prompt'))
    assert.equal(p.dialogs[0].hidden, false)
    if (transition === 'switch') await p.show(automationB)
    else if (transition === 'close') await p.hide()
    else if (transition === 'close request') p.vm.close()
    else p.close()
    assert.equal(p.dialogs[0].hidden, true)
    assert.equal(p.dialogs[0].destroyed, true)
    await p.dialogs[0].confirm()
    assert.equal(add.mock.callCount(), 0)
  })
}

for (const transition of ['switch', 'close', 'unmount'] as const) {
  test(`an in-flight grant addition cannot reload grants after drawer ${transition}`, async t => {
    const pending = deferred<void>()
    const add = t.mock.fn((_id: string, _promptId: string) => pending.promise)
    const list = t.mock.fn(async (_id: string) => ({ data: [] }))
    const p = setup(t, { addAutomationGrant: add, listAutomationGrants: list })
    await flush()
    p.vm.allow(candidate('old-prompt'))
    const started = p.dialogs[0].confirm()
    assert.deepEqual(add.mock.calls.map(({ arguments: [id, promptId] }) => [id, promptId]), [['a', 'old-prompt']])
    if (transition === 'switch') await p.show(automationB)
    else if (transition === 'close') await p.hide()
    else p.close()
    pending.resolve(undefined)
    await started
    assert.deepEqual(list.mock.calls.map(call => call.arguments[0]), transition === 'switch' ? ['a', 'b'] : ['a'])
  })
}

test('confirming the current grant adds it once and reloads grants and candidates', async t => {
  const pending = deferred<void>()
  const add = t.mock.fn((_id: string, _promptId: string) => pending.promise)
  let saved = false
  const p = setup(t, {
    addAutomationGrant: add,
    listAutomationGrants: async () => ({ data: saved ? [grant('new-grant')] : [] }),
    listAutomationGrantCandidates: async () => ({ data: saved ? [] : [candidate('prompt')] }),
  })
  await flush()
  assert.deepEqual(p.candidateIds(), ['prompt'])
  p.vm.allow(p.vm.candidates[0])
  assert.equal(add.mock.callCount(), 0)
  const started = p.dialogs[0].confirm()
  const duplicate = p.dialogs[0].confirm()
  assert.equal(p.dialogs[0].hidden, true)
  assert.equal(p.dialogs[0].destroyed, true)
  assert.deepEqual(add.mock.calls.map(({ arguments: [id, promptId] }) => [id, promptId]), [['a', 'prompt']])
  assert.deepEqual(p.grantIds(), [])
  assert.deepEqual(p.candidateIds(), ['prompt'])
  saved = true
  pending.resolve(undefined)
  await Promise.all([started, duplicate])
  assert.deepEqual(p.grantIds(), ['new-grant'])
  assert.deepEqual(p.candidateIds(), [])
  assert.equal(p.vm.grantsLoading, false)
})

for (const dismiss of ['cancel', 'close', 'replace'] as const) {
  test(`a grant dialog invalidated by ${dismiss} cannot confirm or close its replacement`, async t => {
    const add = t.mock.fn(async (_id: string, _promptId: string) => {})
    const p = setup(t, { addAutomationGrant: add })
    await flush()
    p.vm.allow(candidate('old-prompt'))
    const previous = p.dialogs[0]
    if (dismiss !== 'replace') {
      previous[dismiss]()
      assert.equal(previous.hidden, true)
    }
    p.vm.allow(candidate('new-prompt'))
    const current = p.dialogs[1]
    assert.equal(previous.hidden, true)
    assert.equal(previous.destroyed, true)
    previous.close()
    await previous.confirm()
    assert.equal(current.hidden, false)
    assert.equal(add.mock.callCount(), 0)
    await current.confirm()
    assert.deepEqual(add.mock.calls.map(({ arguments: [id, promptId] }) => [id, promptId]), [['a', 'new-prompt']])
  })
}

test('revoke locks each grant separately and releases its lock after the grant list reloads', async t => {
  const first = deferred<void>()
  const second = deferred<void>()
  const reload = deferred<{ data: ReturnType<typeof grant>[] }>()
  const revoke = t.mock.fn((id: string) => id === 'first' ? first.promise : second.promise)
  const list = t.mock.fn(() => reload.promise)
  const p = setup(t, { revokeAutomationGrant: revoke, listAutomationGrants: list }, { visible: false })
  const started = p.vm.revoke(grant('first'))
  const repeated = p.vm.revoke(grant('first'))
  const other = p.vm.revoke(grant('second'))
  assert.deepEqual(revoke.mock.calls.map(call => call.arguments[0]), ['first', 'second'])
  first.resolve(undefined)
  await flush()
  assert.equal(list.mock.callCount(), 1)
  assert.deepEqual(Array.from(p.vm.revokingGrantIds), ['first', 'second'])
  reload.resolve({ data: [grant('second')] })
  await Promise.all([started, repeated])
  assert.deepEqual(p.grantIds(), ['second'])
  assert.deepEqual(Array.from(p.vm.revokingGrantIds), ['second'])
  second.resolve(undefined)
  await other
  assert.equal(p.vm.revokingGrantIds.size, 0)
})

for (const transition of ['switch', 'unmount'] as const) {
  test(`a late revoke cannot reload grants after drawer ${transition}`, async t => {
    const pending = deferred<void>()
    const list = t.mock.fn(async (_id: string) => ({ data: [] }))
    const p = setup(t, { revokeAutomationGrant: () => pending.promise, listAutomationGrants: list })
    await flush()
    const started = p.vm.revoke(grant('old-grant'))
    if (transition === 'switch') await p.show(automationB)
    else p.close()
    pending.resolve(undefined)
    await started
    assert.deepEqual(list.mock.calls.map(call => call.arguments[0]), transition === 'switch' ? ['a', 'b'] : ['a'])
    assert.equal(p.vm.revokingGrantIds.size, 0)
  })
}

const submittedMutations = [
  { name: 'cancel', endpoint: 'cancelAutomationRun', start: (p: ReturnType<typeof setup>) => p.vm.cancel(p.vm.runs[0]) },
  { name: 'toggle', endpoint: 'pauseAutomation', start: (p: ReturnType<typeof setup>) => p.vm.toggle() },
  { name: 'revoke', endpoint: 'revokeAutomationGrant', start: (p: ReturnType<typeof setup>) => p.vm.revoke(p.vm.grants[0]) },
  { name: 'allow', endpoint: 'addAutomationGrant', start: (p: ReturnType<typeof setup>) => {
    p.vm.allow(p.vm.candidates[0])
    return p.dialogs[0].confirm()
  } },
]

for (const { name, endpoint, start } of submittedMutations) {
  const transitions = name === 'cancel' ? ['switch', 'close'] : ['switch', 'close', 'unmount']
  for (const transition of transitions) {
    test(`a submitted ${name} failure notifies after drawer ${transition} without changing local state`, async t => {
      const pending = deferred<void>()
      const runNow = deferred<{ data: null }>()
      const mutate = t.mock.fn(() => pending.promise)
      const list = t.mock.fn(async (id: string) => ({ data: [grant(`grant-${id}`)] }))
      const p = setup(t, {
        [endpoint]: mutate,
        runAutomationNow: () => runNow.promise,
        listAutomationRuns: async (id: string) => runPage([run(`run-${id}`)], 3),
        listAutomationGrants: list,
        listAutomationGrantCandidates: async (id: string) => ({ data: [candidate(`prompt-${id}`)] }),
      })
      await flush()
      const started = start(p)
      assert.equal(mutate.mock.callCount(), 1)
      p.vm.grantsVisible = true
      let current: Promise<void> | undefined
      let currentId = 'a'
      if (transition === 'switch') {
        await p.show(automationB)
        current = p.vm.runNow()
        currentId = 'b'
        p.vm.grantsVisible = true
      } else if (transition === 'close') {
        await p.hide()
      } else {
        p.close()
      }
      const grantsVisible = p.vm.grantsVisible
      const message = `${name} failed after ${transition}`
      pending.reject(new Error(message))
      await started
      assert.deepEqual(p.errors, [message])
      assert.deepEqual(p.runIds(), [`run-${currentId}`])
      assert.equal(p.vm.runs[0].cancel_requested, false)
      assert.equal(p.vm.runsTotal, 3)
      assert.deepEqual(p.grantIds(), [`grant-${currentId}`])
      assert.deepEqual(p.candidateIds(), [`prompt-${currentId}`])
      assert.equal(p.vm.grantsVisible, grantsVisible)
      assert.deepEqual(list.mock.calls.map(call => call.arguments[0]), transition === 'switch' ? ['a', 'b'] : ['a'])
      assert.deepEqual(p.changes, [])
      assert.equal(p.vm.busy, transition === 'switch' ? 'run' : '')
      assert.equal(p.vm.cancellingRunIds?.size, 0)
      assert.equal(p.vm.revokingGrantIds?.size, 0)
      runNow.resolve({ data: null })
      await current
    })
  }
}

test('unmount clears polling and prevents queued poll or assistant callbacks from fetching again', async t => {
  const { schedule, clear } = mockPollTimers(t)
  let notify!: (changes: ReturnType<typeof change>[]) => void
  const list = t.mock.fn(async () => runPage([run('active')]))
  const p = setup(t, { listAutomationRuns: list }, { useAssistantDataChange(callback) { notify = callback } })
  await flush()
  const timer = schedule.mock.calls[0]
  assert.equal(timer.arguments[1], 5000)
  t.mock.timers.tick(5000)
  await flush()
  notify([change('automation.run_now')])
  await flush()
  assert.equal(list.mock.callCount(), 3)
  p.close()
  assert.equal(clear.mock.calls.at(-1)?.arguments[0], timer.result)
  t.mock.timers.tick(15000)
  timer.arguments[0]()
  notify([change('automation.run_now')])
  await flush()
  assert.equal(list.mock.callCount(), 3)
})
