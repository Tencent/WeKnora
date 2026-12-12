import assert from 'node:assert/strict'
import test from 'node:test'
import { initialSubjects, isManagementDisabled, planChange, accessWarning, hasChanges, buildUpdate, subjectKey, type ACLState } from './model.ts'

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

test('access warnings distinguish the current user from other identity types', () => {
  assert.equal(accessWarning('restricted', [], 'a'), 'emptyWarning')
  assert.equal(accessWarning('restricted', [{ type: 'api_key', id: 'a' }], 'a'), 'selfWarning')
  assert.equal(accessWarning('restricted', state.subjects, 'a'), '')
  assert.equal(accessWarning('inherit', state.subjects, 'a'), 'restoreWarning')
  assert.equal(hasChanges(state, 'inherit', state.subjects), true)
  const both = [...state.subjects, { type: 'user' as const, id: 'b' }]
  assert.equal(hasChanges({ ...state, subjects: both }, 'restricted', [...both].reverse()), false)
})

test('batch operations preserve other grants and use each snapshot version', () => {
  const a = { type: 'external_group', id: 'team', identity_namespace: 'a' } as const
  const b = { ...a, identity_namespace: 'b' }
  const state = { mode: 'restricted', status: 'active', version: 9, subjects: [a] } as const
  const initial = { ...state, subjects: [a] }
  const add = planChange(initial, 'add', [a, b])
  assert.deepEqual(add.update, { mode: 'restricted', expected_version: 9, subjects: [a, b] })
  assert.deepEqual(add.added, [b])
  assert.deepEqual(planChange(initial, 'replace', [b]).removed, [a])
  assert.deepEqual(planChange(initial, 'remove', [a]).update?.subjects, [])
  assert.deepEqual(planChange(initial, 'inherit', []).update, { mode: 'inherit', expected_version: 9, subjects: [] })
  assert.equal(planChange(initial, 'add', [a]).skip, 'unchanged')
  assert.equal(planChange(initial, 'remove', [b]).skip, 'unchanged')
  assert.equal(planChange(initial, 'replace', []).update, undefined)
  assert.deepEqual(initial.subjects, [a])
  const inherited = { ...initial, mode: 'inherit' as const, version: 0, subjects: [] }
  for (const action of ['add', 'remove', 'inherit'] as const) assert.equal(planChange(inherited, action, [a]).update, undefined)
  assert.equal(planChange(inherited, 'replace', [b]).update?.expected_version, 0)
  for (const action of ['add', 'remove', 'inherit', 'replace'] as const) {
    assert.equal(planChange({ ...initial, mode: 'external' }, action, [a]).update, undefined)
  }
})

test('editing an existing restriction never adds the editor or warns about an already absent grant', () => {
  assert.deepEqual(initialSubjects('me'), [{ type: 'user', id: 'me' }])
  assert.deepEqual(initialSubjects('me', state), state.subjects)
  assert.deepEqual(initialSubjects('me', { ...state, subjects: [] }), [])
  assert.equal(accessWarning('restricted', [...state.subjects, { type: 'user', id: 'b' }], 'me', state), '')
  assert.equal(accessWarning('restricted', [], 'me', state), 'emptyWarning')
})

test('only an unregistered management route allows uploads without access options', () => {
  assert.equal(isManagementDisabled({ status: 404, message: '404 page not found' }), true)
  for (const error of [undefined, new Error(), { status: 403 }, { status: 404 }, { status: 503 }]) {
    assert.equal(isManagementDisabled(error), false)
  }
})
