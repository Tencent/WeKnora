import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { NodeTypes, type ElementNode, type TemplateChildNode } from '@vue/compiler-dom'
import { compileScript, parse } from '@vue/compiler-sfc'
import type { SandboxConfigRecord, SandboxConflict, SandboxInventory, UserSandbox } from '@/api/system'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

const componentFile = new URL('./SandboxSettings.vue', import.meta.url)

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((onResolve, onReject) => {
    resolve = onResolve
    reject = onReject
  })
  return { promise, resolve, reject }
}

function requests<Args extends unknown[], Result>() {
  const calls: Array<{ args: Args } & ReturnType<typeof deferred<Result>>> = []
  return {
    calls,
    send(...args: Args) {
      const request = deferred<Result>()
      calls.push({ args, ...request })
      return request.promise
    },
  }
}

function config(id: string, allocationMode: 'session' | 'user' = 'user'): SandboxConfigRecord {
  return {
    id, name: `Config ${id}`, sandbox_type: 'cube', config: { allocation_mode: allocationMode },
    created_at: '', updated_at: '',
  }
}

function sandbox(digest: string): UserSandbox {
  return { digest, owner_tenant_id: 1, live_sessions: 0 }
}

function inventoryPage(...sessionIds: string[]): { data: SandboxInventory } {
  return { data: { sandbox_count: sessionIds.length, session_ids: sessionIds } }
}

function refusal(code: SandboxConflict['code'], inventory?: SandboxInventory) {
  return { status: 409, message: `cannot delete: ${code}`, conflict: { code, inventory } }
}

function mountSettings(t: TestContext, ensureLoaded = Promise.resolve()) {
  const lists = requests<[], { data: SandboxConfigRecord[]; workspace_scripts_disabled?: boolean }>()
  const policies = requests<[disabled: boolean], { workspace_scripts_disabled: boolean }>()
  const inventories = requests<[configId: string], { data: SandboxInventory }>()
  const userLists = requests<[configId: string], { data: UserSandbox[] }>()
  const titles = requests<[sessionId: string], { data: { title: string } }>()
  const releases = requests<[configId: string, digest: string], void>()
  const deletes = requests<[configId: string, force: boolean], void>()
  const toast: Array<[kind: 'success' | 'warning' | 'error', message: string]> = []
  const routes: string[] = []
  type ConfirmOptions = { body: string; onConfirm: () => Promise<void> | void }
  const dialogs: Array<ConfirmOptions & { hide: () => void; destroy: () => void }> = []
  const dialogCalls: string[] = []

  const { vm, close } = fixture(t).component(componentFile, {
    'vue-i18n': {
      useI18n: () => ({
        t: (key: string, values?: Record<string, string>) =>
          values ? `${key} ${Object.values(values).join(' ')}` : key,
      }),
    },
    'vue-router': { useRouter: () => ({ push: (path: string) => routes.push(path) }) },
    'tdesign-vue-next': {
      MessagePlugin: {
        success: (message: string) => toast.push(['success', message]),
        warning: (message: string) => toast.push(['warning', message]),
        error: (message: string) => toast.push(['error', message]),
      },
    },
    '@/api/chat/index': { getSession: titles.send },
    '@/api/system': {
      listSandboxConfigs: lists.send,
      setSandboxWorkspacePolicy: policies.send,
      getSandboxConfigInventory: inventories.send,
      listUserSandboxes: userLists.send,
      releaseUserSandbox: releases.send,
      deleteSandboxConfig: deletes.send,
      NAMED_SANDBOX_BACKEND_TYPES: ['cube', 'e2b', 'docker'],
      parseSandboxConflict: (error: { conflict?: SandboxConflict }) => error.conflict ?? null,
    },
    '@/components/settings/useConfirmDelete': {
      useConfirmDelete: () => (options: ConfirmOptions) => {
        const index = dialogs.length
        const dialog = {
          ...options,
          hide: () => { dialogCalls.push(`hide:${index}`) },
          destroy: () => { dialogCalls.push(`destroy:${index}`) },
        }
        dialogs.push(dialog)
        return dialog
      },
    },
    '@/stores/deploymentCapabilities': {
      useDeploymentCapabilitiesStore: () => ({ ensureLoaded: () => ensureLoaded, isSupported: () => true }),
    },
    '@/utils': {},
    '@/utils/docsUrl': { docsUrl: () => '' },
    '@/utils/resourceListSearch': {},
  })

  return {
    vm, close, toast, routes, dialogs, dialogCalls,
    lists: lists.calls, policies: policies.calls, inventories: inventories.calls,
    userLists: userLists.calls, titles: titles.calls, releases: releases.calls, deletes: deletes.calls,
  }
}

