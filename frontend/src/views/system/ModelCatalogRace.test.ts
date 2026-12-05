import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import { NodeTypes, type ElementNode, type TemplateChildNode } from '@vue/compiler-dom'
import { compileTemplate, parse } from '@vue/compiler-sfc'
import { ref } from 'vue'
import type { CatalogOverlay, CatalogPreview, CatalogState, CatalogUpdate } from '@/api/system/modelCatalog'
import { fixture, flush } from '../../test-utils/vueFixture.ts'
import { stableJSON } from './modelCatalogState'

const componentFile = new URL('./ModelCatalog.vue', import.meta.url)
const emptyOverlay: CatalogOverlay = { providers: {} }
const candidateOverlay: CatalogOverlay = { providers: { openai: { models: [{ id: 'first', name: 'Canonical' }] } } }
const conflictMessage = 'The catalog changed on the server'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function snapshot<T>(value: T): T {
  return JSON.parse(JSON.stringify(value))
}

function catalog(version = 1, baseline = 'built-in-a'): CatalogState {
  const provider = (id: string, model: string) => ({
    id, name: id, api: 'openai-completions', model_types: ['KnowledgeQA'], models: [{ id: model }],
  })
  const deployment = [provider('openai', 'first'), provider('other', 'second')]
  const effective = snapshot(deployment)
  Object.assign(effective[0]!.models[0]!, { name: 'Original override' })
  return {
    version, baseline, applied_version: version, history: [], builtin: deployment, deployment, effective,
    overlay: { providers: { openai: { models: [{ id: 'first', name: 'Original override' }] } } },
  }
}

function candidate({ version, baseline, effective }: CatalogState = catalog()): CatalogPreview {
  const providers = snapshot(effective)
  Object.assign(providers[0]!.models![0]!, { name: 'Canonical' })
  // The returned revision is deliberately distinct from the request's base.
  return { version: version + 1, baseline, applied_version: version, effective: providers, overlay: candidateOverlay }
}

function conflict() {
  return Object.assign(new Error(conflictMessage), { status: 409 })
}

function mountCatalog(t: TestContext) {
  const reads: ReturnType<typeof deferred<CatalogState>>[] = []
  const writes: Array<ReturnType<typeof deferred<CatalogState>> & { input: CatalogUpdate }> = []
  const checks: Array<ReturnType<typeof deferred<CatalogPreview>> & { input: CatalogUpdate }> = []
  const messages = { success: [] as string[], warning: [] as string[], error: [] as string[] }
  const reset = t.mock.fn()
  const ensureModels = t.mock.fn(async (_force: boolean) => {})
  const { vm, close } = fixture(t).component(componentFile, {
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, locale: ref('en-US') }) },
    'tdesign-vue-next': { MessagePlugin: {
      success: (message: string) => messages.success.push(message),
      warning: (message: string) => messages.warning.push(message),
      error: (message: string) => messages.error.push(message),
    } },
    '@/utils/reasoningEffort': { levelLabelKey: (level: string) => level },
    '@/api/system/modelCatalog': {
      getModelCatalog() {
        const read = deferred<CatalogState>()
        reads.push(read)
        return read.promise
      },
      publishModelCatalog(input: CatalogUpdate) {
        const write = { ...deferred<CatalogState>(), input: snapshot(input) }
        writes.push(write)
        return write.promise
      },
      previewModelCatalog(input: CatalogUpdate) {
        const check = { ...deferred<CatalogPreview>(), input: snapshot(input) }
        checks.push(check)
        return check.promise
      },
    },
    '@/stores/modelProviders': { useModelProvidersStore: () => ({ reset }) },
    '@/stores/chatResources': { useChatResourcesStore: () => ({ ensureModels }) },
  })
  return { vm, close, reads, writes, checks, messages, reset, ensureModels }
}

async function readyCatalog(t: TestContext, current = catalog()) {
  const mounted = mountCatalog(t)
  mounted.reads[0]!.resolve(current)
  await flush()
  return mounted
}

function filePicker(file?: { size: number; text: () => Promise<string> }) {
  const input = { files: file ? [file] : [], value: file ? 'models.json' : '' }
  return { input, event: { target: input } }
}

