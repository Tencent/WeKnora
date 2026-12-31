import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

test('remounting the same Wiki HTML hydrates only the current body in the shared KB', async t => {
  const kb = '99324a66-f32d-467d-a868-9bbdcb45054c'
  const roots: string[] = []
  const diagrams: string[] = []
  let finishFirst!: () => void
  const pending = new Promise<void>(resolve => { finishFirst = resolve })
  const { vm } = fixture(t).component(new URL('./WikiMarkdownBody.vue', import.meta.url), {
    '@/utils/security': {
      async hydrateProtectedFileImages(root: HTMLElement, access: { mode: string; kbId: string }) {
        roots.push(root.id)
        assert.deepEqual({ ...access }, { mode: 'knowledgeBase', kbId: kb })
        if (root.id === 'first') await pending
      },
    },
    './wikiMermaid': { renderWikiMermaid: (root: HTMLElement) => diagrams.push(root.id) },
  }, { knowledgeBaseId: kb, html: '<p>重新打开同一页</p>' })

  vm.body = { id: 'first' }
  await flush()
  vm.body = null
  await flush()
  vm.body = { id: 'second' }
  await flush()
  finishFirst()
  await flush()
  assert.deepEqual(roots, ['first', 'second'])
  assert.deepEqual(diagrams, ['second'])
})
