import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { nextTick, reactive } from 'vue'
import { fixture } from '../../../test-utils/vueFixture'

function mountGrid(t: TestContext) {
  const a = { id: 'a', parse_status: 'completed' }
  const b = { id: 'b', parse_status: 'completed' }
  const items = reactive([a, b])
  const f = fixture(t)
  const events: [boolean, string][] = []
  const { vm, close } = f.component(new URL('./DocumentCardView.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/files': { formatFileSize: () => '' },
    '@/utils/referenceSources': { formatReferenceSnippet: (text: string) => text },
    '@/utils/knowledgeProcessingStall': { shownStall: () => '' },
  }, { items, kbId: 'kb', selectedIds: new Set(), batchMode: false, canEdit: true,
    onMenuVisibleChange: (visible: boolean, item: { id: string }) => events.push([visible, item.id]),
    canDownload: true, canMutateKnowledge: true, traceAvailableById: {}, moveMenuMode: 'normal',
    moveTargetKbs: [], moveTargetsLoading: false, moveSelectedTargetName: '', moveMode: 'reparse', moveSubmitting: false })
  return { a, b, items, events, vm, close }
}

test('removing the active grid card resets the parent move menu', async (t) => {
  const { a, items, events, vm } = mountGrid(t)
  vm.onMenuVisibleChange(true, a)
  await nextTick()
  vm.handleAction('move', a)
  items.shift()
  await nextTick()
  assert.equal(vm.activeMenuId, null)
  assert.deepEqual(events, [[true, 'a'], [false, 'a']])

  items.push(a)
  await nextTick()
  assert.equal(vm.activeMenuId, null)
})

test('switching grid cards resets the move menu and ignores a late close', async (t) => {
  const { a, b, events, vm, close } = mountGrid(t)
  vm.onMenuVisibleChange(true, a)
  await nextTick()
  vm.handleAction('move', a)
  vm.onMenuVisibleChange(true, b)
  vm.onMenuVisibleChange(false, a)
  await nextTick()
  assert.equal(vm.activeMenuId, 'b')
  assert.deepEqual(events, [[true, 'a'], [false, 'a'], [true, 'b']])
  vm.handleAction('reparse', b)
  assert.equal(vm.activeMenuId, null)

  vm.onMenuVisibleChange(true, a)
  close()
  assert.deepEqual(events.at(-1), [false, 'a'])
})
