import assert from 'node:assert/strict'
import test from 'node:test'
import { parserCheckPassed } from './parserEngineCheck'

test('a connected reader needs a fresh successful probe', () => {
  for (const status of ['failed', 'disconnected', 'cached', 'stale'] as const) {
    assert.equal(parserCheckPassed('builtin', { data: [], remote_engines_status: status }, true), false)
  }
  assert.equal(parserCheckPassed('builtin', { data: [], remote_engines_status: 'ok' }, true), true)
})

test('older servers still use the connection state', () => {
  assert.equal(parserCheckPassed('builtin', { data: [] }, true), true)
  assert.equal(parserCheckPassed('builtin', { data: [] }, false), false)
})

test('independent engines use their own current result and missing engines fail', () => {
  const data = [{ Name: 'simple', Description: '', FileTypes: [], Available: true }]
  assert.equal(parserCheckPassed('simple', { data, remote_engines_status: 'failed' }, false), true)
  assert.equal(parserCheckPassed('missing', { data }, true), false)
})