async function readySettings(t: TestContext) {
  const settings = mountSettings(t)
  await flush()
  settings.lists[0].resolve({ data: [config('initial')], workspace_scripts_disabled: false })
  await flush()
  return settings
}

type SettingsFixture = Awaited<ReturnType<typeof readySettings>>

async function showInventory(settings: SettingsFixture, record: SandboxConfigRecord) {
  const opening = settings.vm.openInventory(record)
  settings.inventories.at(-1)!.resolve(inventoryPage())
  await flush()
  if (record.config.allocation_mode === 'user') settings.userLists.at(-1)!.resolve({ data: [] })
  await opening
}

function recordIds(vm: SettingsFixture['vm']) {
  return Array.from(vm.records as SandboxConfigRecord[], record => record.id)
}

function digests(vm: SettingsFixture['vm']) {
  return Array.from(vm.userSandboxes as UserSandbox[], row => row.digest)
}

function templateElements(children: TemplateChildNode[]): ElementNode[] {
  return children.flatMap(node => node.type === NodeTypes.ELEMENT ? [node, ...templateElements(node.children)] : [])
}

function templateBinding(element: ElementNode, directive: string, argument: string): string | undefined {
  for (const prop of element.props) {
    if (prop.type === NodeTypes.DIRECTIVE && prop.name === directive &&
        prop.arg?.type === NodeTypes.SIMPLE_EXPRESSION && prop.arg.isStatic && prop.arg.content === argument) {
      return prop.exp?.loc.source
    }
  }
}

test('the template binds policy and force-delete controls to their reactive state', () => {
  const { descriptor, errors } = parse(readFileSync(componentFile, 'utf8'), { filename: componentFile.pathname })
  assert.deepEqual(errors, [])
  assert.ok(descriptor.template?.ast)
  const elements = templateElements(descriptor.template.ast.children)
  const policySwitches = elements.filter(node => node.tag === 't-switch')
  assert.equal(policySwitches.length, 2)
  for (const node of policySwitches) {
    assert.equal(templateBinding(node, 'bind', 'disabled'), 'policySaving')
    assert.equal(templateBinding(node, 'bind', 'loading'), 'policySaving')
  }

  const forceConfirm = elements.find(node =>
    node.tag === 't-popconfirm' && templateBinding(node, 'on', 'confirm') === 'forceRemove(inventoryRecord)')
  assert.ok(forceConfirm)
  assert.equal(templateBinding(forceConfirm, 'bind', 'key'), 'drawerGen')
  assert.equal(compileScript(descriptor, { id: 'sandbox-settings-bindings' }).bindings?.drawerGen, 'setup-ref')

  const forceButton = templateElements(forceConfirm.children).find(node => node.tag === 't-button')
  assert.ok(forceButton)
  assert.equal(templateBinding(forceButton, 'bind', 'loading'), 'deletingIds.has(inventoryRecord.id)')
  assert.equal(templateBinding(forceButton, 'bind', 'disabled'), 'deletingIds.has(inventoryRecord.id)')

  const releaseButton = elements.find(node =>
    node.tag === 't-button' && templateBinding(node, 'on', 'click') === 'askRelease(row)')
  assert.ok(releaseButton)
  assert.equal(templateBinding(releaseButton, 'bind', 'loading'), 'isReleasingUserSandbox(row)')
  assert.equal(templateBinding(releaseButton, 'bind', 'disabled'), 'isReleasingUserSandbox(row)')
})

test('list requests only use the last response and its loading state', async t => {
  const { vm, lists, toast } = await readySettings(t)
  const lateSuccess = vm.load()
  const lateFailure = vm.load()
  const current = vm.load()

  lists[2].reject(new Error('stale list failure'))
  await lateFailure
  assert.equal(vm.loading, true)
  assert.deepEqual(recordIds(vm), ['initial'])
  assert.deepEqual(toast, [])

  lists[3].resolve({ data: [config('current')], workspace_scripts_disabled: true })
  await current
  assert.equal(vm.loading, false)
  assert.equal(vm.workspaceScriptsDisabled, true)
  lists[1].resolve({ data: [config('stale')], workspace_scripts_disabled: false })
  await lateSuccess
  assert.deepEqual(recordIds(vm), ['current'])
  assert.equal(vm.workspaceScriptsDisabled, true)
  assert.deepEqual(toast, [])
})

