import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { reactive } from 'vue'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

function mount(t: TestContext, overrides: Record<string, unknown> = {}) {
  const config = reactive({
    chunkSize: 512,
    chunkOverlap: 80,
    separators: ['\n\n'],
    enableParentChild: true,
    parentChunkSize: 4096,
    childChunkSize: 384,
    childChunkOverlap: undefined as number | undefined,
    strategy: 'auto',
    tokenLimit: 0,
    languages: [] as string[],
    ...overrides,
  })
  const updates: Array<Record<string, unknown>> = []
  const { vm } = fixture(t).component(new URL('./KBChunkingSettings.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'tdesign-icons-vue-next': { ChevronRightIcon: {} },
  }, { config, 'onUpdate:config': (value: Record<string, unknown>) => updates.push(value) })
  return { vm, config, updates }
}

test('overlap row is relabeled to parent scope while parent-child chunking is on', async t => {
  const { vm } = mount(t)
  assert.equal(vm.overlapLabelKey, 'knowledgeEditor.chunking.parentOverlapLabel')
  assert.equal(vm.overlapDescriptionKey, 'knowledgeEditor.chunking.parentOverlapDescription')
  vm.localEnableParentChild = false
  assert.equal(vm.overlapLabelKey, 'knowledgeEditor.chunking.overlapLabel')
  assert.equal(vm.overlapDescriptionKey, 'knowledgeEditor.chunking.overlapDescription')
})

test('overlap warning compares against the size the overlap actually applies to', async t => {
  const { vm } = mount(t, { chunkSize: 512, chunkOverlap: 300, parentChunkSize: 4096 })
  // 300 >= 512/2 but far below 4096/2: in parent-child mode the overlap
  // shapes parent boundaries (child overlap is derived as childSize/5),
  // so the single-level size must not drive the warning.
  assert.equal(vm.overlapTooHigh, false)
  vm.localEnableParentChild = false
  assert.equal(vm.overlapTooHigh, true)
})

test('toggling parent-child preserves single-level values for the round trip', async t => {
  const { vm, updates } = mount(t, { chunkSize: 1024, chunkOverlap: 100 })
  vm.localEnableParentChild = false
  vm.handleParentChildChange()
  assert.equal(updates.length, 1)
  assert.equal(updates[0].enableParentChild, false)
  assert.equal(updates[0].chunkSize, 1024)
  assert.equal(updates[0].chunkOverlap, 100)
})

test('external config changes resync the form and the overlap wording', async t => {
  const { vm, config } = mount(t)
  config.enableParentChild = false
  config.chunkSize = 2048
  await flush()
  assert.equal(vm.localEnableParentChild, false)
  assert.equal(vm.localChunkSize, 2048)
  assert.equal(vm.overlapLabelKey, 'knowledgeEditor.chunking.overlapLabel')
})

test('child overlap uses the default until unchecked, then tracks custom edits', async t => {
  const { vm, updates } = mount(t)
  // Default checked: derived from child size (384/5 = 76), ceiling childSize/2.
  assert.equal(vm.childOverlapUseDefault, true)
  assert.equal(vm.localChildChunkOverlap, 76)
  assert.equal(vm.maxChildChunkOverlap, 192)

  // Changing child size re-derives the default value and still emits default.
  vm.localChildChunkSize = 1024
  vm.handleChildChunkSizeChange()
  assert.equal(vm.localChildChunkOverlap, 204)
  assert.equal(updates.at(-1)!.childChunkOverlap, undefined)

  // Unchecking pins the displayed derived value as the custom starting point.
  vm.childOverlapUseDefault = false
  vm.handleChildOverlapDefaultChange(false)
  assert.equal(updates.at(-1)!.childChunkOverlap, 204)

  // The enabled slider now edits an explicit value (0 allowed).
  vm.localChildChunkOverlap = 0
  vm.handleChildChunkOverlapChange()
  assert.equal(vm.childOverlapUseDefault, false)
  assert.equal(updates.at(-1)!.childChunkOverlap, 0)

  // Custom values survive child-size changes, clamped to the new ceiling.
  vm.localChildChunkSize = 64
  vm.handleChildChunkSizeChange()
  assert.equal(vm.localChildChunkOverlap, 0)

  // Re-checking returns to the derived default.
  vm.childOverlapUseDefault = true
  vm.handleChildOverlapDefaultChange(true)
  assert.equal(vm.localChildChunkOverlap, 12) // floor(64/5)
  assert.equal(updates.at(-1)!.childChunkOverlap, undefined)
})

test('explicit zero child overlap from saved config is not treated as the default', async t => {
  const { vm } = mount(t, { childChunkOverlap: 0 })
  assert.equal(vm.childOverlapUseDefault, false)
  assert.equal(vm.localChildChunkOverlap, 0)
})

test('external config with explicit child overlap unchecks the default', async t => {
  const { vm, config } = mount(t)
  config.childChunkOverlap = 40
  await flush()
  assert.equal(vm.childOverlapUseDefault, false)
  assert.equal(vm.localChildChunkOverlap, 40)
})