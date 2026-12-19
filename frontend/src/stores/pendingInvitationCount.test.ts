import assert from 'node:assert/strict'
import test from 'node:test'
import { createPendingInvitationCounter } from './pendingInvitationCount.ts'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

/** A counter whose fetchCount is answered by the test through `fetches`. */
function setup(initial = 0) {
  let count = initial
  const fetches: ReturnType<typeof deferred<number | null>>[] = []
  const counter = createPendingInvitationCounter({
    getCount: () => count,
    setCount: (n) => { count = n },
    fetchCount: () => {
      const d = deferred<number | null>()
      fetches.push(d)
      return d.promise
    },
  })
  const flush = () => new Promise<void>((resolve) => setImmediate(resolve))
  /** Applies the list GET snapshot for `ids` that was sent at `seq`. */
  const applyList = (seq: number, ...ids: number[]) => counter.applySnapshot(seq, ids.length, ids)
  return { counter, fetches, flush, applyList, count: () => count }
}

test('a) stale poll issued before a newer list snapshot cannot roll the badge back', async () => {
  const s = setup()
  assert.equal(s.applyList(s.counter.beginRequest(), 1, 2), true)
  assert.equal(s.count(), 2)

  const actionStart = s.counter.beginAction()
  const pollSeq = s.counter.beginRequest() // poll sent before the list below
  const listSeq = s.counter.beginRequest()
  assert.equal(s.applyList(listSeq, 2), true)
  assert.equal(s.count(), 1)

  assert.equal(s.counter.applySnapshot(pollSeq, 2), false, 'older poll is dropped')
  assert.equal(s.count(), 1)

  s.counter.commitHandled(1, actionStart)
  assert.equal(s.count(), 1, 'the list already excluded row 1: no decrement')
  assert.equal(s.fetches.length, 1)
  s.fetches[0].resolve(1)
  await s.flush()
  assert.equal(s.count(), 1)
})

test('a) variant: the old poll resolving through refresh() after the list is dropped', async () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1, 2)
  const actionStart = s.counter.beginAction()
  const poll = s.counter.refresh() // sent before the list
  s.applyList(s.counter.beginRequest(), 2)
  s.fetches[0].resolve(2)
  await poll
  assert.equal(s.count(), 1)
  s.counter.commitHandled(1, actionStart)
  assert.equal(s.count(), 1)
  s.fetches[1].resolve(1)
  await s.flush()
  assert.equal(s.count(), 1)
})

test('b) a fresh poll after a new invitation arrived is not decremented', async () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1, 2)
  const actionStart = s.counter.beginAction()
  s.applyList(s.counter.beginRequest(), 2)
  assert.equal(s.count(), 1)

  const poll = s.counter.refresh() // sent later: invitation 3 arrived
  s.fetches[0].resolve(2)
  await poll
  assert.equal(s.count(), 2)

  s.counter.commitHandled(1, actionStart)
  assert.equal(s.count(), 2, 'ambiguous count-only base: leave the value alone')
  s.fetches[1].resolve(2)
  await s.flush()
  assert.equal(s.count(), 2)
})

test('c) base older than the action: success decrements immediately', () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1, 2)
  const actionStart = s.counter.beginAction()
  s.counter.commitHandled(1, actionStart)
  assert.equal(s.count(), 1)
})

test('d) two concurrent actions from base 2 end at 0', async () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1, 2)
  const start1 = s.counter.beginAction()
  const start2 = s.counter.beginAction()
  s.counter.commitHandled(1, start1)
  assert.equal(s.count(), 1)
  s.counter.commitHandled(2, start2)
  assert.equal(s.count(), 0)

  // The first refresh predates the second commit and is discarded; the last one wins.
  assert.equal(s.fetches.length, 2)
  s.fetches[0].resolve(1)
  s.fetches[1].resolve(0)
  await s.flush()
  assert.equal(s.count(), 0)
})

test('e) list snapshot after action start that still has the row decrements once', async () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1, 2)
  const actionStart = s.counter.beginAction()
  s.applyList(s.counter.beginRequest(), 1, 2)
  assert.equal(s.count(), 2)

  s.counter.commitHandled(1, actionStart)
  assert.equal(s.count(), 1)
  s.counter.commitHandled(1, actionStart)
  assert.equal(s.count(), 1, 'a duplicate commit for the same id does not decrement again')
  s.fetches[0].resolve(1)
  s.fetches[1].resolve(1)
  await s.flush()
  assert.equal(s.count(), 1)
})