function pendingFile(size = 1) {
  const contents = deferred<string>()
  return { ...contents, ...filePicker({ size, text: () => contents.promise }) }
}

function localState(vm: ReturnType<typeof mountCatalog>['vm']) {
  return snapshot({
    state: vm.state, loading: vm.loading, loadError: vm.loadError, saving: vm.saving, fileInput: vm.fileInput,
    search: vm.search, providerFilter: vm.providerFilter, typeFilter: vm.typeFilter, onlyModified: vm.onlyModified,
    page: vm.page, editVisible: vm.editVisible, selected: vm.selected, form: vm.form,
    addVisible: vm.addVisible, addForm: vm.addForm, historyVisible: vm.historyVisible,
    jsonVisible: vm.jsonVisible, draft: vm.draft, jsonError: vm.jsonError, jsonPreview: vm.jsonPreview,
  })
}

test('loads settle out of order without replacing the latest state, error or loading indicator', async t => {
  const { vm, reads, messages } = await readyCatalog(t)
  const oldSuccess = vm.load()
  const oldFailure = vm.load()
  const latest = vm.load()
  assert.equal(reads.length, 4)

  reads[2]!.reject(new Error('stale read failed'))
  await oldFailure
  assert.equal(vm.state.version, 1)
  assert.equal(vm.loadError, '')
  assert.equal(vm.loading, true)
  assert.deepEqual(messages.error, [])

  reads[3]!.resolve(catalog(3))
  await latest
  reads[1]!.resolve(catalog(2))
  await oldSuccess
  assert.equal(vm.state.version, 3)
  assert.equal(vm.loadError, '')
  assert.equal(vm.loading, false)
  assert.deepEqual(messages.error, [])
})

test('shows the initial load error inline and the active refresh error as a toast', async t => {
  const { vm, reads, messages } = mountCatalog(t)
  reads[0]!.reject(new Error('initial read failed'))
  await flush()
  assert.equal(vm.loadError, 'initial read failed')
  assert.deepEqual(messages.error, [])

  const retry = vm.load()
  reads[1]!.resolve(catalog())
  await retry
  assert.equal(vm.loadError, '')

  const refresh = vm.load()
  reads[2]!.reject(new Error('refresh failed'))
  await refresh
  assert.equal(vm.loadError, 'refresh failed')
  assert.equal(vm.state.version, 1)
  assert.deepEqual(messages.error, ['refresh failed'])
})

test('a successful publish supersedes a pending GET', async t => {
  const { vm, reads, writes, messages } = await readyCatalog(t)
  const refresh = vm.load()
  const publish = vm.commit(candidateOverlay)
  assert.equal(vm.loading, false)
  assert.equal(vm.saving, true)
  writes[0]!.resolve(catalog(3))
  assert.equal(await publish, true)

  reads[1]!.resolve(catalog(2))
  await refresh
  assert.equal(vm.state.version, 3)
  assert.equal(vm.loading, false)
  assert.equal(vm.saving, false)
  assert.deepEqual(messages.success, ['modelCatalog.published'])
})

test('publish and preview share one lock and block ordinary refresh', async t => {
  const { vm, reads, checks, writes } = await readyCatalog(t)
  vm.openJson()
  const preview = vm.confirmJson()
  assert.equal(vm.saving, true)
  await vm.confirmJson()
  assert.equal(await vm.commit(emptyOverlay), false)
  await vm.load()
  assert.equal(checks.length, 1)
  assert.equal(writes.length, 0)
  assert.equal(reads.length, 1)
  checks[0]!.resolve(candidate())
  await preview

  const publish = vm.commit(candidateOverlay)
  assert.equal(vm.saving, true)
  assert.equal(await vm.commit(emptyOverlay), false)
  await vm.confirmJson()
  await vm.load()
  assert.equal(checks.length, 1)
  assert.equal(writes.length, 1)
  assert.equal(reads.length, 1)
  writes[0]!.resolve(catalog(2))
  await publish
  assert.equal(vm.saving, false)
})

function templateElements(children: TemplateChildNode[]): ElementNode[] {
  return children.flatMap(node => node.type === NodeTypes.ELEMENT ? [node, ...templateElements(node.children)] : [])
}

