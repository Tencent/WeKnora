import assert from 'node:assert/strict'
import test from 'node:test'
import { initialSidebarCollapsed } from './sidebarWidth.ts'

test('first visits reserve the conversation area on phones and retain the desktop menu', () => {
  assert.equal(initialSidebarCollapsed(null, 320), true)
  assert.equal(initialSidebarCollapsed(null, 390), true)
  assert.equal(initialSidebarCollapsed(null, 767), true)
  assert.equal(initialSidebarCollapsed(null, 768), false)
  assert.equal(initialSidebarCollapsed(null, 1440), false)
})

test('an explicit sidebar preference survives changes in screen size', () => {
  assert.equal(initialSidebarCollapsed('false', 320), false)
  assert.equal(initialSidebarCollapsed('true', 1440), true)
  assert.equal(initialSidebarCollapsed('invalid', 390), true)
})
