import assert from 'node:assert/strict'
import { test, type TestContext } from 'node:test'
import { ref } from 'vue'
import type { CredentialVaultChanges, CredentialVaultInput } from '../../api/credentialVault'
import type { CredentialVaultItem } from '../../utils/secureForm'
import { fixture, flush } from '../../test-utils/vueFixture'

type VaultState = {
  items: CredentialVaultItem[]
  dialogVisible: boolean
  saving: boolean
  editing: CredentialVaultItem | null
  form: { title: string; site: string; domains: string; username: string; password: string }
  openCreate: () => void
  openEdit: (item: CredentialVaultItem) => void
  resetForm: () => void
  save: () => Promise<void>
}

const itemA: CredentialVaultItem = {
  id: 'a', title: 'Fixture A', site: 'accounts.a.example.test', domains: ['accounts.a.example.test'], username: 'fixture-a',
}
const itemB: CredentialVaultItem = {
  id: 'b', title: 'Fixture B', site: 'accounts.b.example.test', domains: ['accounts.b.example.test'], username: 'fixture-b',
}
const fixturePasswordA = 'synthetic-password-A'
const fixturePasswordB = 'synthetic-password-B'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

function vaultFixture(t: TestContext, deferredListAt?: number) {
  const f = fixture(t)
  const rows = [itemA, itemB].map(row => ({ ...row, domains: [...row.domains] }))
  const list = deferred<{ data: CredentialVaultItem[]; available: boolean }>()
  const writes: {
    method: string; id: string | undefined; body: Partial<CredentialVaultInput>
    response: ReturnType<typeof deferred<CredentialVaultItem>>
  }[] = []
  const successMessages: string[] = []
  const errorMessages: string[] = []
  let reads = 0
  const write = (method: string, id: string | undefined, body: CredentialVaultInput | CredentialVaultChanges) => {
    const response = deferred<CredentialVaultItem>()
    writes.push({ method, id, body: JSON.parse(JSON.stringify(body)), response })
    return response.promise
  }
  const mounted = f.component(new URL('./CredentialVaultSettings.vue', import.meta.url), {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: ref('en-US') }) },
    'tdesign-vue-next': { MessagePlugin: {
      success: (message: string) => successMessages.push(message),
      error: (message: string) => errorMessages.push(message),
    } },
    '@/api/credentialVault': {
      listCredentialVault: () => {
        reads++
        if (reads === deferredListAt) return list.promise
        return Promise.resolve({ data: rows.map(row => ({ ...row })), available: true })
      },
      createCredentialVaultItem: (body: CredentialVaultInput) => write('POST', undefined, body),
      updateCredentialVaultItem: (id: string, body: CredentialVaultChanges) => write('PATCH', id, body),
      deleteCredentialVaultItem: async () => {},
    },
  })
  const state = mounted.vm as VaultState
  const succeed = async (index: number) => {
    const request = writes[index]
    assert.ok(request, `Expected save request ${index}`)
    const existing = rows.find(row => row.id === request.id)
    // The real API never echoes the supplied password.
    const saved: CredentialVaultItem = {
      id: request.id ?? 'created', title: request.body.title ?? existing?.title ?? '',
      site: request.body.site ?? existing?.site ?? '', domains: request.body.domains ?? existing?.domains ?? [],
      username: request.body.username ?? existing?.username ?? '',
    }
    if (existing) rows.splice(rows.indexOf(existing), 1, saved)
    else rows.push(saved)
    request.response.resolve(saved)
    await flush()
  }
  return {
    state, writes, list, rows, succeed, successMessages, errorMessages,
    close: mounted.close,
    closeEditor: () => { state.dialogVisible = false; state.resetForm() },
    ready: () => flush(),
    reads: () => reads,
    fail: async (index: number) => {
      const request = writes[index]
      assert.ok(request, `Expected save request ${index}`)
      request.response.reject(new Error('synthetic save failure'))
      await flush()
    },
  }
}