test('a list failure after unmount leaves the previously rendered state alone', async t => {
  const { vm, close, lists, toast } = await readySettings(t)
  const loading = vm.load()
  close()
  lists[1].reject(new Error('late list failure'))
  await loading
  assert.deepEqual(recordIds(vm), ['initial'])
  assert.equal(vm.loading, true)
  assert.deepEqual(toast, [])
})

test('a list response from before or during a policy save cannot roll back the switch', async t => {
  const { vm, lists, policies, toast } = await readySettings(t)
  const beforeSave = vm.load()
  const disable = vm.setScriptsDisabled(true)
  await vm.setScriptsDisabled(false)
  assert.equal(vm.policySaving, true)
  assert.deepEqual(policies.map(request => request.args), [[true]])

  policies[0].resolve({ workspace_scripts_disabled: true })
  await disable
  lists[1].resolve({ data: [config('before-save')], workspace_scripts_disabled: false })
  await beforeSave
  assert.equal(vm.workspaceScriptsDisabled, true)
  assert.deepEqual(recordIds(vm), ['before-save'])
  assert.equal(vm.policySaving, false)

  const enable = vm.setScriptsDisabled(false)
  const duringSave = vm.load()
  policies[1].resolve({ workspace_scripts_disabled: false })
  await enable
  lists[2].resolve({ data: [config('during-save')], workspace_scripts_disabled: true })
  await duringSave
  assert.equal(vm.workspaceScriptsDisabled, false)
  assert.deepEqual(recordIds(vm), ['during-save'])
  assert.deepEqual(toast, [
    ['success', 'settings.sandbox.scriptsDisabled'], ['success', 'settings.sandbox.scriptsEnabled'],
  ])
})

for (const timing of ['before', 'during'] as const) {
  test(`a list started ${timing} a failed policy save can apply the server policy`, async t => {
    const { vm, lists, policies, toast } = await readySettings(t)
    const beforeSave = timing === 'before' ? vm.load() : null
    const saving = vm.setScriptsDisabled(true)
    const loading = beforeSave ?? vm.load()
    assert.equal(vm.policySaving, true)

    policies[0].reject(new Error('policy save failed'))
    await saving
    assert.equal(vm.policySaving, false)
    assert.equal(vm.workspaceScriptsDisabled, false)

    lists[1].resolve({ data: [config('server-policy')], workspace_scripts_disabled: true })
    await loading
    assert.deepEqual(recordIds(vm), ['server-policy'])
    assert.equal(vm.workspaceScriptsDisabled, true)
    assert.deepEqual(toast, [['error', 'policy save failed']])
  })
}

test('policy failures report the mutation while mounted and after unmount', async t => {
  const { vm, close, policies, toast } = await readySettings(t)
  const first = vm.setScriptsDisabled(true)
  policies[0].reject(new Error('save failed'))
  await first
  assert.equal(vm.policySaving, false)
  assert.equal(vm.workspaceScriptsDisabled, false)

  const late = vm.setScriptsDisabled(true)
  close()
  const savingOnClose = vm.policySaving
  policies[1].reject(new Error('late save failed'))
  await late
  assert.equal(vm.policySaving, savingOnClose)
  assert.equal(vm.workspaceScriptsDisabled, false)
  assert.deepEqual(toast, [['error', 'save failed'], ['error', 'late save failed']])
})

test('a successful policy save reports completion after unmount without updating the policy', async t => {
  const { vm, close, policies, toast } = await readySettings(t)
  const saving = vm.setScriptsDisabled(true)
  close()
  policies[0].resolve({ workspace_scripts_disabled: true })
  await saving
  assert.equal(vm.workspaceScriptsDisabled, false)
  assert.deepEqual(toast, [['success', 'settings.sandbox.scriptsDisabled']])
})

test('a failed inventory for A cannot close B or clear its loading state', async t => {
  const { vm, inventories, userLists, toast } = await readySettings(t)
  const openA = vm.openInventory(config('A'))
  const openB = vm.openInventory(config('B', 'session'))
  inventories[0].reject(new Error('A failed'))
  await openA
  assert.equal(vm.showInventory, true)
  assert.equal(vm.inventoryRecord.id, 'B')
  assert.equal(vm.inventoryLoading, true)
  assert.deepEqual(toast, [])

  inventories[1].resolve(inventoryPage())
  await openB
  assert.equal(vm.inventoryLoading, false)
  assert.equal(userLists.length, 0)
})