function directive(element: ElementNode, name: string, arg: string) {
  for (const prop of element.props) {
    if (prop.type === NodeTypes.DIRECTIVE && prop.name === name && prop.arg?.loc.source === arg) {
      return prop.exp?.loc.source
    }
  }
}

test('the compiled template binds refresh, drawer confirms and restoration controls to the lock', () => {
  const filename = componentFile.pathname
  const parsed = parse(readFileSync(componentFile, 'utf8'), { filename })
  assert.deepEqual(parsed.errors, [])
  const template = parsed.descriptor.template!
  assert.deepEqual(compileTemplate({ source: template.content, filename, id: 'model-catalog-race' }).errors, [])
  const nodes = templateElements(template.ast!.children)
  const refresh = nodes.find(node => node.tag === 'button' && node.props.some(prop =>
    prop.type === NodeTypes.ATTRIBUTE && prop.name === 'class' && prop.value?.content === 'catalog-refresh'))!
  assert.equal(directive(refresh, 'bind', 'disabled'), 'loading || saving')
  assert.equal(directive(refresh, 'on', 'click'), 'reloadCatalog')
  const retry = nodes.find(node => node.tag === 't-button' && node.loc.source.includes("t('common.retry')"))!
  assert.equal(directive(retry, 'on', 'click'), 'reloadCatalog')

  const drawers = Object.fromEntries(nodes.filter(node => node.tag === 'SettingDrawer')
    .map(node => [directive(node, 'bind', 'visible'), node]))
  for (const [name, disabled] of Object.entries({
    editVisible: '!editDirty || saving', addVisible: 'saving',
    jsonVisible: 'saving || (!!jsonPreview && jsonChanges.length === 0)',
  })) {
    assert.ok(drawers[name], `${name} drawer exists`)
    assert.equal(directive(drawers[name]!, 'bind', 'confirm-loading'), 'saving')
    assert.equal(directive(drawers[name]!, 'bind', 'confirm-disabled'), disabled)
  }
  for (const action of ['restoreSelected', 'restoreRevision(revision.overlay)']) {
    const confirmation = nodes.find(node => node.tag === 't-popconfirm' && directive(node, 'on', 'confirm') === action)
    const button = templateElements(confirmation?.children ?? []).find(node => node.tag === 't-button')
    assert.ok(button, `${action} button exists`)
    assert.equal(directive(button, 'bind', 'disabled'), 'saving')
  }
  const table = nodes.find(node => node.tag === 't-table')!
  assert.equal(directive(table, 'on', 'page-change'), 'onPageChange')
})

for (const action of ['publish', 'preview'] as const) {
  test(`${action} holds the lock throughout one 409 refresh and warns once on success`, async t => {
    const { vm, reads, checks, writes, messages } = await readyCatalog(t)
    vm.openJson()
    const pending = action === 'publish' ? vm.commit(candidateOverlay) : vm.confirmJson()
    const request = (action === 'publish' ? writes : checks)[0]!
    request.reject(conflict())
    await flush()

    assert.equal(reads.length, 2)
    assert.equal(vm.saving, true)
    assert.equal(vm.loading, true)
    assert.equal(await vm.commit(emptyOverlay), false)
    await vm.confirmJson()
    await vm.load()
    assert.equal(reads.length, 2)
    assert.equal(writes.length, Number(action === 'publish'))
    assert.equal(checks.length, Number(action === 'preview'))

    reads[1]!.resolve(catalog(2))
    await pending
    assert.equal(vm.state.version, 2)
    assert.equal(vm.saving, false)
    assert.equal(vm.loading, false)
    assert.deepEqual(messages, { success: [], warning: ['modelCatalog.conflict'], error: [] })
  })

  test(`${action} reports 409 recovery failure without claiming the catalog refreshed`, async t => {
    const { vm, reads, checks, writes, messages } = await readyCatalog(t)
    vm.openJson()
    const pending = action === 'publish' ? vm.commit(candidateOverlay) : vm.confirmJson()
    const request = (action === 'publish' ? writes : checks)[0]!
    request.reject(conflict())
    await flush()
    assert.equal(reads.length, 2)
    reads[1]!.reject(new Error('reload failed'))
    await pending

    assert.deepEqual(messages, { success: [], warning: [conflictMessage], error: ['reload failed'] })
    assert.equal(vm.state.version, 1)
    assert.equal(vm.loadError, 'reload failed')
    assert.equal(vm.saving, false)
    assert.equal(vm.loading, false)
  })
}

