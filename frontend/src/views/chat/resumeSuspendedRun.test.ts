import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { findPromptHistoryRow } from '../../utils/suspendedRun'

const source = readFileSync(new URL('./index.vue', import.meta.url), 'utf8')
const pageCallback = source.slice(source.indexOf('const resumeSuspendedRun = async'), source.indexOf('provide(resumeSuspendedRunKey'))
const flush = () => new Promise<void>(resolve => setImmediate(resolve))
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { resolve, promise }
}

// Run the callback provided to the real cards, with independently controlled
// transport and history. Handler and transport tests cover the actual replay.
function page({
  drain = async () => true,
  history = async (_cursor: string): Promise<any[]> => [],
  attach = async (_pending: string): Promise<string | null> => null,
} = {}) {
  const message = { role: 'assistant', id: 'M' }
  const attached: any[] = []
  const restored: any[] = []
  const errors: string[] = []
  const error = { value: null as string | null }
  const session = { value: 'S' }
  const replying = { value: true }
  const calls: string[] = []
  const canceled = { value: false }
  let now = 0
  const context = {
    session_id: session, chatLoadVersion: 1, isStreaming: { value: true },
    findResumablePrompt: () => canceled.value ? undefined : message, findLastMessage: () => message, persistedAssistantId: () => 'M',
    currentAssistantMessageId: { value: 'M' }, isReplying: replying, loading: { value: false },
    limit: { value: 1 }, followedPrompts: new Set(), findPromptHistoryRow,
    drainStream: drain, closeStream: () => calls.push('detach'),
    prepareResumedMessage: () => calls.push('prepare'),
    getMessageList: async ({ created_at }: any) => ({ data: await history(created_at) }),
    isAwaitingInput: (row: any) => row.run_state === 'awaiting_input',
    restorePromptHistory: (row: any, pending: string, replay: boolean) => {
      restored.push([row, pending, replay])
      return message
    },
    openStream: async (req: any) => { attached.push(req); error.value = await attach(req.resume_pending_id) },
    error, MessagePlugin: { error: (e: string) => errors.push(e) }, t: (k: string) => k,
    Date: { now: () => now }, setTimeout: (cb: () => void, ms: number) => { now += ms; cb() }, console,
  }
  const { follow, revisit, stop } = new Function(...Object.keys(context),
    'let promptFollow;\n' + pageCallback +
    '\nreturn { follow: resumeSuspendedRun, revisit() { chatLoadVersion++ }, stop() { promptFollow = undefined } }')(...Object.values(context))
  return { follow, revisit, stop, canceled, session, attached, restored, errors, calls, replying }
}

test('an early answer waits for the old connection, then follows exactly the accepted prompt', async () => {
  const old = deferred<boolean>()
  const p = page({ drain: () => old.promise })
  const follow = p.follow('P1')
  await p.follow('P1')
  assert.deepEqual(p.attached, [])
  old.resolve(true)
  await follow
  assert.deepEqual(p.attached, [{ session_id: 'S', query: 'M', method: 'GET',
    url: '/api/v1/sessions/continue-stream', resume_pending_id: 'P1' }])
  assert.deepEqual(p.calls, ['prepare'])
})

test('a broken old stream restores its saved prefix, streams the continuation, then reconciles the final row', async () => {
  let complete = false
  const p = page({ drain: async () => false,
    history: async cursor => cursor ? [{ id: 'M', is_completed: complete }] : [{ id: 'newer', created_at: 'later' }],
    attach: async () => { complete = true; return null },
  })
  await p.follow('P1')
  assert.deepEqual(p.calls, ['detach', 'prepare'])
  assert.deepEqual(p.restored.map(r => [r[0].is_completed, r[2]]), [[false, true], [true, false]])
  assert.equal(p.attached.length, 1)
  assert.equal(p.replying.value, false)
})

test('a finished turn or a different pending question is displayed immediately after disconnect', async () => {
  for (const state of [{ is_completed: true }, { run_state: 'awaiting_input', pending_prompt: { id: 'P2' } }]) {
    const p = page({ drain: async () => false, history: async () => [{ id: 'M', ...state }] })
    await p.follow('P1')
    assert.equal(p.restored[0][2], false)
    assert.deepEqual(p.attached, [])
  }
})

test('a missing replay buffer falls back to the durable result, and an unrecoverable attach releases the composer', async () => {
  for (const completed of [true, false]) {
    const p = page({ history: async () => [{ id: 'M', is_completed: completed }], attach: async () => 'HTTP 404' })
    await p.follow('P1')
    assert.deepEqual(p.errors, completed ? [] : ['HTTP 404'])
    assert.equal(p.replying.value, false)
  }
})

test('a late history read cannot attach after navigation, including a return to the same session', async () => {
  const row = deferred<any[]>()
  const p = page({ drain: async () => false, history: () => row.promise })
  const follow = p.follow('P1')
  await flush()
  p.session.value = 'other'
  p.revisit()
  p.session.value = 'S'
  row.resolve([{ id: 'M', is_completed: false }])
  await follow
  assert.deepEqual(p.attached, [])
  assert.deepEqual(p.restored, [])
})

test('answering a second prompt on the same assistant supersedes the first follow', async () => {
  const first = deferred<string | null>()
  const p = page({ attach: pending => pending === 'P1' ? first.promise : Promise.resolve(null) })
  const p1 = p.follow('P1')
  await flush()
  await p.follow('P2')
  first.resolve('old error')
  await p1
  assert.deepEqual(p.attached.map(r => r.resume_pending_id), ['P1', 'P2'])
  assert.deepEqual(p.errors, [])
})

test('canceling a follow while A is draining leaves any subsequent stream alone', async () => {
  const old = deferred<boolean>()
  const p = page({ drain: () => old.promise })
  const follow = p.follow('P1')
  p.stop()
  old.resolve(false)
  await follow
  assert.deepEqual(p.calls, [])
  assert.deepEqual(p.attached, [])
})

test('a remote stop delivered by the old stream prevents attaching the canceled turn', async () => {
  const old = deferred<boolean>()
  const p = page({ drain: () => old.promise })
  const follow = p.follow('P1')
  p.canceled.value = true
  old.resolve(true)
  await follow
  assert.deepEqual(p.calls, [])
  assert.deepEqual(p.attached, [])
})