test('closing and reopening the same config discards the previous drawer’s children', async t => {
  const { vm, inventories, userLists, titles, toast } = await readySettings(t)
  const record = config('A')
  const first = vm.openInventory(record)
  inventories[0].resolve(inventoryPage('session'))
  await flush()
  assert.equal(vm.userSandboxesLoading, true)

  vm.showInventory = false
  const second = vm.openInventory(record)
  inventories[1].resolve(inventoryPage('session'))
  await flush()
  assert.deepEqual(titles.map(request => request.args), [['session'], ['session']])
  assert.deepEqual(userLists.map(request => request.args), [['A'], ['A']])

  titles[0].resolve({ data: { title: 'Old title' } })
  userLists[0].resolve({ data: [sandbox('old')] })
  await first
  assert.equal(vm.sessionTitles.session, undefined)
  assert.deepEqual(digests(vm), [])
  assert.equal(vm.inventoryLoading, true)
  assert.equal(vm.userSandboxesLoading, true)

  titles[1].resolve({ data: { title: 'New title' } })
  userLists[1].resolve({ data: [sandbox('new')] })
  await second
  assert.equal(vm.sessionTitles.session, 'New title')
  assert.deepEqual(digests(vm), ['new'])
  assert.equal(vm.inventoryLoading, false)
  assert.equal(vm.userSandboxesLoading, false)
  assert.deepEqual(toast, [])
})

test('a refusal replaces the previous inventory and immediately resets titles and table loading', async t => {
  const { vm, inventories, userLists, titles, toast } = await readySettings(t)
  const old = vm.openInventory(config('A'))
  inventories[0].resolve(inventoryPage('old-session'))
  await flush()
  titles[0].resolve({ data: { title: 'Old title' } })
  await flush()
  assert.equal(vm.sessionTitles['old-session'], 'Old title')
  assert.equal(vm.userSandboxesLoading, true)

  vm.showRefusal(config('B', 'session'), 'blocked', inventoryPage('new-session').data)
  assert.equal(vm.inventoryRecord.id, 'B')
  assert.equal(vm.inventoryNotice, 'blocked')
  assert.equal(vm.inventoryLoading, false)
  assert.equal(vm.userSandboxesLoading, false)
  assert.deepEqual(Object.keys(vm.sessionTitles), [])
  assert.deepEqual(digests(vm), [])
  assert.equal(userLists.length, 1)

  userLists[0].reject(new Error('old table failed'))
  titles[1].resolve({ data: { title: 'Refusal title' } })
  await old
  await flush()
  assert.equal(vm.sessionTitles['new-session'], 'Refusal title')
  assert.equal(vm.showInventory, true)
  assert.deepEqual(toast, [])
})

test('a pending inventory failure cannot dismiss a newer refusal drawer', async t => {
  const { vm, inventories, userLists, toast } = await readySettings(t)
  const old = vm.openInventory(config('A'))
  vm.showRefusal(config('B'), 'unverifiable')
  inventories[0].reject(new Error('old inventory failed'))
  await old
  assert.equal(vm.showInventory, true)
  assert.equal(vm.inventoryRecord.id, 'B')
  assert.equal(vm.inventoryNotice, 'unverifiable')
  assert.equal(vm.inventory.unverifiable, true)
  assert.equal(vm.userSandboxesLoading, true)
  assert.deepEqual(userLists.map(request => request.args), [['B']])
  userLists[0].resolve({ data: [sandbox('B')] })
  await flush()
  assert.deepEqual(digests(vm), ['B'])
  assert.deepEqual(toast, [])
})

test('release confirmation stays with the config and digest that opened it', async t => {
  const settings = await readySettings(t)
  const { vm, releases } = settings
  await showInventory(settings, config('A'))
  vm.askRelease(sandbox('digest-A'))
  const openingB = showInventory(settings, config('B'))
  assert.equal(vm.releaseDialogVisible, false)
  assert.equal(vm.releaseTarget, null)
  await vm.confirmRelease()
  await openingB
  assert.equal(releases.length, 0)
})