for (const change of ['draft ABA', 'same text after reopening'] as const) {
  test(`the pending preview is discarded for ${change}`, async t => {
    const { vm, checks, writes } = await readyCatalog(t)
    const original = stableJSON(emptyOverlay)
    vm.openJson(original)
    const preview = vm.confirmJson()
    if (change === 'draft ABA') {
      vm.draft = stableJSON(candidateOverlay)
      vm.draft = original
    } else {
      vm.jsonVisible = false
      vm.openJson(original)
    }
    checks[0]!.resolve(candidate())
    await preview
    assert.equal(vm.jsonVisible, true)
    assert.equal(vm.draft, original)
    assert.equal(vm.jsonPreview, undefined)

    const recheck = vm.confirmJson()
    assert.equal(checks.length, 2)
    assert.equal(writes.length, 0)
    checks[1]!.resolve(candidate())
    await recheck
    assert.ok(vm.jsonPreview)
  })
}

for (const next of [catalog(2), catalog(1, 'built-in-b')]) {
  test(`a new catalog base (${next.version}, ${next.baseline}) invalidates a preview candidate`, async t => {
    const { vm, reads, checks, writes } = await readyCatalog(t)
    vm.openJson(stableJSON(emptyOverlay))
    const preview = vm.confirmJson()
    checks[0]!.resolve(candidate())
    await preview
    assert.equal(vm.jsonChanges.length, 1)

    const refresh = vm.load()
    reads[1]!.resolve(next)
    await refresh
    assert.equal(vm.jsonPreview, undefined)
    const recheck = vm.confirmJson()
    assert.equal(writes.length, 0)
    assert.deepEqual(checks[1]!.input, { version: next.version, baseline: next.baseline, overlay: emptyOverlay })
    checks[1]!.resolve(candidate(next))
    await recheck
  })
}

for (const failure of [conflict(), new Error('validation failed')]) {
  test(`stale preview failure stays silent (${failure.message})`, async t => {
    const { vm, reads, checks, messages } = await readyCatalog(t)
    vm.openJson()
    const preview = vm.confirmJson()
    vm.draft = stableJSON(emptyOverlay)
    checks[0]!.reject(failure)
    await preview

    assert.equal(vm.jsonError, '')
    assert.equal(vm.jsonPreview, undefined)
    assert.equal(vm.saving, false)
    assert.equal(reads.length, 1)
    assert.deepEqual(messages, { success: [], warning: [], error: [] })
  })
}

test('an active preview validation error is shown inline', async t => {
  const { vm, checks, messages } = await readyCatalog(t)
  vm.openJson('[]')
  await vm.confirmJson()
  assert.equal(vm.jsonError, 'modelCatalog.invalid')
  assert.equal(checks.length, 0)

  vm.draft = stableJSON(emptyOverlay)
  const preview = vm.confirmJson()
  checks[0]!.reject(new Error('invalid provider'))
  await preview
  assert.equal(vm.jsonError, 'invalid provider')
  assert.deepEqual(messages, { success: [], warning: [], error: [] })
})

test('the second confirmation publishes the server candidate against the original preview base', async t => {
  const current = catalog(7, 'deployment-123')
  const { vm, checks, writes } = await readyCatalog(t, current)
  vm.openJson(stableJSON(emptyOverlay))
  const preview = vm.confirmJson()
  assert.deepEqual(checks[0]!.input, { version: 7, baseline: 'deployment-123', overlay: emptyOverlay })
  const checked = { ...candidate(current), baseline: 'returned-candidate-baseline' }
  checks[0]!.resolve(checked)
  await preview
  assert.equal(vm.jsonChanges.length, 1)

  const publish = vm.confirmJson()
  assert.equal(checks.length, 1)
  assert.deepEqual(writes[0]!.input, { version: 7, baseline: 'deployment-123', overlay: checked.overlay })
  writes[0]!.resolve(catalog(8))
  await publish
  assert.equal(vm.jsonVisible, false)
})

