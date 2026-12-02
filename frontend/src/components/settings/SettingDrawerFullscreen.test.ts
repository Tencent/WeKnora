import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { fixture } from '../../test-utils/vueFixture.ts'

function setup(t: TestContext) {
  const storage = new Map<string, string>()
  const harness = fixture(t)
  harness.evaluate("document.removeEventListener = () => {}; document.body = { style: {} }", {})
  Object.assign(harness.window, {
    localStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => storage.set(key, value),
    },
  })
  const mount = (rememberMaximized: boolean) => harness.component(
    new URL('./SettingDrawer.vue', import.meta.url),
    { 'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) } },
    { visible: true, title: 'Editor', maximizable: true, rememberMaximized, storageKey: 'editor-width' },
  )
  return { mount, storage }
}

test('an opted-in editor restores its full-screen preference without overwriting its normal width', t => {
  const { mount, storage } = setup(t)
  storage.set('editor-width', '680')
  const editor = mount(true)
  editor.vm.toggleMaximized()
  assert.equal(storage.get('editor-width:maximized'), '1')
  assert.equal(storage.get('editor-width'), '680')
  editor.close()

  const reopened = mount(true)
  assert.equal(reopened.vm.maximized, true)
  reopened.vm.toggleMaximized()
  assert.equal(reopened.vm.maximized, false)
  assert.equal(reopened.vm.effectiveWidth, '680px')
  assert.equal(storage.get('editor-width:maximized'), '0')
})

test('other maximizable drawers do not load or overwrite a stored preference', t => {
  const { mount, storage } = setup(t)
  storage.set('editor-width:maximized', '1')
  const ordinary = mount(false)
  assert.equal(ordinary.vm.maximized, false)
  ordinary.vm.toggleMaximized()
  ordinary.vm.toggleMaximized()
  assert.equal(storage.get('editor-width:maximized'), '1')
})
