import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { runInNewContext } from 'node:vm'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import * as vue from 'vue'
import type { SkillCatalogItem } from '../../api/skill'
import type { SandboxConfigRecord } from '../../api/system'
import { flush } from '../../test-utils/vueFixture'
import { matchesResourceQuery } from '../../utils/resourceListSearch'
import * as skillTarget from '../../utils/skillTarget'
import * as skillUpgrade from '../../utils/skillUpgrade'

const filename = new URL('./SkillSettings.vue', import.meta.url)
const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename: filename.pathname })
const script = compileScript(descriptor, { id: 'skill-polling-race-test' }).content
  .replace(/^\s*__expose\(.*\);?$/m, '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const compiled = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

type SettingsState = {
  catalog: SkillCatalogItem[]
  records: SandboxConfigRecord[]
  scriptsDisabled: boolean
  loading: boolean
  showAdd: boolean
  installCatalog: SkillCatalogItem | null
  installTargetIds: string[]
  installSessionIds: string[]
  installing: boolean
  focusedCatalogId: string
  focusTimer: number | null
  loadCatalog: (silent?: boolean) => Promise<void>
  load: () => Promise<void>
  openAdd: () => Promise<void>
  confirmInstall: () => Promise<void>
  revealCatalog: (id: string) => void
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((resolvePromise, rejectPromise) => {
    resolve = resolvePromise
    reject = rejectPromise
  })
  return { promise, resolve, reject }
}

function requests<T>() {
  const calls: ReturnType<typeof deferred<T>>[] = []
  return {
    run() {
      const call = deferred<T>()
      calls.push(call)
      return call.promise
    },
    get count() { return calls.length },
    at(index: number) {
      const call = calls[index]
      assert.ok(call, `Expected request ${index + 1}`)
      return call
    },
  }
}

function item(id: string, status = 'ready'): SkillCatalogItem {
  return {
    id, name: id, created_at: '', updated_at: '',
    installations: [{
      skill_id: `${id}-install`, sandbox_config_id: 'sandbox', status, enabled: true, updated_at: '',
    }],
  }
}

function configs(id: string, scriptsDisabled: boolean) {
  return {
    data: [{ id, name: id, sandbox_type: 'docker', config: {}, created_at: '', updated_at: '' }],
    workspace_scripts_disabled: scriptsDisabled,
  }
}

const ids = (rows: { id: string }[]) => Array.from(rows, row => row.id)

async function fixture(t: TestContext, initialCatalog = [item('initial')]) {
  const catalog = requests<{ data: SkillCatalogItem[] }>()
  const capabilities = requests<void>()
  const sandbox = requests<ReturnType<typeof configs>>()
  const installerModel = requests<void>()
  const modelPersistence = requests<void>()
  const install = requests<{ data: { installs: Record<string, string>; errors?: Record<string, string> } }>()
  const installCalls: { catalogId: string; targetIds: string[] }[] = []
  const errors: string[] = []
  const successes: string[] = []
  const warnings: string[] = []
  const counts: number[] = []
  const intervals = new Map<number, () => void>()
  const intervalDelays: number[] = []
  const clearedIntervals: number[] = []
  const timeouts = new Map<number, () => void>()
  const timeoutDelays: number[] = []
  const clearedTimeouts: number[] = []
  const window = {
    setInterval(callback: () => void, delay: number) {
      const id = intervalDelays.push(delay)
      intervals.set(id, callback)
      return id
    },
    clearInterval(id: number) {
      clearedIntervals.push(id)
      intervals.delete(id)
    },
    setTimeout(callback: () => void, delay: number) {
      const id = timeoutDelays.push(delay)
      timeouts.set(id, callback)
      return id
    },
    clearTimeout(id: number) {
      clearedTimeouts.push(id)
      timeouts.delete(id)
    },
  }
  const mocks: Record<string, unknown> = {
    vue,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, te: () => false }) },
    'tdesign-vue-next': {
      MessagePlugin: {
        error: (message: string) => errors.push(message),
        success: (message: string) => successes.push(message),
        warning: (message: string) => warnings.push(message),
      },
    },
    'tdesign-icons-vue-next': {},
    '@/stores/ui': { useUIStore: () => ({}) },
    '@/stores/deploymentCapabilities': {
      useDeploymentCapabilitiesStore: () => ({
        ensureLoaded: capabilities.run,
        isSupported: (key: string) => key.endsWith('.remote'),
      }),
    },
    '@/components/settings/useConfirmDelete': { useConfirmDelete: () => () => {} },
    '@/composables/useSkillInstallerModel': {
      useSkillInstallerModel: () => ({
        installerModelId: vue.ref('installer-model'),
        savingInstallerModel: vue.ref(false),
        loadInstallerModel: installerModel.run,
        persistInstallerModel: modelPersistence.run,
      }),
    },
    '@/composables/useConfigSkillInstallProgress': {
      useConfigSkillInstallProgress: () => ({ percentOf: () => null, sync() {}, stopAll() {} }),
    },
    '@/api/skill': {
      listSkillCatalog: catalog.run,
      installSkillCatalog(catalogId: string, targetIds: string[]) {
        installCalls.push({ catalogId, targetIds: Array.from(targetIds) })
        return install.run()
      },
    },
    '@/api/system': {
      listSandboxConfigs: sandbox.run,
      isNamedSandboxBackend: (type: string) => type === 'docker',
    },
    '@/utils/resourceListSearch': { matchesResourceQuery },
    '@/utils/skillTarget': skillTarget,
    '@/utils/skillUpgrade': skillUpgrade,
    '@/utils': {},
    '@/types/mention': { SKILL_ICON: 'tools' },
    '@/utils/assistantDataChange': { useAssistantDataChange() {} },
  }
  const exports: { default?: vue.Component } = {}
  runInNewContext(compiled, {
    exports,
    window,
    require(name: string) {
      if (name.endsWith('.vue')) return { default: {} }
      assert.ok(name in mocks, `Unexpected import: ${name}`)
      return mocks[name]
    },
  })

  const renderer = vue.createRenderer<object, object>({
    createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
    insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
    parentNode: () => null, nextSibling: () => null,
  })
  const component = exports.default
  assert.ok(component)
  const app = renderer.createApp(Object.assign(component, { render: () => null }), {
    onCount: (count: number) => counts.push(count),
  })
  const vm = app.mount({}) as unknown as SettingsState
  let mounted = true
  const close = () => {
    if (!mounted) return
    mounted = false
    app.unmount()
  }
  t.after(close)

  capabilities.at(0).resolve()
  await flush()
  sandbox.at(0).resolve(configs('initial', false))
  catalog.at(0).resolve({ data: initialCatalog })
  await flush()
  assert.equal(vm.loading, false)

  const tick = () => {
    assert.equal(intervals.size, 1)
    for (const callback of intervals.values()) callback()
  }
  const confirmInitialInstall = () => {
    const initial = vm.catalog[0]
    assert.ok(initial)
    vm.installCatalog = initial
    vm.installTargetIds = ['initial']
    return vm.confirmInstall()
  }
  return {
    vm, close, catalog, capabilities, sandbox, installerModel, errors, successes, warnings, counts,
    modelPersistence, install, installCalls, confirmInitialInstall,
    intervals, intervalDelays, clearedIntervals, tick,
    timeouts, timeoutDelays, clearedTimeouts,
  }
}