test('an unchanged preview cannot be published by a second confirmation', async t => {
  const current = catalog()
  const { vm, checks, writes } = await readyCatalog(t, current)
  vm.openJson()
  const preview = vm.confirmJson()
  checks[0]!.resolve({ ...candidate(current), effective: current.effective })
  await preview
  assert.equal(vm.jsonChanges.length, 0)
  await vm.confirmJson()
  assert.equal(writes.length, 0)
})

test('a GET that changes the base while a preview is pending makes that preview stale', async t => {
  const { vm, reads, checks, messages } = await readyCatalog(t)
  vm.openJson()
  const refresh = vm.load()
  const preview = vm.confirmJson()
  reads[1]!.resolve(catalog(2))
  await refresh
  assert.equal(vm.state.version, 2)
  checks[0]!.reject(conflict())
  await preview
  assert.equal(reads.length, 2)
  assert.equal(vm.jsonPreview, undefined)
  assert.equal(vm.jsonError, '')
  assert.deepEqual(messages, { success: [], warning: [], error: [] })
})

for (const result of ['success', 'failure'] as const) {
  test(`the faster second import wins over late ${result} from the first`, async t => {
    const { vm, messages } = await readyCatalog(t)
    const first = pendingFile()
    const second = pendingFile()
    const older = vm.importOverlay(first.event)
    const newer = vm.importOverlay(second.event)
    assert.equal(first.input.value, '')
    assert.equal(second.input.value, '')

    second.resolve(JSON.stringify(candidateOverlay))
    await newer
    const next = localState(vm)
    assert.equal(vm.jsonVisible, true)
    assert.equal(vm.draft, stableJSON(candidateOverlay))
    if (result === 'success') first.resolve(JSON.stringify(emptyOverlay))
    else first.reject(new Error('old file is unreadable'))
    await older
    assert.deepEqual(localState(vm), next)
    assert.deepEqual(messages, { success: [], warning: [], error: [] })
  })
}

test('selecting an oversized file invalidates the earlier read', async t => {
  const { vm, messages } = await readyCatalog(t)
  const first = pendingFile()
  const reading = vm.importOverlay(first.event)
  const text = t.mock.fn(async () => JSON.stringify(candidateOverlay))
  const oversized = filePicker({ size: 1024 * 1024 + 1, text })
  await vm.importOverlay(oversized.event)

  first.resolve(JSON.stringify(candidateOverlay))
  await reading
  assert.equal(oversized.input.value, '')
  assert.equal(text.mock.callCount(), 0)
  assert.equal(vm.jsonVisible, false)
  assert.deepEqual(messages, { success: [], warning: ['modelCatalog.tooLarge'], error: [] })
})

for (const change of ['close the drawer', 'edit the draft', 'open and close a separate drawer session'] as const) {
  test(`drops an import when the user chooses to ${change}`, async t => {
    const { vm, messages } = await readyCatalog(t)
    if (change !== 'open and close a separate drawer session') vm.openJson()
    const file = pendingFile()
    const importing = vm.importOverlay(file.event)
    if (change === 'open and close a separate drawer session') vm.openJson()
    if (change === 'edit the draft') vm.draft = stableJSON(emptyOverlay)
    else vm.jsonVisible = false

    const next = localState(vm)
    file.resolve(JSON.stringify(candidateOverlay))
    await importing
    assert.deepEqual(localState(vm), next)
    assert.deepEqual(messages, { success: [], warning: [], error: [] })
  })
}

test('canceling the file picker leaves the existing read valid and a current failure shows a toast', async t => {
  const { vm, messages } = await readyCatalog(t)
  const file = pendingFile()
  const importing = vm.importOverlay(file.event)
  await vm.importOverlay(filePicker().event)
  file.resolve(JSON.stringify(candidateOverlay))
  await importing
  assert.equal(vm.jsonVisible, true)
  assert.equal(vm.draft, stableJSON(candidateOverlay))

  const invalid = pendingFile()
  const failing = vm.importOverlay(invalid.event)
  invalid.reject(new Error('unable to read selected file'))
  await failing
  assert.deepEqual(messages, { success: [], warning: [], error: ['unable to read selected file'] })
})

