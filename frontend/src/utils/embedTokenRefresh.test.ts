import assert from 'node:assert/strict'
import test from 'node:test'

import {
  createEmbedTokenRefresher,
  EMBED_TOKEN_DEFAULT_TTL_SECONDS,
} from './embedTokenRefresh.ts'

/** Timer double: records delays, fires callbacks on demand. */
function createClock() {
  let nextId = 1
  const pending = new Map<number, { callback: () => void; delayMs: number }>()
  const delays: number[] = []
  return {
    delays,
    schedule(callback: () => void, delayMs: number) {
      const id = nextId++
      pending.set(id, { callback, delayMs })
      delays.push(delayMs)
      return id
    },
    cancel(handle: unknown) {
      pending.delete(handle as number)
    },
    fire() {
      const due = [...pending.values()]
      pending.clear()
      for (const timer of due) timer.callback()
      return flush()
    },
    get pendingCount() {
      return pending.size
    },
  }
}

/** Let promise continuations queued by a fired timer run to completion. */
async function flush() {
  for (let i = 0; i < 5; i++) await new Promise((resolve) => setImmediate(resolve))
}

test('arms at 80% of the advertised lifetime', () => {
  const clock = createClock()
  createEmbedTokenRefresher({ mint: async () => ({ token: 't', expiresIn: 0 }), apply: () => {}, ...clock })
    .arm(1800)
  assert.deepEqual(clock.delays, [1440 * 1000])
})

test('falls back to the backend idle window when the server omits expires_in', () => {
  const clock = createClock()
  createEmbedTokenRefresher({ mint: async () => ({ token: 't', expiresIn: 0 }), apply: () => {}, ...clock })
    .arm(0)
  assert.deepEqual(clock.delays, [Math.floor(EMBED_TOKEN_DEFAULT_TTL_SECONDS * 0.8) * 1000])
})

test('never refreshes sooner than the floor', () => {
  const clock = createClock()
  createEmbedTokenRefresher({ mint: async () => ({ token: 't', expiresIn: 0 }), apply: () => {}, ...clock })
    .arm(10)
  assert.deepEqual(clock.delays, [30_000])
})

test('a timed renewal stores the new token and re-arms with the new lifetime', async () => {
  const clock = createClock()
  const applied: string[] = []
  createEmbedTokenRefresher({
    mint: async () => ({ token: 'ems_renewed', expiresIn: 600 }),
    apply: (token) => applied.push(token),
    ...clock,
  }).arm(1800)

  await clock.fire()

  assert.deepEqual(applied, ['ems_renewed'])
  assert.equal(clock.pendingCount, 1, 'the renewed token must be scheduled too')
  assert.deepEqual(clock.delays, [1440 * 1000, 480 * 1000])
})

test('concurrent renewals share a single mint', async () => {
  const clock = createClock()
  let mints = 0
  const refresher = createEmbedTokenRefresher({
    mint: async () => {
      mints++
      return { token: `ems_${mints}`, expiresIn: 1800 }
    },
    apply: () => {},
    ...clock,
  })

  const [first, second] = await Promise.all([refresher.renew(), refresher.renew()])

  assert.equal(mints, 1)
  assert.equal(first, 'ems_1')
  assert.equal(second, 'ems_1')
})

test('a failed renewal keeps the previous token, reports it, and can be retried', async () => {
  const clock = createClock()
  const applied: string[] = []
  const errors: unknown[] = []
  let attempt = 0
  const refresher = createEmbedTokenRefresher({
    mint: async () => {
      attempt++
      if (attempt === 1) throw new Error('exchange failed')
      return { token: 'ems_second_try', expiresIn: 1800 }
    },
    apply: (token) => applied.push(token),
    onError: (error) => errors.push(error),
    ...clock,
  })

  await assert.rejects(() => refresher.renew(), /exchange failed/)
  await flush()

  assert.deepEqual(applied, [], 'a failed mint must not replace a working token')
  assert.equal(errors.length, 1)
  assert.equal(clock.pendingCount, 0, 'a failure must not schedule a retry storm')

  assert.equal(await refresher.renew(), 'ems_second_try')
  assert.deepEqual(applied, ['ems_second_try'])
  assert.equal(clock.pendingCount, 1, 'a successful retry re-arms the timer')
})

test('a renewal that returns no token is treated as a failure', async () => {
  const clock = createClock()
  const refresher = createEmbedTokenRefresher({
    mint: async () => ({ token: '', expiresIn: 1800 }),
    apply: () => assert.fail('an empty token must never be applied'),
    ...clock,
  })

  await assert.rejects(() => refresher.renew(), /no token/)
})

test('stop cancels the timer and rejects further renewals', async () => {
  const clock = createClock()
  let mints = 0
  const refresher = createEmbedTokenRefresher({
    mint: async () => {
      mints++
      return { token: 'ems_late', expiresIn: 1800 }
    },
    apply: () => {},
    ...clock,
  })

  refresher.arm(1800)
  refresher.stop()

  assert.equal(clock.pendingCount, 0)
  await assert.rejects(() => refresher.renew(), /stopped/)
  assert.equal(mints, 0)
})

test('arming again replaces the pending timer instead of stacking', () => {
  const clock = createClock()
  const refresher = createEmbedTokenRefresher({
    mint: async () => ({ token: 't', expiresIn: 1800 }),
    apply: () => {},
    ...clock,
  })

  refresher.arm(1800)
  refresher.arm(1800)

  assert.equal(clock.pendingCount, 1)
})
