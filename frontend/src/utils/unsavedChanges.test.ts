import assert from 'node:assert/strict'
import test from 'node:test'
import { hasUnsavedChanges, registerUnsavedChanges } from './unsavedChanges'

test('any registered editor with changes counts until it unregisters', () => {
  let dirty = false
  const clean = registerUnsavedChanges(() => false)
  const editor = registerUnsavedChanges(() => dirty)
  const broken = registerUnsavedChanges(() => { throw new Error('torn down') })
  assert.equal(hasUnsavedChanges(), false)
  dirty = true
  assert.equal(hasUnsavedChanges(), true)
  editor()
  assert.equal(hasUnsavedChanges(), false, 'an unregistered editor no longer counts')
  clean()
  broken()
})


test('refresh and tab close are guarded only while a registered editor is dirty', t => {
  const browser = new EventTarget()
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'window')
  Object.defineProperty(globalThis, 'window', { value: browser, configurable: true })
  let dirty = false
  const unregister = registerUnsavedChanges(() => dirty)
  t.after(() => {
    unregister()
    if (previous) Object.defineProperty(globalThis, 'window', previous)
    else Reflect.deleteProperty(globalThis, 'window')
  })
  const unload = () => {
    const event = new Event('beforeunload', { cancelable: true })
    Object.defineProperty(event, 'returnValue', { value: '', writable: true })
    browser.dispatchEvent(event)
    return event.defaultPrevented
  }
  assert.equal(unload(), false, 'an untouched draft can leave')
  dirty = true
  assert.equal(unload(), true, 'typing then refreshing must ask before losing the draft')
  dirty = false
  assert.equal(unload(), false, 'saving the draft removes the warning')
  dirty = true
  unregister()
  assert.equal(unload(), false, 'unmounted editors cannot block navigation')
})