for (const action of ['saveEdit', 'restoreSelected', 'saveAdd', 'confirmJson', 'restoreRevision'] as const) {
  test(`a late ${action} success leaves a reopened drawer visible`, async t => {
    const { vm, checks, writes } = await readyCatalog(t)
    const row = vm.allRows[0]
    const draw = {
      saveEdit: { visible: 'editVisible', open: () => vm.openEdit(row) },
      restoreSelected: { visible: 'editVisible', open: () => vm.openEdit(row) },
      saveAdd: { visible: 'addVisible', open: () => vm.openAdd() },
      confirmJson: { visible: 'jsonVisible', open: () => vm.openJson(stableJSON(emptyOverlay)) },
      restoreRevision: { visible: 'historyVisible', open: () => vm.onMore({ value: 'history' }) },
    }[action]
    draw.open()
    if (action === 'saveEdit') vm.form.name = 'Edited'
    if (action === 'saveAdd') Object.assign(vm.addForm, { provider: 'openai', id: 'added' })
    if (action === 'confirmJson') {
      const preview = vm.confirmJson()
      checks[0]!.resolve(candidate())
      await preview
    }
    const pending = vm[action](emptyOverlay)
    assert.equal(writes.length, 1)
    vm[draw.visible] = false
    draw.open()

    writes[0]!.resolve(catalog(2))
    await pending
    assert.equal(vm[draw.visible], true)
    assert.equal(vm.state.version, 2)
    assert.equal(vm.saving, false)
  })
}

for (const change of ['none', 'filters and page', 'page only'] as const) {
  test(`add uses the submitted model and respects changes to ${change}`, async t => {
    const { vm, writes } = await readyCatalog(t)
    vm.openAdd()
    Object.assign(vm.addForm, { provider: 'openai', id: ' added ', name: 'Submitted' })
    const publish = vm.saveAdd()
    Object.assign(vm.addForm, { provider: 'other', id: 'another', name: 'Current draft' })
    if (change === 'filters and page') {
      vm.providerFilter = 'other'
      vm.search = 'new filter'
      vm.typeFilter = 'KnowledgeQA'
      vm.onlyModified = true
    }
    if (change !== 'none') vm.onPageChange({ current: 3 })

    const input = writes[0]!.input
    assert.equal(input.version, 1)
    assert.equal(input.baseline, 'built-in-a')
    assert.deepEqual(input.overlay.providers.openai?.models[1], {
      id: 'added', type: 'KnowledgeQA', deprecated: false, name: 'Submitted', reasoning: false,
    })
    assert.equal(input.overlay.providers.other, undefined)
    writes[0]!.resolve(catalog(2))
    await publish
    assert.equal(vm.addVisible, false)
    assert.equal(vm.providerFilter, change === 'none' ? 'openai' : change === 'filters and page' ? 'other' : undefined)
    assert.equal(vm.search, change === 'none' ? 'added' : change === 'filters and page' ? 'new filter' : '')
    assert.equal(vm.typeFilter, change === 'filters and page' ? 'KnowledgeQA' : undefined)
    assert.equal(vm.onlyModified, change === 'filters and page')
    assert.equal(vm.page, change === 'none' ? 1 : 3)
  })
}

for (const action of ['saveEdit', 'restoreSelected'] as const) {
  test(`${action} requires a fresh edit session after the directory base changes`, async t => {
    const { vm, reads, writes, messages } = await readyCatalog(t)
    vm.openEdit(vm.allRows[0])
    vm.form.name = 'Old form'
    const refresh = vm.load()
    reads[1]!.resolve(catalog(2, 'built-in-b'))
    await refresh

    await vm[action]()
    assert.equal(writes.length, 0)
    assert.equal(vm.editVisible, true)
    assert.equal(vm.form.name, 'Old form')
    assert.deepEqual(messages, { success: [], warning: ['modelCatalog.conflict'], error: [] })

    vm.editVisible = false
    vm.openEdit(vm.allRows[0])
    vm.form.name = 'Fresh form'
    const publish = vm[action]()
    assert.equal(writes[0]!.input.version, 2)
    assert.equal(writes[0]!.input.baseline, 'built-in-b')
    writes[0]!.resolve(catalog(3, 'built-in-b'))
    await publish
    assert.equal(vm.editVisible, false)
  })
}

