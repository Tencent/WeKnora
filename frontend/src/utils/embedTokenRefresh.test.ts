import assert from 'node:assert/strict'
import test from 'node:test'

import { createEmbedTokenRefresher } from './embedTokenRefresh.ts'

function setup(
  mint: () => Promise<{ token: string; expiresIn: number }> = async () => ({
    token: 'ems_renewed',
    expiresIn: 1800,
  }),
  expiresIn = 120,
) {
  let now = 1_000_000
  let mints = 0
  const applied: string[] = []
  const refresher = createEmbedTokenRefresher({
    initial: { token: 'ems_original', expiresIn, receivedAt: now },
    mint: () => {
      mints++
      return mint()
    },
    apply: (token) => applied.push(token),
    now: () => now,
  })
  return {
    refresher,
    applied,
    advance: (seconds: number) => { now += seconds * 1000 },
    get mints() { return mints },
  }
}

test('an idle iframe never schedules or mints a token', (t) => {
  const unexpectedTimer = () => assert.fail('idle token renewal must not schedule a timer')
  t.mock.method(globalThis, 'setTimeout', unexpectedTimer)
  t.mock.method(globalThis, 'setInterval', unexpectedTimer)

  const h = setup()
  h.advance(3 * 60 * 60)

  assert.equal(h.mints, 0)
  assert.deepEqual(h.applied, [])
  h.refresher.stop()
})

test('uses a fresh token and renews on demand within 30 seconds of expiry', async () => {
  const h = setup()
  h.advance(89)
  assert.equal(await h.refresher.getToken(), 'ems_original')
  assert.equal(h.mints, 0)

  h.advance(2)
  assert.equal(await h.refresher.getToken(), 'ems_renewed')
  assert.equal(await h.refresher.getToken(), 'ems_renewed')
  assert.equal(h.mints, 1)
  assert.deepEqual(h.applied, ['ems_renewed'])
})

test('treats a zero or invalid advertised lifetime as 30 minutes', async () => {
  const h = setup(async () => ({ token: 'ems_renewed', expiresIn: Number.NaN }), 0)
  h.advance(1769)
  assert.equal(await h.refresher.getToken(), 'ems_original')
  assert.equal(h.mints, 0)

  h.advance(32)
  assert.equal(await h.refresher.getToken(), 'ems_renewed')
  h.advance(1769)
  assert.equal(await h.refresher.getToken(), 'ems_renewed')
  assert.equal(h.mints, 1, 'a replacement with missing lifetime should also remain fresh for the fallback window')
})

test('renews a rejected current token but reuses a different unexpired replacement', async () => {
  const h = setup(async () => ({ token: 'ems_renewed', expiresIn: 60 }))

  assert.equal(await h.refresher.getToken('ems_original'), 'ems_renewed')
  h.advance(45)
  assert.equal(await h.refresher.getToken('ems_original'), 'ems_renewed')
  assert.equal(h.mints, 1, 'a late 401 for the original token must not trigger another exchange')
})

test('concurrent preflight and rejected-token requests share one exchange', async () => {
  let finishMint!: (token: { token: string; expiresIn: number }) => void
  const pending = new Promise<{ token: string; expiresIn: number }>((resolve) => { finishMint = resolve })
  const h = setup(() => pending)
  h.advance(121)

  const first = h.refresher.getToken()
  const later = h.refresher.getToken('ems_original')
  finishMint({ token: 'ems_renewed', expiresIn: 1800 })

  assert.deepEqual(await Promise.all([first, later]), ['ems_renewed', 'ems_renewed'])
  assert.equal(h.mints, 1)
  assert.deepEqual(h.applied, ['ems_renewed'])
})

test('falls back after a transient exchange failure only while the old token remains usable', async () => {
  const h = setup(async () => { throw new Error('exchange failed') })
  h.advance(95)

  assert.equal(await h.refresher.getToken(), 'ems_original')
  h.advance(26)
  await assert.rejects(() => h.refresher.getToken(), /exchange failed/)
  assert.equal(h.mints, 2)
  assert.deepEqual(h.applied, [])
})

test('a token that expires while exchange is pending is not used as fallback', async () => {
  let failMint!: (error: Error) => void
  const pending = new Promise<never>((_resolve, reject) => { failMint = reject })
  const h = setup(() => pending)
  h.advance(95)

  const checking = assert.rejects(h.refresher.getToken(), /exchange failed/)
  h.advance(26)
  failMint(new Error('exchange failed'))
  await checking
  assert.deepEqual(h.applied, [])
})

test('does not fall back to an explicitly rejected token or accept an empty replacement', async () => {
  const h = setup(async () => ({ token: '', expiresIn: 1800 }))

  await assert.rejects(() => h.refresher.getToken('ems_original'))
  assert.equal(h.mints, 1)
  assert.deepEqual(h.applied, [])
})

test('stop prevents applying a completed exchange and further minting', async () => {
  let finishMint!: (token: { token: string; expiresIn: number }) => void
  const pending = new Promise<{ token: string; expiresIn: number }>((resolve) => { finishMint = resolve })
  const h = setup(() => pending)

  const exchange = Promise.allSettled([h.refresher.getToken('ems_original')])
  h.refresher.stop()
  finishMint({ token: 'ems_late', expiresIn: 1800 })
  await exchange
  await assert.rejects(() => h.refresher.getToken('ems_original'))

  assert.equal(h.mints, 1)
  assert.deepEqual(h.applied, [])
})

test('a rejected token is no longer a fallback for a concurrent preflight', async () => {
  let failMint!: (error: Error) => void
  const pending = new Promise<never>((_resolve, reject) => { failMint = reject })
  const h = setup(() => pending)
  h.advance(95)

  const preflight = assert.rejects(h.refresher.getToken(), /exchange failed/)
  const replay = assert.rejects(h.refresher.getToken('ems_original'), /exchange failed/)
  failMint(new Error('exchange failed'))

  await Promise.all([preflight, replay])
  assert.equal(h.mints, 1)
})

test('a failed exchange rejecting a plain axios error object surfaces its message', async () => {
  const h = setup(() => Promise.reject({ status: 503, message: 'embed channel disabled' }))
  h.advance(600)

  await assert.rejects(
    () => h.refresher.getToken(),
    (error: unknown) => error instanceof Error && error.message === 'embed channel disabled',
  )
  assert.equal(h.mints, 1)
  assert.deepEqual(h.applied, [])
})

test('a failed exchange with a non-Error rejection still surfaces an Error', async () => {
  const h = setup(() => Promise.reject('network down'))
  h.advance(600)

  await assert.rejects(
    () => h.refresher.getToken(),
    (error: unknown) => error instanceof Error && error.message === 'network down',
  )
  assert.deepEqual(h.applied, [])
})