test('a late busy catalog response cannot update an unmounted component or restart polling', async t => {
  const f = await fixture(t, [item('initial', 'installing')])
  assert.deepEqual(f.intervalDelays, [2500])
  const queuedTick = f.intervals.get(1)
  assert.ok(queuedTick)
  const refresh = f.vm.loadCatalog()
  f.close()
  assert.deepEqual(f.clearedIntervals, [1])
  assert.equal(f.intervals.size, 0)

  f.catalog.at(1).resolve({ data: [item('new-install', 'installing'), item('old-install', 'removing')] })
  await refresh
  assert.deepEqual(ids(f.vm.catalog), ['initial'])
  assert.deepEqual(f.counts, [1])
  assert.deepEqual(f.intervalDelays, [2500])
  assert.equal(f.intervals.size, 0)

  queuedTick()
  assert.equal(f.catalog.count, 2)
})

test('an older catalog response cannot overwrite the latest catalog or start polling', async t => {
  const f = await fixture(t)
  const older = f.vm.loadCatalog()
  const newer = f.vm.loadCatalog()
  f.catalog.at(2).resolve({ data: [item('latest')] })
  await newer
  f.catalog.at(1).resolve({ data: [item('stale', 'installing'), item('stale-removal', 'removing')] })
  await older

  assert.deepEqual(ids(f.vm.catalog), ['latest'])
  assert.deepEqual(f.counts, [1, 1])
  assert.deepEqual(f.intervalDelays, [])
})