test('f) a poll issued before the action succeeded but resolving after is discarded', async () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1, 2)
  const actionStart = s.counter.beginAction()
  const stalePoll = s.counter.refresh()
  s.counter.commitHandled(1, actionStart)
  assert.equal(s.count(), 1)

  s.fetches[0].resolve(2) // server answered before it committed the action
  await stalePoll
  assert.equal(s.count(), 1)

  s.fetches[1].resolve(1) // the authoritative refresh
  await s.flush()
  assert.equal(s.count(), 1)
})

test('f) variant: a count-only response sent before success cannot revive the badge', () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1, 2)
  const actionStart = s.counter.beginAction()
  const countSeq = s.counter.beginRequest()
  s.counter.commitHandled(1, actionStart)
  assert.equal(s.counter.applySnapshot(countSeq, 2), false)
  assert.equal(s.count(), 1)
})

test('f) variant: a list snapshot sent before success (handled row filtered out) is applied even if the refresh fails', async () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1)
  assert.equal(s.count(), 1)
  const actionStart = s.counter.beginAction()
  const listSeq = s.counter.beginRequest() // reopened dialog's GET, sent before the action succeeded
  s.counter.commitHandled(1, actionStart)
  assert.equal(s.count(), 0)

  s.fetches[0].resolve(null) // the authoritative refresh fails
  await s.flush()
  assert.equal(s.count(), 0)

  // The GET answers with a NEW invitation 3 (row 1 would already be filtered by the dialog).
  assert.equal(s.applyList(listSeq, 3), true)
  assert.equal(s.count(), 1)
})

test('f) variant: a list snapshot applied before success still decrements once, then the refresh settles', async () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1)
  const actionStart = s.counter.beginAction()
  assert.equal(s.applyList(s.counter.beginRequest(), 1, 3), true)
  assert.equal(s.count(), 2)
  s.counter.commitHandled(1, actionStart)
  assert.equal(s.count(), 1)
  s.fetches[0].resolve(1)
  await s.flush()
  assert.equal(s.count(), 1)
})

test('g) invalidate() discards in-flight requests and the next snapshot applies', async () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1, 2)
  const inFlight = s.counter.refresh()
  const listSeq = s.counter.beginRequest()
  s.counter.invalidate()

  s.fetches[0].resolve(7)
  await inFlight
  assert.equal(s.applyList(listSeq, 5, 6, 7), false)
  assert.equal(s.count(), 2, 'in-flight results of the old session are ignored')

  // A snapshot sequenced lower than the old base would normally lose; after invalidate it applies.
  assert.equal(s.applyList(s.counter.beginRequest(), 9), true)
  assert.equal(s.count(), 1)
})

test('g) invalidate() discards an in-flight list snapshot even though lists ignore the action floor', () => {
  const s = setup()
  s.applyList(s.counter.beginRequest(), 1, 2)
  const listSeq = s.counter.beginRequest()
  s.counter.invalidate()
  assert.equal(s.applyList(listSeq, 5, 6, 7), false)
  assert.equal(s.count(), 2)
  assert.equal(s.applyList(s.counter.beginRequest(), 9), true)
  assert.equal(s.count(), 1)
})

test('h) refresh() failure keeps the last value', async () => {
  let count = 3
  let mode: 'null' | 'throw' | 'reject' = 'null'
  const counter = createPendingInvitationCounter({
    getCount: () => count,
    setCount: (n) => { count = n },
    fetchCount: () => {
      if (mode === 'throw') throw new Error('sync failure')
      if (mode === 'reject') return Promise.reject(new Error('async failure'))
      return Promise.resolve(null)
    },
  })
  for (const next of ['null', 'throw', 'reject'] as const) {
    mode = next
    await counter.refresh()
    assert.equal(count, 3, `${next} keeps the last value`)
  }
})

test('applySnapshot applies only strictly newer responses', () => {
  const s = setup()
  const first = s.counter.beginRequest()
  const second = s.counter.beginRequest()
  assert.equal(s.counter.applySnapshot(second, 4), true)
  assert.equal(s.counter.applySnapshot(first, 1), false)
  assert.equal(s.counter.applySnapshot(second, 9), false)
  assert.equal(s.count(), 4)
})