test('an ordinary edit keeps the target and password snapshot, then closes and refreshes', async t => {
  const h = vaultFixture(t)
  await h.ready()
  h.state.openEdit(itemA)
  h.state.form.title = 'Updated A'
  h.state.form.password = fixturePasswordA
  const saving = h.state.save()
  assert.equal(h.state.saving, true)
  assert.equal(h.writes[0]?.method, 'PATCH')
  assert.equal(h.writes[0]?.id, 'a')
  assert.equal(h.writes[0]?.body.title, 'Updated A')
  assert.ok(h.writes[0]?.body.password === fixturePasswordA)
  await h.succeed(0); await saving
  assert.equal(h.state.dialogVisible, false)
  assert.equal(h.state.form.password, '')
  assert.equal(h.state.saving, false)
  assert.equal(h.state.items[0]?.title, 'Updated A')
  assert.equal(h.reads(), 2)
  assert.deepEqual(h.successMessages, ['credentialVault.saved'])
})

test('ordinary creation includes the password while editing without one preserves omission', async t => {
  const h = vaultFixture(t)
  await h.ready()
  h.state.openCreate()
  Object.assign(h.state.form, { title: 'Created', site: 'login.example.test', domains: 'login.example.test', password: fixturePasswordA })
  const creating = h.state.save()
  assert.equal(h.writes[0]?.method, 'POST')
  assert.ok(h.writes[0]?.body.password === fixturePasswordA)
  await h.succeed(0); await creating
  h.state.openEdit(itemB)
  const editing = h.state.save()
  assert.equal(h.writes[1]?.id, 'b')
  assert.equal(Object.hasOwn(h.writes[1]!.body, 'password'), false)
  await h.succeed(1); await editing
})

test('repeated confirm events cannot send concurrent saves or release the first save early', async t => {
  const h = vaultFixture(t)
  await h.ready()
  h.state.openEdit(itemA)
  h.state.form.password = fixturePasswordA
  const first = h.state.save()
  const repeated = h.state.save()
  await flush()
  assert.equal(h.writes.length, 1)
  await repeated
  assert.equal(h.state.saving, true)
  await h.succeed(0); await first
  assert.equal(h.state.saving, false)
})

for (const outcome of ['success', 'failure']) {
  for (const target of ['other item', 'same item', 'new item']) {
    test(`a late ${outcome} cannot change the reopened ${target} credential draft`, async t => {
      const h = vaultFixture(t)
      await h.ready()
      h.state.openEdit(itemA)
      h.state.form.password = fixturePasswordA
      const oldSave = h.state.save()
      h.closeEditor()
      if (target === 'new item') {
        h.state.openCreate()
        Object.assign(h.state.form, { site: 'new.example.test', domains: 'new.example.test' })
      } else h.state.openEdit(target === 'same item' ? itemA : itemB)
      h.state.form.title = 'New draft title'
      h.state.form.password = fixturePasswordB
      if (outcome === 'success') await h.succeed(0)
      else await h.fail(0)
      await oldSave
      assert.equal(h.writes[0]?.id, 'a', 'the old request must keep its original target')
      assert.ok(h.writes[0]?.body.password === fixturePasswordA)
      assert.equal(h.state.dialogVisible, true)
      assert.equal(h.state.form.title, 'New draft title')
      assert.ok(h.state.form.password === fixturePasswordB, 'the new draft password must remain untouched')
      assert.equal(h.state.saving, false)
      assert.deepEqual(h.successMessages, [])
      assert.deepEqual(h.errorMessages, [])
      const nextSave = h.state.save()
      assert.equal(h.writes[1]?.method, target === 'new item' ? 'POST' : 'PATCH')
      assert.equal(h.writes[1]?.id, target === 'new item' ? undefined : target === 'same item' ? 'a' : 'b')
      assert.ok(h.writes[1]?.body.password === fixturePasswordB, 'the next save must include the newly typed password')
      await h.succeed(1); await nextSave
      assert.equal(h.state.form.password, '')
      assert.equal(h.successMessages.length, 1)
    })
  }
}

test('switching editing targets without closing still invalidates an older save', async t => {
  const h = vaultFixture(t)
  await h.ready()
  h.state.openEdit(itemA)
  h.state.form.password = fixturePasswordA
  const oldSave = h.state.save()
  h.state.openEdit(itemB)
  h.state.form.password = fixturePasswordB
  await h.succeed(0); await oldSave
  assert.equal(h.state.editing?.id, 'b')
  assert.ok(h.state.form.password === fixturePasswordB)
  assert.equal(h.state.dialogVisible, true)
})

