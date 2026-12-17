import assert from 'node:assert/strict'
import test from 'node:test'
import { deferredWindow, formatDeferredResume } from './knowledgeProcessingWindow.ts'

const now = new Date(2026, 11, 17, 10, 0, 0) // local time, Dec 17 10:00

test('a deferred row reports the window and the local resume time', () => {
  const until = new Date(2026, 11, 17, 22, 0, 0)
  const info = deferredWindow({ deferred_until: until.toISOString(), execution_window: '22:00-04:00' }, now)
  assert.deepEqual(info, { resume: '22:00', window: '22:00-04:00' })
})

test('a resume instant on another day keeps the date', () => {
  assert.equal(formatDeferredResume(new Date(2026, 11, 18, 6, 0, 0), now), '12-18 06:00')
})

test('missing or malformed deferred work is not treated as waiting', () => {
  assert.equal(deferredWindow({}, now), null)
  assert.equal(deferredWindow({ deferred_until: null }, now), null)
  assert.equal(deferredWindow({ deferred_until: 'not a date', execution_window: '22:00-04:00' }, now), null)
  assert.deepEqual(deferredWindow({ deferred_until: new Date(2026, 11, 17, 22, 0, 0).toISOString() }, now), {
    resume: '22:00',
    window: '',
  })
})
