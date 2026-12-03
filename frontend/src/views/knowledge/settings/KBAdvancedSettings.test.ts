import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import * as vue from 'vue'
import { parse, compileScript } from '@vue/compiler-sfc'
import { fixture, flush } from '../../../test-utils/vueFixture'
import { autoTagFromAPI } from '../../../utils/autoTagConfig'

function mount(t: TestContext, initial = autoTagFromAPI()) {
  const f = fixture(t)
  const { descriptor } = parse(readFileSync(new URL('./KBAdvancedSettings.vue', import.meta.url), 'utf8'))
  const source = compileScript(descriptor, { id: 'auto-tag-settings' }).content
    .replace('__expose();', '')
    .replace('return __returned__', '__expose(__returned__); return __returned__')
  const component = f.evaluate(source, {
    vue, '@/components/ModelSelector.vue': { default: {} },
    '@/utils/autoTagConfig': { autoTagFromAPI },
  }).default
  const updates: any[] = []
  const props = vue.reactive({ autoTag: initial, 'onUpdate:autoTag': (value: any) => updates.push(value) })
  const child = vue.ref<any>()
  component.render = () => null
  // A parent render is needed for reactive prop replacement, as in the editor.
  const parent = { setup: () => () => vue.h(component, { ...props, ref: child }) }
  const mounted = f.mount(parent)
  return { ...mounted, get vm() { return child.value }, props, updates }
}

test('actual settings controller emits explicit zero and false without losing model or manual-tag policy', t => {
  const { vm, updates } = mount(t, autoTagFromAPI({ enabled: true, model_id: 'owner-model', min_confidence: 0.95, require_confidence: true }))
  vm.localAutoTag.minConfidence = 0
  vm.localAutoTag.requireConfidence = false
  vm.emitAutoTag()
  assert.equal(updates[0].minConfidence, 0)
  assert.equal(updates[0].requireConfidence, false)
  assert.equal(updates[0].modelId, 'owner-model')
  assert.equal(updates[0].skipIfTagged, true)
})

test('switching library resets its independent auto-tag policy', async t => {
  const { vm, props } = mount(t, autoTagFromAPI({ enabled: true, min_confidence: 0.95, require_confidence: true }))
  props.autoTag = autoTagFromAPI({ enabled: true })
  await flush()
  assert.equal(vm.localAutoTag.minConfidence, 0.75)
  assert.equal(vm.localAutoTag.requireConfidence, false)
})