for (const outcome of ['success', 'failure']) {
  test(`a late ${outcome} cannot discard edits typed in the same credential dialog`, async t => {
    const h = vaultFixture(t)
    await h.ready()
    h.state.openEdit(itemA)
    h.state.form.password = fixturePasswordA
    const oldSave = h.state.save()
    h.state.form.title = 'Edited after clicking save'
    h.state.form.password = fixturePasswordB
    if (outcome === 'success') await h.succeed(0)
    else await h.fail(0)
    await oldSave
    assert.equal(h.state.dialogVisible, true)
    assert.equal(h.state.editing?.id, 'a')
    assert.equal(h.state.form.title, 'Edited after clicking save')
    assert.ok(h.state.form.password === fixturePasswordB, 'later input must remain available to save')
    assert.deepEqual(h.successMessages, [])
    assert.deepEqual(h.errorMessages, [])
    const nextSave = h.state.save()
    assert.equal(h.writes[1]?.id, 'a')
    assert.ok(h.writes[1]?.body.password === fixturePasswordB)
    await h.succeed(1); await nextSave
  })
}

test('a new draft survives the previous save waiting for its list refresh', async t => {
  const h = vaultFixture(t, 2)
  await h.ready()
  h.state.openEdit(itemA)
  h.state.form.password = fixturePasswordA
  const oldSave = h.state.save()
  await h.succeed(0)
  assert.equal(h.reads(), 2)
  assert.equal(h.state.saving, true)
  h.state.openCreate()
  Object.assign(h.state.form, { title: 'New draft', site: 'new.example.test', password: fixturePasswordB })
  h.list.resolve({ data: h.rows, available: true })
  await oldSave
  assert.equal(h.state.dialogVisible, true)
  assert.equal(h.state.form.title, 'New draft')
  assert.ok(h.state.form.password === fixturePasswordB)
  assert.equal(h.state.saving, false)
})

test('an owned failed save retains metadata but clears its own write-only password for retry', async t => {
  const h = vaultFixture(t)
  await h.ready()
  h.state.openEdit(itemA)
  h.state.form.title = 'Retry title'
  h.state.form.password = fixturePasswordA
  const first = h.state.save()
  await h.fail(0); await first
  assert.equal(h.state.dialogVisible, true)
  assert.equal(h.state.editing?.id, 'a')
  assert.equal(h.state.form.title, 'Retry title')
  assert.equal(h.state.form.password, '')
  assert.equal(h.state.saving, false)
  assert.equal(h.errorMessages.length, 1)
  h.state.form.password = fixturePasswordB
  const retry = h.state.save()
  assert.ok(h.writes[1]?.body.password === fixturePasswordB)
  await h.succeed(1); await retry
})

for (const outcome of ['success', 'failure']) {
  test(`unmount clears a pending draft and suppresses late save ${outcome} and refresh`, async t => {
    const h = vaultFixture(t)
    await h.ready()
    h.state.openEdit(itemA)
    h.state.form.password = fixturePasswordA
    const saving = h.state.save()
    h.close()
    assert.equal(h.state.form.password, '')
    if (outcome === 'success') await h.succeed(0)
    else await h.fail(0)
    await saving
    assert.equal(h.reads(), 1)
    assert.deepEqual(h.successMessages, [])
    assert.deepEqual(h.errorMessages, [])
  })
}

test('a list response after unmount does not repopulate the abandoned view', async t => {
  const h = vaultFixture(t, 1)
  h.close()
  h.list.resolve({ data: h.rows, available: true })
  await flush()
  assert.equal(h.state.items.length, 0)
  assert.deepEqual(h.successMessages, [])
})

test('a confirm from a closed editor cannot start a blank creation', async t => {
  const h = vaultFixture(t)
  await h.ready()
  h.state.openCreate()
  h.state.form.password = fixturePasswordA
  h.closeEditor()
  const lateConfirm = h.state.save()
  await flush()
  assert.deepEqual(h.writes, [])
  await lateConfirm
})
