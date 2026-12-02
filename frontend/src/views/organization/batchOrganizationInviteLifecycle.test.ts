import assert from 'node:assert/strict'
import test from 'node:test'
import { fixture } from '../../test-utils/vueFixture.ts'
import * as batchInvite from './batchOrganizationInvite'

test('refreshes parent data for an accepted in-flight invite after closing the batch', async t => {
  let accept: (value: { success: boolean }) => void = () => {}
  const pending = new Promise<{ success: boolean }>(resolve => { accept = resolve })
  const inviteMember = t.mock.fn((_orgId: string, _request: unknown) => pending)
  const refresh = t.mock.fn((_orgId: string) => undefined)
  const { vm, close } = fixture(t).component(new URL('./BatchOrganizationInvite.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '@/api/organization': { inviteMember },
    './batchOrganizationInvite': batchInvite,
  }, {
    orgId: 'org-1',
    role: 'editor',
    roleOptions: [],
    refreshMembers: refresh,
  })
  vm.input = '101, 102'
  const submission = vm.submit()
  assert.deepEqual(JSON.parse(JSON.stringify(inviteMember.mock.calls[0].arguments)), [
    'org-1', { tenant_id: 101, role: 'editor' },
  ])

  close()
  accept({ success: true })
  await submission
  assert.equal(inviteMember.mock.callCount(), 1)
  assert.equal(refresh.mock.callCount(), 1)
  assert.deepEqual(JSON.parse(JSON.stringify(refresh.mock.calls[0].arguments)), ['org-1'])
})