test('an older catalog failure does not toast or recheck polling while a newer request is pending', async t => {
  const initial = item('initial', 'removing')
  const installations = initial.installations
  let installationsRead = 0
  // A stale finally can recheck polling without changing the existing timer.
  Object.defineProperty(initial, 'installations', {
    get() {
      installationsRead += 1
      return installations
    },
  })
  const f = await fixture(t, [initial])
  const readsAfterMount = installationsRead
  assert.ok(readsAfterMount > 0)
  const older = f.vm.loadCatalog()
  const newer = f.vm.loadCatalog()
  f.catalog.at(1).reject(new Error('stale catalog failure'))
  await older

  assert.deepEqual(f.errors, [])
  assert.equal(installationsRead, readsAfterMount)
  assert.deepEqual(ids(f.vm.catalog), ['initial'])
  assert.deepEqual(f.counts, [1])
  f.tick()
  assert.equal(f.catalog.count, 3)

  f.catalog.at(2).resolve({ data: [item('latest')] })
  await newer
  assert.deepEqual(ids(f.vm.catalog), ['latest'])
  assert.deepEqual(f.clearedIntervals, [1])
  assert.equal(f.intervals.size, 0)
})

test('catalog polling skips pending requests, resumes while busy and stops when ready', async t => {
  const f = await fixture(t, [item('initial', 'installing')])
  const refresh = f.vm.loadCatalog()
  f.tick()
  assert.equal(f.catalog.count, 2)

  f.catalog.at(1).resolve({ data: [item('busy', 'removing')] })
  await refresh
  f.tick()
  assert.equal(f.catalog.count, 3)
  f.tick()
  assert.equal(f.catalog.count, 3)
  assert.deepEqual(f.intervalDelays, [2500])

  f.catalog.at(2).resolve({ data: [item('ready')] })
  await flush()
  assert.deepEqual(ids(f.vm.catalog), ['ready'])
  assert.deepEqual(f.clearedIntervals, [1])
  assert.equal(f.intervals.size, 0)
})

test('older settings data cannot replace records or the script policy from a newer load', async t => {
  const f = await fixture(t)
  const older = f.vm.load()
  f.capabilities.at(1).resolve()
  await flush()
  const newer = f.vm.load()
  f.capabilities.at(2).resolve()
  await flush()

  f.sandbox.at(2).resolve(configs('latest', true))
  f.catalog.at(2).resolve({ data: [item('latest')] })
  await newer
  assert.equal(f.vm.loading, false)
  f.sandbox.at(1).resolve(configs('stale', false))
  f.catalog.at(1).resolve({ data: [item('stale')] })
  await older

  assert.deepEqual(ids(f.vm.records), ['latest'])
  assert.equal(f.vm.scriptsDisabled, true)
  assert.deepEqual(f.errors, [])
})

test('an older settings failure cannot toast or clear loading while the latest load is pending', async t => {
  const f = await fixture(t)
  const older = f.vm.load()
  f.capabilities.at(1).resolve()
  await flush()
  const newer = f.vm.load()
  f.capabilities.at(2).resolve()
  await flush()

  f.sandbox.at(1).reject(new Error('stale settings failure'))
  f.catalog.at(1).resolve({ data: [item('stale')] })
  await older
  assert.equal(f.vm.loading, true)
  assert.deepEqual(f.errors, [])
  assert.deepEqual(ids(f.vm.records), ['initial'])
  assert.equal(f.vm.scriptsDisabled, false)

  f.sandbox.at(2).resolve(configs('latest', true))
  f.catalog.at(2).resolve({ data: [item('latest')] })
  await newer
  assert.equal(f.vm.loading, false)
  assert.deepEqual(ids(f.vm.records), ['latest'])
  assert.equal(f.vm.scriptsDisabled, true)
})

test('unmount during capability loading prevents settings requests from starting', async t => {
  const f = await fixture(t)
  const refresh = f.vm.load()
  f.close()
  f.capabilities.at(1).resolve()
  await flush()
  assert.equal(f.sandbox.count, 1)
  assert.equal(f.catalog.count, 1)
  await refresh
  assert.equal(f.vm.loading, true)
  assert.deepEqual(f.errors, [])
})

