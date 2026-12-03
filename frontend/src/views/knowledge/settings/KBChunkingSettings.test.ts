import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { reactive } from 'vue'
import { fixture } from '../../../test-utils/vueFixture.ts'

function mount(t: TestContext, overrides: Record<string, unknown> = {}) {
  const config = reactive({
    chunkSize: 1000, chunkOverlap: 140, separators: ['\n\n'],
    enableParentChild: false, parentChunkSize: 4096, childChunkSize: 384,
    strategy: 'auto', tokenLimit: 0, languages: [],
    ...overrides,
  })
  const { vm } = fixture(t).component(new URL('./KBChunkingSettings.vue', import.meta.url), {
    'vue-i18n': {
      useI18n: () => ({
        t: (key: string, params?: Record<string, unknown>) =>
          params ? `${key}:${JSON.stringify(params)}` : key,
      }),
    },
    'tdesign-icons-vue-next': { ChevronRightIcon: {} },
    './KBChunkingDebug.vue': { default: {} },
  }, { config })
  return { vm, config }
}

test('parent-child mode marks chunk size inactive and previews fixed child overlap', t => {
  const { vm } = mount(t, { enableParentChild: true, childChunkSize: 384 })
  assert.equal(vm.parentChildOn, true)
  // Backend uses integer division (childSize / 5), so 384 -> 76, not 77.
  assert.equal(vm.childOverlapPreview, 76)

  // The component keeps its own local copy of the config, so exercise the
  // reactive source it actually reads (the slider v-model).
  vm.localChildChunkSize = 1024
  assert.equal(vm.childOverlapPreview, 204)

  vm.localEnableParentChild = false
  assert.equal(vm.parentChildOn, false)
})

test('chunk size stays authoritative when parent-child is off', t => {
  const { vm } = mount(t, { enableParentChild: false })
  assert.equal(vm.parentChildOn, false)
})

test('overlap warning ignores chunk size in parent-child mode', t => {
  const { vm } = mount(t, {
    enableParentChild: true, chunkSize: 400, chunkOverlap: 300, parentChunkSize: 4096,
  })
  // 300 >= 400/2 would warn, but children use the fixed child/5 overlap and
  // parents are 4096 wide, so the configured overlap is fine.
  assert.equal(vm.overlapTooHigh, false)

  vm.localParentChunkSize = 400
  assert.equal(vm.overlapTooHigh, true)
})

test('overlap warning still uses chunk size in single-level mode', t => {
  const { vm } = mount(t, { enableParentChild: false, chunkSize: 400, chunkOverlap: 300 })
  assert.equal(vm.overlapTooHigh, true)
})
