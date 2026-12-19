import assert from 'node:assert/strict'
import test from 'node:test'
import { readFileSync } from 'node:fs'
import { reactive } from 'vue'
import { fixture } from '../../../test-utils/vueFixture'

test('a grid menu follows its document after reorder and ignores another card closing', (t) => {
  const a = { id: 'a', parse_status: 'completed' }
  const b = { id: 'b', parse_status: 'completed' }
  const items = reactive([a, b])
  const f = fixture(t)
  const { vm } = f.component(new URL('./DocumentCardView.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/utils/files': { formatFileSize: () => '' },
    '@/utils/referenceSources': { formatReferenceSnippet: (text: string) => text },
    '@/utils/knowledgeProcessingStall': { shownStall: () => '' },
  }, { items, kbId: 'kb', selectedIds: new Set(), batchMode: false, canEdit: true,
    canDownload: true, canMutateKnowledge: true, traceAvailableById: {}, moveMenuMode: 'normal',
    moveTargetKbs: [], moveTargetsLoading: false, moveSelectedTargetName: '', moveMode: 'reparse', moveSubmitting: false })
  vm.onMenuVisibleChange(true, a, 0)
  assert.equal(vm.activeMenuId, 'a')
  items.reverse()
  assert.equal(items.find(item => item.id === vm.activeMenuId)?.id, 'a')
  // A moved from row 0 to row 1. A late close for B at row 0 must not close A.
  vm.onMenuVisibleChange(false, b, 0)
  assert.equal(vm.activeMenuId, 'a')
  vm.onMenuVisibleChange(false, a, 1)
  assert.equal(vm.activeMenuId, null)
  vm.onMenuVisibleChange(true, b, 0)
  vm.handleAction('reparse', b)
  assert.equal(vm.activeMenuId, null)
})

test('grid popup and trigger visibility bind to the document ID', () => {
  const source = readFileSync(new URL('./DocumentCardView.vue', import.meta.url), 'utf8')
  assert.match(source, /:visible="activeMenuId === item.id"/)
  assert.match(source, /:aria-expanded="activeMenuId === item.id"/)
})