test('a single release refreshes inventory, titles, and the table for the original config', async t => {
  const settings = await readySettings(t)
  const { vm, inventories, userLists, titles, releases, toast } = settings
  await showInventory(settings, config('A'))
  vm.askRelease(sandbox('digest-A'))
  const releasing = vm.confirmRelease()
  await vm.confirmRelease()
  assert.deepEqual(releases.map(request => request.args), [['A', 'digest-A']])
  assert.equal(vm.releasing, true)

  releases[0].resolve(undefined)
  await flush()
  assert.equal(vm.releaseDialogVisible, false)
  assert.deepEqual(toast.map(([kind]) => kind), ['success'])
  assert.deepEqual(inventories.map(request => request.args), [['A'], ['A']])
  assert.deepEqual(userLists.map(request => request.args), [['A'], ['A']])

  userLists[1].resolve({ data: [sandbox('remaining')] })
  inventories[1].resolve(inventoryPage('remaining-session'))
  await flush()
  assert.deepEqual(titles.map(request => request.args), [['remaining-session']])
  titles[0].resolve({ data: { title: 'Remaining session' } })
  await releasing
  await flush()
  assert.deepEqual([...vm.inventory.session_ids], ['remaining-session'])
  assert.equal(vm.sessionTitles['remaining-session'], 'Remaining session')
  assert.deepEqual(digests(vm), ['remaining'])
  assert.equal(vm.releasing, false)
  assert.equal(vm.userSandboxesLoading, false)
})

test('a release refresh error does not stop the table refresh or mask the release success', async t => {
  const settings = await readySettings(t)
  const { vm, inventories, userLists, releases, toast } = settings
  await showInventory(settings, config('A'))
  vm.askRelease(sandbox('digest-A'))
  const releasing = vm.confirmRelease()
  releases[0].resolve(undefined)
  await flush()

  inventories[1].reject(new Error('inventory refresh failed'))
  userLists[1].resolve({ data: [sandbox('remaining')] })
  await releasing
  await flush()
  assert.deepEqual(digests(vm), ['remaining'])
  assert.deepEqual(toast.map(([kind]) => kind), ['success', 'error'])
  assert.equal(toast[1][1], 'inventory refresh failed')
})

test('a release refresh supersedes the initial inventory load in the same drawer', async t => {
  const { vm, inventories, userLists, titles, releases, toast } = await readySettings(t)
  const opening = vm.openInventory(config('A'))
  inventories[0].resolve(inventoryPage('session'))
  await flush()
  assert.equal(vm.inventoryLoading, true)
  assert.equal(vm.userSandboxesLoading, true)

  vm.askRelease(sandbox('digest-A'))
  const release = vm.confirmRelease()
  releases[0].resolve(undefined)
  await flush()
  inventories[1].resolve(inventoryPage('session'))
  await flush()
  titles[1].resolve({ data: { title: 'Refreshed title' } })
  userLists[1].resolve({ data: [sandbox('refreshed')] })
  await release
  await flush()
  assert.equal(vm.inventoryLoading, false)
  assert.equal(vm.userSandboxesLoading, false)
  assert.equal(vm.sessionTitles.session, 'Refreshed title')

  titles[0].resolve({ data: { title: 'Stale title' } })
  userLists[0].resolve({ data: [sandbox('stale')] })
  await opening
  assert.equal(vm.sessionTitles.session, 'Refreshed title')
  assert.deepEqual(digests(vm), ['refreshed'])
  assert.deepEqual(toast.map(([kind]) => kind), ['success'])
})

test('an older release cannot close or unlock a newer confirmation in the same drawer', async t => {
  const settings = await readySettings(t)
  const { vm, inventories, userLists, releases } = settings
  await showInventory(settings, config('A'))
  const firstRow = sandbox('first')
  vm.askRelease(firstRow)
  const first = vm.confirmRelease()

  vm.releaseDialogVisible = false
  await flush()
  vm.askRelease(firstRow)
  await vm.confirmRelease()
  assert.equal(releases.length, 1, 'the config/digest lock survives closing the dialog')

  vm.askRelease(sandbox('second'))
  const second = vm.confirmRelease()
  assert.deepEqual(releases.map(request => request.args), [['A', 'first'], ['A', 'second']])
  releases[0].resolve(undefined)
  await flush()
  inventories[1].resolve(inventoryPage())
  userLists[1].resolve({ data: [] })
  await first
  assert.equal(vm.releaseDialogVisible, true)
  assert.equal(vm.releaseTarget.digest, 'second')
  assert.equal(vm.releasing, true)

  releases[1].reject(new Error('second release failed'))
  await second
  assert.equal(vm.releasing, false)
  assert.equal(vm.releaseDialogVisible, true)
})

