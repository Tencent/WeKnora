import assert from 'node:assert/strict'
import test from 'node:test'
import { buildUpdate, subjectKey, type ACLState } from './model.ts'

const state: ACLState = { mode: 'restricted', status: 'active', version: 3, subjects: [{ type: 'user', id: 'a' }] }

test('local updates include the loaded version and preserve explicit empty ACL', () => {
  assert.deepEqual(buildUpdate(state, 'restricted', []), { mode: 'restricted', expected_version: 3, subjects: [] })
  assert.deepEqual(buildUpdate(state, 'inherit', state.subjects), { mode: 'inherit', expected_version: 3, subjects: [] })
})

test('external policies cannot be submitted and duplicate or malformed subjects are rejected', () => {
  assert.throws(() => buildUpdate({ ...state, mode: 'external' }, 'inherit', []))
  assert.throws(() => buildUpdate(state, 'restricted', [{ type: 'user', id: 'a' }, { type: 'user', id: 'a' }]))
  assert.throws(() => buildUpdate(state, 'restricted', [{ type: 'external_group', id: 'g' }]))
  assert.throws(() => buildUpdate(state, 'restricted', [{ type: 'user', id: ' a ' }]))
  assert.notEqual(subjectKey({ type: 'external_group', id: 'g', identity_namespace: 'one' }), subjectKey({ type: 'external_group', id: 'g', identity_namespace: 'two' }))
})