for (const outcome of ['success', 'failure']) {
  test(`settings request ${outcome} after unmount leaves the component state alone`, async t => {
    const f = await fixture(t)
    const refresh = f.vm.load()
    f.capabilities.at(1).resolve()
    await flush()
    f.close()

    if (outcome === 'success') {
      f.sandbox.at(1).resolve(configs('late', true))
    } else {
      f.sandbox.at(1).reject(new Error('late settings failure'))
    }
    f.catalog.at(1).resolve({ data: [item('late')] })
    await refresh
    assert.deepEqual(ids(f.vm.records), ['initial'])
    assert.equal(f.vm.scriptsDisabled, false)
    assert.equal(f.vm.loading, true)
    assert.deepEqual(f.errors, [])
  })
}

test('the add drawer remains closed when the installer model loads after unmount', async t => {
  const f = await fixture(t)
  const open = f.vm.openAdd()
  assert.equal(f.vm.showAdd, false)
  f.close()
  f.installerModel.at(0).resolve()
  await open
  assert.equal(f.vm.showAdd, false)
})

for (const outcome of ['success', 'partial failure', 'failure']) {
  test(`a confirmed install reports ${outcome} when model persistence settles after unmount`, async t => {
    const f = await fixture(t)
    const installing = f.confirmInitialInstall()
    assert.equal(f.modelPersistence.count, 1)
    assert.deepEqual(f.installCalls, [])
    assert.equal(f.vm.installing, true)
    f.close()

    f.modelPersistence.at(0).resolve()
    await flush()
    assert.deepEqual(f.installCalls, [{ catalogId: 'initial', targetIds: ['initial'] }])
    if (outcome === 'success') {
      f.install.at(0).resolve({ data: { installs: { initial: 'skill-id' } } })
    } else if (outcome === 'partial failure') {
      f.install.at(0).resolve({ data: { installs: {}, errors: { initial: 'install failed' } } })
    } else {
      f.install.at(0).reject(new Error('install request failed'))
    }
    await flush()
    assert.equal(f.catalog.count, 1)
    await installing

    assert.deepEqual(f.successes, outcome === 'success' ? ['settings.skills.installAccepted'] : [])
    assert.deepEqual(f.warnings, outcome === 'partial failure' ? ['settings.skills.installPartial'] : [])
    assert.deepEqual(f.errors, outcome === 'failure' ? ['install request failed'] : [])
    assert.deepEqual(Array.from(f.vm.installSessionIds), [])
    assert.deepEqual(Array.from(f.vm.installTargetIds), ['initial'])
    assert.equal(f.vm.installing, true)
  })
}

test('a confirmed install reports a rejected model save after unmount without starting the install', async t => {
  const f = await fixture(t)
  const installing = f.confirmInitialInstall()
  f.close()
  f.modelPersistence.at(0).reject(new Error('model save failed'))
  await installing

  assert.deepEqual(f.errors, ['model save failed'])
  assert.deepEqual(f.installCalls, [])
  assert.equal(f.catalog.count, 1)
  assert.deepEqual(Array.from(f.vm.installSessionIds), [])
  assert.deepEqual(Array.from(f.vm.installTargetIds), ['initial'])
  assert.equal(f.vm.installing, true)
})

test('unmount clears the catalog focus timer and its queued callback cannot change focus', async t => {
  const f = await fixture(t)
  f.vm.revealCatalog('initial')
  assert.equal(f.vm.focusedCatalogId, 'initial')
  assert.deepEqual(f.timeoutDelays, [2400])
  assert.equal(f.vm.focusTimer, 1)
  const queuedFocus = f.timeouts.get(1)
  assert.ok(queuedFocus)

  f.close()
  assert.deepEqual(f.clearedTimeouts, [1])
  assert.equal(f.timeouts.size, 0)
  assert.equal(f.vm.focusTimer, null)
  queuedFocus()
  f.vm.revealCatalog('late')

  assert.equal(f.vm.focusedCatalogId, 'initial')
  assert.deepEqual(f.timeoutDelays, [2400])
  assert.equal(f.vm.focusTimer, null)
})