test('release refresh settlements cannot overwrite a newer drawer or clear its table loading', async t => {
  const settings = await readySettings(t)
  const { vm, inventories, userLists, titles, releases, toast } = settings
  await showInventory(settings, config('A'))
  vm.askRelease(sandbox('digest-A'))
  const release = vm.confirmRelease()
  releases[0].resolve(undefined)
  await flush()
  inventories[1].resolve(inventoryPage('old-title'))
  await flush()

  const openB = vm.openInventory(config('B'))
  inventories[2].resolve(inventoryPage('new-title'))
  await flush()
  titles[0].resolve({ data: { title: 'Stale title' } })
  userLists[1].reject(new Error('stale table failure'))
  await release
  await flush()
  assert.equal(vm.inventoryRecord.id, 'B')
  assert.deepEqual([...vm.inventory.session_ids], ['new-title'])
  assert.deepEqual(Object.keys(vm.sessionTitles), [])
  assert.equal(vm.userSandboxesLoading, true)
  assert.deepEqual(toast.map(([kind]) => kind), ['success'])

  titles[1].resolve({ data: { title: 'New title' } })
  userLists[2].resolve({ data: [sandbox('B')] })
  await openB
  assert.equal(vm.sessionTitles['new-title'], 'New title')
  assert.deepEqual(digests(vm), ['B'])
})

test('unmount silences both in-flight release refreshes and prevents another title request', async t => {
  const settings = await readySettings(t)
  const { vm, close, inventories, userLists, titles, releases, toast } = settings
  await showInventory(settings, config('A'))
  vm.askRelease(sandbox('digest-A'))
  const release = vm.confirmRelease()
  releases[0].resolve(undefined)
  await flush()
  assert.equal(inventories.length, 2)
  assert.equal(userLists.length, 2)

  close()
  inventories[1].resolve(inventoryPage('late-session'))
  userLists[1].reject(new Error('late table failure'))
  await release
  assert.deepEqual([...vm.inventory.session_ids], [])
  assert.equal(vm.userSandboxesLoading, false)
  assert.equal(titles.length, 0)
  assert.deepEqual(toast.map(([kind]) => kind), ['success'])
})

for (const leave of ['switch', 'unmount'] as const) {
  for (const outcome of ['success', 'busy', 'error'] as const) {
    test(`a submitted release reports ${outcome} after ${leave} without touching the drawer`, async t => {
      const settings = await readySettings(t)
      const { vm, close, inventories, userLists, releases, toast } = settings
      await showInventory(settings, config('A'))
      vm.askRelease(sandbox('digest-A'))
      const releasing = vm.confirmRelease()
      assert.deepEqual(releases.map(request => request.args), [['A', 'digest-A']])

      if (leave === 'switch') await showInventory(settings, config('B', 'session'))
      else close()
      const inventoryCalls = inventories.length
      const userListCalls = userLists.length

      if (outcome === 'success') releases[0].resolve(undefined)
      else if (outcome === 'busy') releases[0].reject({ status: 409, message: 'busy' })
      else releases[0].reject(new Error('release failed'))
      await releasing
      await flush()

      assert.equal(inventories.length, inventoryCalls)
      assert.equal(userLists.length, userListCalls)
      assert.equal(vm.releaseDialogVisible, false)
      assert.equal(vm.releasing, false)
      if (leave === 'switch') {
        assert.equal(vm.showInventory, true)
        assert.equal(vm.inventoryRecord.id, 'B')
      }
      if (outcome === 'busy') assert.deepEqual(toast, [['warning', 'settings.sandbox.userSandboxBusy']])
      else if (outcome === 'error') assert.deepEqual(toast, [['error', 'release failed']])
      else assert.deepEqual(toast.map(([kind]) => kind), ['success'])
    })
  }
}

test('only the latest delete preflight can open a dialog and every click probes again', async t => {
  const { vm, inventories, dialogs, dialogCalls, deletes, toast } = await readySettings(t)
  const a = config('A')
  const b = config('B')
  const slow = vm.confirmRemove(a)
  const fast = vm.confirmRemove(b)
  inventories[1].resolve({ data: { sandbox_count: 0, agent_names: [] } })
  await fast
  inventories[0].resolve({ data: { sandbox_count: 0, agent_names: ['stale agent'] } })
  await slow
  assert.equal(dialogs.length, 1)
  assert.match(dialogs[0].body, /Config B/)
  assert.doesNotMatch(dialogs[0].body, /stale agent/)

  const withAgents = vm.confirmRemove(b)
  assert.ok(dialogCalls.includes('hide:0'))
  await dialogs[0].onConfirm()
  assert.equal(deletes.length, 0)
  assert.deepEqual(inventories.map(request => request.args), [['A'], ['B'], ['B']])
  inventories[2].resolve({ data: { sandbox_count: 0, agent_names: ['fresh agent'] } })
  await withAgents
  assert.match(dialogs[1].body, /fresh agent/)

  const unreachable = vm.confirmRemove(b)
  assert.ok(dialogCalls.includes('hide:1'))
  assert.deepEqual(inventories[3].args, ['B'])
  inventories[3].reject(new Error('probe failed'))
  await unreachable
  assert.equal(dialogs.length, 3)
  assert.doesNotMatch(dialogs[2].body, /fresh agent/)
  const deleting = dialogs[2].onConfirm()
  assert.deepEqual(deletes.map(request => request.args), [['B', false]])
  deletes[0].reject(new Error('delete failed'))
  await deleting
  assert.deepEqual(toast, [['error', 'delete failed']])
})

