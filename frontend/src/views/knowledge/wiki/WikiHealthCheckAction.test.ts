import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture } from '../../../test-utils/vueFixture.ts'

test('runs the check on demand, prevents duplicate requests, and preserves the full findings count', async t => {
  let resolve = (_value: unknown) => {}
  const pending = new Promise(complete => { resolve = complete })
  const runWikiLint = t.mock.fn((_kbId: string) => pending)
  const { vm } = fixture(t).component(new URL('./WikiHealthCheckAction.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/wiki': { runWikiLint },
  }, { knowledgeBaseId: 'kb-a' })
  assert.equal(runWikiLint.mock.callCount(), 0)
  const request = vm.checkWiki()
  await vm.checkWiki()
  assert.equal(runWikiLint.mock.callCount(), 1)
  assert.equal(runWikiLint.mock.calls[0].arguments[0], 'kb-a')
  assert.equal(vm.visible, true)
  assert.equal(vm.loading, true)
  resolve({
    knowledge_base_id: 'kb-a',
    health_score: 83,
    issues: Array.from({ length: 67 }, (_, index) => ({ page_slug: String(index), description: 'A finding' })),
  })
  await request
  assert.equal(vm.loading, false)
  assert.equal(vm.report.health_score, 83)
  assert.equal(vm.findings.length, 67)
  assert.equal(vm.visibleFindings.length, 50)
})

test('shows a retryable failure without clearing the successful empty report into an error', async t => {
  let fail = true
  const runWikiLint = t.mock.fn(async () => {
    if (fail) throw new Error('unavailable')
    return { knowledge_base_id: 'kb-a', health_score: 100, issues: null }
  })
  const { vm } = fixture(t).component(new URL('./WikiHealthCheckAction.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/wiki': { runWikiLint },
  }, { knowledgeBaseId: 'kb-a' })
  await vm.checkWiki()
  assert.equal(vm.failed, true)
  assert.equal(vm.report, undefined)
  fail = false
  await vm.checkWiki()
  assert.equal(vm.failed, false)
  assert.equal(vm.report.health_score, 100)
  assert.equal(vm.findings.length, 0)
})
