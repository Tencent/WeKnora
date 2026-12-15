import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import * as vue from 'vue'
import { fixture, flush } from '../../test-utils/vueFixture'
import type { provideFeedback } from './useFeedback'

const source = readFileSync(new URL('./useFeedback.ts', import.meta.url), 'utf8')

function mount(t: TestContext, submit: (...args: any[]) => unknown, count = 1) {
  const f = fixture(t)
  const api = {
    expired: (status: number) => [401,403,404,410].includes(status),
    statusOf: Number, web: {}, submit, query: async () => ({ feedback: true }),
  }
  const compiled = f.evaluate('const { AbortController } = require("web");\n' + source, {
    vue, '@/api/quality': api, web: { AbortController },
  })
  assert.equal(compiled.feedbackID({ id: 'unpersisted', role: 'assistant', is_completed: true, persistence_error: 'write failed' }), '')
  const chat = vue.ref({ session: 'first', identity: '中文用户' })
  const rows = vue.reactive(Array.from({ length: count }, (_, i) => ({
    id: String(i), role: 'assistant', is_completed: true,
  })))
  rows.push({ id: 'pending', role: 'assistant', is_completed: false }, { id: 'private', role: 'user', is_completed: true })
  let result!: ReturnType<typeof provideFeedback>
  const component = f.mount({ setup() {
    result = compiled.provideFeedback(rows, () => chat.value)
    return {}
  } })
  return { chat, rows, result, close: component.close }
}

test('only completed assistant messages are batched, including a turn arriving in flight', async t => {
  const batches: number[] = []
  let resolve!: () => void
  const pending = new Promise<void>(r => { resolve = r })
  const { rows, result } = mount(t, async (_path, body) => {
    const ids: string[] = body.message_ids
    batches.push(ids.length)
    if (ids[0] === '0') await pending
    return ids.map(message_id => ({ message_id, version: 0 }))
  }, 104)
  await flush()
  rows.push({ id:'new', role:'assistant', is_completed:true })
  await flush()
  resolve()
  await flush()
  assert.deepEqual(batches, [50,1,50,4])
  assert.equal(result.states.size, 105)
  assert.equal(result.states.has('pending'), false)
  assert.equal(result.states.has('private'), false)
})

test('a stale completion cannot restore a previous actor vote after a switch or disposal', async t => {
  let resolve!: (v: unknown) => void
  const pending = new Promise(r => { resolve = r })
  const { result, chat, close } = mount(t, (url: string) => url.endsWith('/feedback-query')
    ? [{ message_id:'0', version:0, vote:'' }] : pending)
  await flush()
  const old = result.save('0', 'down', ['incorrect'], {enabled:false})
  chat.value = { session:'new', identity:'新成员' }
  await flush()
  resolve({ version:1 })
  await old
  assert.equal(result.states.get('0')?.vote, '')
  assert.equal(result.saving.size, 0)
  close()
  assert.equal(result.states.size, 0)
})

test('a conflicting write reloads the receipt and a deleted turn removes the controls', async t => {
  let version = 1
  const { result } = mount(t, (url: string, body, opts) => {
    if (url.endsWith('/feedback-query')) return [{ message_id:'0', version, vote:'up' }]
    assert.equal(opts.version,version)
    assert.equal(opts.method,'delete')
    assert.equal(Object.keys(body).length,0)
    throw ++version === 2 ? 412 : 404
  })
  await flush()
  await assert.rejects(result.save('0','',[],{enabled:false}), e => e === 412)
  assert.equal(result.states.get('0')?.version, 2)
  await assert.rejects(result.save('0','',[],{enabled:false}), e => e === 404)
  assert.equal(result.states.size, 0)
})

test('a removed answer stays cleared when a batch response arrives later', async t => {
  let resolve!: (v: unknown) => void
  const pending = new Promise(r => { resolve = r })
  const { result, rows } = mount(t, () => pending)
  await flush()
  rows.shift()
  await flush()
  resolve([{ message_id:'0', version:1, vote:'down' }])
  await flush()
  assert.equal(result.states.size, 0)
})

test('Embed can withdraw an existing vote even with new votes switched off', async t => {
  const methods: string[] = []
  const { result, chat } = mount(t, (url: string, _body, opts) => {
    if (url.endsWith('/feedback-query')) return [{ message_id:'0', version:1, vote:'down' }]
    methods.push(opts.method)
    return { version:2 }
  })
  chat.value = { ...chat.value, ...{ embed: { root:'/embed', headers:{} }, withdrawOnly:true } }
  await flush()
  assert.equal(result.states.get('0')?.withdraw_only, true)
  await result.save('0','up',[],{enabled:false})
  await result.save('0','',[],{enabled:false})
  assert.deepEqual(methods, ['delete'])
  assert.equal(result.states.get('0')?.vote, '')
})