test('unmount hides and destroys the active delete confirmation', async t => {
  const { vm, close, inventories, dialogs, dialogCalls } = await readySettings(t)
  const checking = vm.confirmRemove(config('A'))
  inventories[0].resolve(inventoryPage())
  await checking
  assert.equal(dialogs.length, 1)
  close()
  assert.deepEqual(dialogCalls, ['hide:0', 'destroy:0'])
})

test('a throwing delete dialog still gets both cleanup calls and is discarded', async t => {
  const { vm, close, inventories, dialogs } = await readySettings(t)
  const first = vm.confirmRemove(config('A'))
  inventories[0].resolve(inventoryPage())
  await first
  const cleanup: string[] = []
  dialogs[0].hide = () => {
    cleanup.push('hide')
    throw new Error('hide failed')
  }
  dialogs[0].destroy = () => {
    cleanup.push('destroy')
    throw new Error('destroy failed')
  }

  const next = vm.confirmRemove(config('B'))
  close()
  inventories[1].resolve(inventoryPage())
  await next
  assert.deepEqual(cleanup, ['hide', 'destroy'])
  assert.equal(dialogs.length, 1)
})

test('a delete preflight resolved after unmount does not open a dialog', async t => {
  const { vm, close, inventories, dialogs, toast } = await readySettings(t)
  const checking = vm.confirmRemove(config('A'))
  close()
  inventories[0].resolve(inventoryPage())
  await checking
  assert.deepEqual(dialogs, [])
  assert.deepEqual(toast, [])
})

test('ordinary and forced deletion use one per-config lock and only close the matching drawer', async t => {
  const { vm, inventories, lists, deletes, toast } = await readySettings(t)
  const record = config('A', 'session')
  vm.showRefusal(record, 'unverifiable')

  const ordinary = vm.removeRecord(record)
  assert.equal(vm.deletingIds.has('A'), true)
  await vm.forceRemove(record)
  await vm.confirmRemove(record)
  assert.equal(inventories.length, 0)
  assert.deepEqual(deletes.map(request => request.args), [['A', false]])
  deletes[0].reject(refusal('sandbox_inventory_unverifiable'))
  await ordinary
  assert.equal(vm.deletingIds.has('A'), false)
  assert.equal(vm.inventoryNotice, 'unverifiable')

  const forced = vm.forceRemove(record)
  assert.equal(vm.deletingIds.has('A'), true)
  await vm.removeRecord(record)
  assert.deepEqual(deletes.map(request => request.args), [['A', false], ['A', true]])
  deletes[1].resolve(undefined)
  await flush()
  assert.equal(vm.showInventory, false)
  lists[1].reject(new Error('list refresh failed'))
  await forced
  assert.equal(vm.deletingIds.has('A'), false)
  assert.deepEqual(toast, [['success', 'settings.sandbox.deleted'], ['error', 'list refresh failed']])
})

test('a delete success leaves another config drawer open and stale force callbacks submit nothing', async t => {
  const settings = await readySettings(t)
  const { vm, lists, deletes, toast } = settings
  const a = config('A', 'session')
  const b = config('B', 'session')
  vm.showRefusal(a, 'unverifiable')
  const deleting = vm.removeRecord(a)
  await showInventory(settings, b)
  await vm.forceRemove(a)
  await vm.forceRemove(b)
  assert.deepEqual(deletes.map(request => request.args), [['A', false]])

  deletes[0].resolve(undefined)
  await flush()
  assert.equal(vm.showInventory, true)
  assert.equal(vm.inventoryRecord.id, 'B')
  lists[1].resolve({ data: [b] })
  await deleting
  assert.equal(vm.showInventory, true)
  assert.deepEqual(recordIds(vm), ['B'])
  assert.deepEqual(toast, [['success', 'settings.sandbox.deleted']])
})

