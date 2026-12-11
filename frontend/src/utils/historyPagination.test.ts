import assert from 'node:assert/strict'
import test from 'node:test'
import { reactive, toRaw } from 'vue'
import { advanceMessageHistoryPosition, createMessageHistoryPosition, captureHistorySnapshot, replaceHistorySnapshot, dedupeHistoryMessages } from './historyPagination'

test('legacy pages retain the original timestamp verbatim and stop at short or stalled pages', () => {
  const at = '2026-12-02T01:02:03.123456789+08:00'
  const initial = createMessageHistoryPosition()
  const full = advanceMessageHistoryPosition(initial, {}, [{ created_at: at }], 1)
  assert.equal(full.position.beforeTime, at)
  assert.equal(full.hasMore, true)
  assert.equal(full.cursorAdvanced, true)
  const stalled = advanceMessageHistoryPosition(full.position, {}, [{ created_at: at }], 1)
  assert.equal(stalled.hasMore, false)
  assert.equal(stalled.cursorAdvanced, false)
  assert.equal(advanceMessageHistoryPosition(full.position, {}, [], 1).hasMore, false)
  assert.equal(advanceMessageHistoryPosition(initial, {}, [{ created_at: at }], 2).hasMore, false)
})

test('a legacy first page can upgrade to opaque continuation without mixing filters', () => {
  const legacy = advanceMessageHistoryPosition(createMessageHistoryPosition(), {}, [{ created_at: 'raw' }], 1)
  const modern = advanceMessageHistoryPosition(legacy.position, { next_cursor: 'opaque' }, [{ created_at: 'raw' }], 20)
  assert.equal(modern.position.beforeTime, '')
  assert.equal(modern.position.cursor, 'opaque')
  assert.equal(modern.hasMore, true)
  const eof = advanceMessageHistoryPosition(modern.position, { next_cursor: '' }, [{ created_at: 'raw' }], 1)
  assert.equal(eof.hasMore, false)
  assert.equal(eof.cursorAdvanced, true)
})

test('rejected cursor metadata leaves the previous position intact for retries', () => {
  const current = advanceMessageHistoryPosition(createMessageHistoryPosition(), { next_cursor: 'first' }, [{ created_at: 'raw' }], 20).position
  for (const next_cursor of [undefined, null, 0, {}, 'first']) {
    assert.throws(() => advanceMessageHistoryPosition(current, { next_cursor }, [], 20), /cursor/)
    assert.equal(current.cursor, 'first')
    assert.deepEqual([...current.seenCursors], ['first'])
  }
  assert.throws(() => advanceMessageHistoryPosition(createMessageHistoryPosition(), { next_cursor: null }, [], 20), /cursor/)
})

test('an empty modern page is EOF only with an explicit empty cursor', () => {
  const initial = createMessageHistoryPosition()
  assert.throws(() => advanceMessageHistoryPosition(initial, { next_cursor: 'ghost' }, [], 20), /cursor/)
  assert.equal(advanceMessageHistoryPosition(initial, { next_cursor: '' }, [], 20).hasMore, false)
  assert.equal(advanceMessageHistoryPosition(initial, {}, [], 20).hasMore, false)
})

test('snapshot ownership preserves local and active objects while replacing inactive server rows', () => {
  const rows = reactive<{ id?: string; role: string; is_completed?: boolean; content?: string }[]>([
    { id: 'old', role: 'assistant', is_completed: false },
    { role: 'user', content: 'unbound local question' },
    { id: 'active', role: 'assistant', is_completed: false },
  ])
  const snapshot = captureHistorySnapshot(rows, { assistantId: 'active' })
  const user = rows[1], active = rows[2]
  rows.push({ id: 'new', role: 'user' })
  replaceHistorySnapshot(rows, snapshot)
  assert.equal(rows[0], user)
  assert.equal(rows[1], active)
  assert.deepEqual(rows.map(row => row.id), [undefined, 'active', 'new'])
  assert.equal(captureHistorySnapshot(rows).has(toRaw(active)), true, 'inactive incomplete server rows can recover from history')
})

test('late-ID deduplication preserves the live object at the earliest known position', () => {
  const live = { id: 'bound', role: 'user', content: 'live question' }
  const rows = reactive([
    { id: 'bound', role: 'user', content: 'snapshot question' },
    { id: 'remote', role: 'user', content: 'newer remote question' },
    live,
  ])
  const preferred = new WeakSet([live])
  dedupeHistoryMessages(rows, preferred)
  assert.deepEqual(rows.map(row => row.id), ['bound', 'remote'])
  assert.equal(toRaw(rows[0]), live)
  rows.splice(0, rows.length, { id: 'kept', role: 'user', content: 'after clear or rewind' })
  dedupeHistoryMessages(rows, preferred, [{ id: 'bound' }, { id: 'kept' }])
  assert.deepEqual(rows.map(row => row.id), ['kept'], 'preferences do not resurrect removed live objects')
})
