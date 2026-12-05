import assert from 'node:assert/strict'
import test from 'node:test'
import { documentValidity } from './documentValidity'

test('a validity date remains effective on the whole local calendar day', () => {
  assert.deepEqual(documentValidity('2026-12-03', new Date(2026, 11, 3, 23, 59, 59)), {
    date: '2026-12-03', expired: false,
  })
  assert.deepEqual(documentValidity('2026-12-03', new Date(2026, 11, 4)), {
    date: '2026-12-03', expired: true,
  })
})

test('keeps valid leap dates and ignores ambiguous, impossible, or absent metadata', () => {
  assert.deepEqual(documentValidity('2028-02-29', new Date(2028, 1, 29)), {
    date: '2028-02-29', expired: false,
  })
  for (const value of [undefined, null, 20261203, '03/12/2026', '2026-02-29', '2026-12-03T00:00:00Z']) {
    assert.equal(documentValidity(value), null)
  }
})