test('a delete completed after unmount reports success without refreshing the list', async t => {
  const { vm, close, lists, deletes, toast } = await readySettings(t)
  const deleting = vm.removeRecord(config('A'))
  close()
  const listCount = lists.length
  deletes[0].resolve(undefined)
  await flush()
  assert.equal(lists.length, listCount)
  await deleting
  assert.deepEqual(recordIds(vm), ['initial'])
  assert.deepEqual(toast, [['success', 'settings.sandbox.deleted']])
})

test('a non-conflict delete failure after unmount reports one error without changing local data', async t => {
  const { vm, close, lists, inventories, titles, userLists, deletes, toast } = await readySettings(t)
  const deleting = vm.removeRecord(config('A'))
  close()
  deletes[0].reject({ status: 500, message: 'delete failed' })
  await deleting

  assert.deepEqual(toast, [['error', 'delete failed']])
  assert.equal(vm.showInventory, false)
  assert.equal(vm.inventoryRecord, null)
  assert.equal(vm.inventory, null)
  assert.equal(vm.inventoryNotice, '')
  assert.deepEqual(recordIds(vm), ['initial'])
  assert.equal(vm.workspaceScriptsDisabled, false)
  assert.equal(lists.length, 1)
  assert.equal(inventories.length, 0)
  assert.equal(titles.length, 0)
  assert.equal(userLists.length, 0)
})

for (const code of ['sandboxes_still_live', 'sandbox_inventory_unverifiable'] as const) {
  test(`a late delete refusal (${code}) emits one error after unmount`, async t => {
    const { vm, close, lists, inventories, titles, userLists, deletes, toast } = await readySettings(t)
    const deleting = vm.removeRecord(config('A'))
    close()
    const error = refusal(code, inventoryPage('live-session').data)
    deletes[0].reject(error)
    await deleting
    await flush()
    assert.equal(vm.showInventory, false)
    assert.equal(vm.inventoryRecord, null)
    assert.equal(vm.deletingIds.has('A'), false)
    assert.equal(inventories.length, 0)
    assert.equal(userLists.length, 0)
    assert.equal(titles.length, 0)
    assert.equal(lists.length, 1)
    assert.deepEqual(toast, [['error', error.message]])
  })
}

test('unmount while deployment capabilities are loading prevents the initial list request', async t => {
  const capabilities = deferred<void>()
  const { close, lists, toast } = mountSettings(t, capabilities.promise)
  close()
  capabilities.resolve(undefined)
  await flush()
  assert.deepEqual(lists, [])
  assert.deepEqual(toast, [])
})

test('opening a chat closes the drawer and silences late title and table settlements', async t => {
  const { vm, routes, inventories, titles, userLists, toast } = await readySettings(t)
  const pending = vm.openInventory(config('A'))
  inventories[0].resolve(inventoryPage('some/session'))
  await flush()
  assert.deepEqual(titles[0].args, ['some/session'])
  assert.equal(vm.userSandboxesLoading, true)

  vm.openSession('some/session')
  assert.equal(vm.showInventory, false)
  assert.deepEqual(routes, ['/platform/chat/some%2Fsession'])
  assert.equal(vm.inventoryLoading, false)
  assert.equal(vm.userSandboxesLoading, false)

  titles[0].resolve({ data: { title: 'Late title' } })
  userLists[0].reject(new Error('late table failure'))
  await pending
  assert.deepEqual(Object.keys(vm.sessionTitles), [])
  assert.deepEqual(digests(vm), [])
  assert.deepEqual(toast, [])
})

test('a releasing user sandbox cannot reopen a stale release dialog until the request settles', async t => {
  const settings = await readySettings(t)
  const { vm, inventories, userLists, releases } = settings
  await showInventory(settings, config('A'))
  const row = sandbox('digest-A')

  assert.equal(vm.isReleasingUserSandbox(row), false)
  vm.askRelease(row)
  assert.equal(vm.releaseDialogVisible, true)
  const releasing = vm.confirmRelease()
  assert.equal(vm.isReleasingUserSandbox(row), true)

  // Close the confirmation dialog while the release request is still in flight.
  vm.releaseDialogVisible = false
  await flush()
  assert.equal(vm.releasing, false)
  assert.equal(vm.isReleasingUserSandbox(row), true)

  // Re-clicking release on the same row is ignored instead of opening a dead confirm dialog.
  vm.askRelease(row)
  assert.equal(vm.releaseDialogVisible, false)

  releases[0].reject(new Error('release failed'))
  await releasing
  assert.equal(vm.isReleasingUserSandbox(row), false)
  assert.equal(inventories.length, 1)
  assert.equal(userLists.length, 1)

  vm.askRelease(row)
  assert.equal(vm.releaseDialogVisible, true)
})
