import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture, flush } from '../test-utils/vueFixture.ts'

test('artifact searches ignore an earlier response after the query changes', async t => {
  const f = fixture(t)
  const requests: Array<{ args: any; resolve: (value: any) => void }> = []
  const { vm } = f.component(new URL('./MentionArtifactBrowser.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/artifacts': { listArtifactLibrary: (args: any) => new Promise(resolve => requests.push({ args, resolve })) },
  })
  vm.keyword = 'new'
  await flush(); t.mock.timers.tick(200)
  assert.equal(requests[1]?.args.keyword, 'new')
  requests[1]!.resolve({ data: [{ file_name: 'new.md' }], total: 1 })
  await flush()
  requests[0]!.resolve({ data: [{ file_name: 'old.md' }], total: 1 })
  await flush()
  assert.equal(vm.items[0].file_name, 'new.md')
})

test('artifact browsing loads the next page and keyboard selection emits the selected file', async t => {
  const f = fixture(t)
  const pages: number[] = []
  const selected: any[] = []
  const { vm } = f.component(new URL('./MentionArtifactBrowser.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/artifacts': { listArtifactLibrary: async ({ page }: any) => {
      pages.push(page); return { data: [{ file_name: `${page}.md` }], total: 2 }
    } },
  }, { onSelect: (value: any) => selected.push(value) })
  await flush(); await vm.load(true)
  vm.moveActive(1); vm.confirmActive()
  assert.deepEqual(pages, [1, 2])
  assert.equal(selected[0]?.file_name, '2.md')
})

test('closing an artifact browser discards a late list response', async t => {
  const f = fixture(t)
  let resolve!: (value: any) => void
  const { vm, close } = f.component(new URL('./MentionArtifactBrowser.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/artifacts': { listArtifactLibrary: () => new Promise(r => { resolve = r }) },
  })
  close()
  resolve({ data: [{ file_name: 'previous-scope.md' }], total: 1 })
  await flush()
  assert.equal(vm.items.length, 0)
})