for (const result of ['success', 'failure'] as const) {
  test(`late read-only ${result} after unmount leaves all local state frozen`, async t => {
    const { vm, close, reads, checks, writes, messages } = await readyCatalog(t)
    vm.openEdit(vm.allRows[0])
    vm.openAdd()
    vm.onMore({ value: 'history' })
    vm.openJson()
    const reload = vm.load()
    const preview = vm.confirmJson()
    const file = pendingFile()
    const importing = vm.importOverlay(file.event)
    vm.fileInput = { value: 'file ref' }
    const pending = localState(vm)
    assert.equal(vm.loading, true)
    assert.equal(vm.saving, true)
    close()

    if (result === 'success') {
      reads[1]!.resolve(catalog(2))
      checks[0]!.resolve(candidate())
      file.resolve(JSON.stringify(candidateOverlay))
    } else {
      reads[1]!.reject(new Error('late refresh failure'))
      checks[0]!.reject(conflict())
      file.reject(new Error('late read failure'))
    }
    await Promise.all([reload, preview, importing])
    await vm.load(true)
    await vm.confirmJson()
    await vm.commit(emptyOverlay)

    assert.equal(reads.length, 2)
    assert.equal(checks.length, 1)
    assert.equal(writes.length, 0)
    assert.deepEqual(localState(vm), pending)
    assert.deepEqual(messages, { success: [], warning: [], error: [] })
  })
}

test('a preview conflict recovery that settles after unmount stays silent', async t => {
  const { vm, close, reads, checks, messages } = await readyCatalog(t)
  vm.openJson()
  const preview = vm.confirmJson()
  checks[0]!.reject(conflict())
  await flush()
  assert.equal(reads.length, 2)
  const pending = localState(vm)
  close()
  reads[1]!.resolve(catalog(2))
  await preview
  assert.deepEqual(localState(vm), pending)
  assert.deepEqual(messages, { success: [], warning: [], error: [] })
})

for (const result of ['success', '409', 'failure'] as const) {
  test(`a committed write keeps global ${result} feedback after unmount and freezes component state`, async t => {
    const { vm, close, reads, writes, messages, reset, ensureModels } = await readyCatalog(t)
    vm.openAdd()
    Object.assign(vm.addForm, { provider: 'openai', id: 'added' })
    const publish = vm.saveAdd()
    const pending = localState(vm)
    assert.equal(vm.saving, true)
    assert.equal(vm.addVisible, true)
    close()

    if (result === 'success') writes[0]!.resolve(catalog(2))
    else writes[0]!.reject(result === '409' ? conflict() : new Error('publish failed'))
    await publish

    assert.equal(reads.length, 1)
    assert.deepEqual(localState(vm), pending)
    assert.deepEqual(messages, {
      success: result === 'success' ? ['modelCatalog.published'] : [],
      warning: result === '409' ? [conflictMessage] : [],
      error: result === 'failure' ? ['publish failed'] : [],
    })
    assert.equal(reset.mock.callCount(), Number(result === 'success'))
    assert.deepEqual(ensureModels.mock.calls.map(call => [...call.arguments]), result === 'success' ? [[true]] : [])
  })
}

test('unmount during a publish conflict refresh keeps the server warning without claiming a refresh', async t => {
  const { vm, close, reads, writes, messages } = await readyCatalog(t)
  const publish = vm.commit(candidateOverlay)
  writes[0]!.reject(conflict())
  await flush()
  assert.equal(reads.length, 2)
  const pending = localState(vm)
  close()
  reads[1]!.resolve(catalog(2))
  assert.equal(await publish, false)

  assert.deepEqual(localState(vm), pending)
  assert.deepEqual(messages, { success: [], warning: [conflictMessage], error: [] })
})

test('a 409 without a server message uses a neutral warning when refresh is skipped', async t => {
  const { vm, close, reads, writes, messages } = await readyCatalog(t)
  const publish = vm.commit(candidateOverlay)
  close()
  writes[0]!.reject({ status: 409 })
  assert.equal(await publish, false)
  assert.equal(reads.length, 1)
  assert.deepEqual(messages, { success: [], warning: ['common.operationFailed'], error: [] })
})
