import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import * as vue from 'vue'
import { compileScript, compileTemplate, parse } from '@vue/compiler-sfc'
import { fixture, flush } from '../../test-utils/vueFixture.ts'

type Host = {
  tag: string; style: Record<string, string>; props: Record<string, any>;
  children: Host[]; parent?: Host; text?: string
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

function consoleFixture(t: TestContext) {
  const timers = new Map<number, () => void>()
  let nextTimer = 0
  t.mock.method(globalThis, 'setInterval', (callback: () => void) => {
    const id = ++nextTimer
    timers.set(id, callback)
    return id
  })
  t.mock.method(globalThis, 'clearInterval', (id: number) => { timers.delete(id) })
  const f = fixture(t)
  let queueReads = 0
  let documentRefreshes = 0
  let unmounts = 0
  const instances: Array<{ filter: vue.Ref<string>; props: Readonly<Record<string, any>> }> = []
  const probe = vue.defineComponent({
    props: { autoRefresh: Boolean, refreshSeq: Number, refreshToken: String },
    setup(props) {
      const filter = vue.ref('unfinished')
      instances.push({ filter, props })
      vue.watch(() => props.refreshSeq, () => { documentRefreshes++ })
      vue.watch(() => props.refreshToken, () => { documentRefreshes++ })
      vue.onUnmounted(() => { unmounts++ })
      return () => vue.h('div', { 'data-document-probe': '' }, filter.value)
    },
  })
  let read = async () => ({ available: true, timestamp: 1000 + queueReads, queues: [], pools: [], models: [] })
  const file = new URL('./RuntimeQueues.vue', import.meta.url)
  const { descriptor } = parse(readFileSync(file, 'utf8'), { filename: file.pathname })
  const script = compileScript(descriptor, { id: 'runtime-console-test' })
  const compiled = f.evaluate(script.content.replace('__expose();', '')
    .replace('return __returned__', '__expose(__returned__); return __returned__'), {
    vue,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, te: () => true, locale: vue.ref('en-US') }) },
    'tdesign-vue-next': { MessagePlugin: { success() {}, error() {} } },
    '@/api/system': { getRuntimeQueues: () => { queueReads++; return read() } },
    './runtimeTaskPagination': {},
  }, name => {
    if (name.endsWith('/DocumentProgress.vue')) return { __esModule: true, default: probe }
    if (name.endsWith('.vue')) return { __esModule: true, default: vue.defineComponent({ render: () => null }) }
    assert.fail(`Unexpected runtime console dependency: ${name}`)
  })
  const template = compileTemplate({
    source: descriptor.template!.content, filename: file.pathname, id: 'runtime-console-test',
    compilerOptions: { bindingMetadata: script.bindings },
  })
  assert.deepEqual(template.errors, [])
  compiled.default.render = f.evaluate(template.code, { vue }).render
  const node = (tag: string): Host => ({ tag, props: {}, style: { display: '' }, children: [] })
  function remove(child: Host) {
    if (child.parent) child.parent.children = child.parent.children.filter(item => item !== child)
  }
  const renderer = vue.createRenderer<Host, Host>({
    createElement: node, createText: text => ({ ...node('#text'), text }), createComment: () => node('#comment'),
    insert(child, parent, anchor) {
      remove(child); child.parent = parent
      const index = anchor ? parent.children.indexOf(anchor) : -1
      if (index < 0) parent.children.push(child)
      else parent.children.splice(index, 0, child)
    },
    remove,
    setElementText: (el, text) => { el.text = text }, setText: (el, text) => { el.text = text },
    patchProp: (el, key, _previous, value) => { el.props[key] = value },
    parentNode: child => child?.parent || null,
    nextSibling: child => child?.parent?.children[(child.parent.children.indexOf(child)) + 1] || null,
  })
  const root = node('root')
  const app = renderer.createApp(compiled.default)
  for (const name of new Set([...descriptor.template!.content.matchAll(/<(t-[a-z-]+)/g)].map(m => m[1]))) {
    app.component(name, { render: () => null })
  }
  const vm: any = app.mount(root)
  t.after(async () => { await flush(); app.unmount(); await flush() })
  function find(el: Host, predicate: (el: Host) => boolean): Host | undefined {
    if (predicate(el)) return el
    for (const child of el.children) { const found = find(child, predicate); if (found) return found }
  }
  return {
    vm, instances, timers,
    queueReads: () => queueReads, documentRefreshes: () => documentRefreshes, unmounts: () => unmounts,
    setRead(next: typeof read) { read = next },
    refresh() {
      const button = find(root, el => el.tag === 'button' && el.props.class === 'rq-refresh')
      assert.ok(button)
      button.props.onClick({})
    },
  }
}

test('document console is lazy and retains its filters across queue tab visits', async t => {
  const f = consoleFixture(t)
  await flush()
  assert.equal(f.instances.length, 0)
  f.vm.activeView = 'documents'; await flush()
  f.instances[0].filter.value = 'failed'
  f.vm.activeView = 'queues'; await flush()
  f.vm.activeView = 'documents'; await flush()
  assert.equal(f.instances.length, 1)
  assert.equal(f.unmounts(), 0)
  assert.equal(f.instances[0].filter.value, 'failed')
})

test('header refresh targets visible document progress without querying queues', async t => {
  const f = consoleFixture(t)
  await flush()
  f.vm.activeView = 'documents'; await flush()
  const queuesBefore = f.queueReads()
  f.refresh(); await flush()
  assert.equal(f.queueReads(), queuesBefore)
  assert.equal(f.documentRefreshes(), 1)
})

test('document view receives auto refresh while hidden queue polling stays idle', async t => {
  const f = consoleFixture(t)
  await flush()
  f.vm.activeView = 'documents'; await flush()
  const queuesBefore = f.queueReads()
  for (const callback of f.timers.values()) callback()
  await flush()
  assert.equal(f.queueReads(), queuesBefore)
  assert.equal(f.instances[0].props.autoRefresh, true)
  f.vm.autoRefresh = false; await flush()
  assert.equal(f.instances[0].props.autoRefresh, false)
})

test('queue polling does not overlap an unfinished background request', async t => {
  const f = consoleFixture(t)
  await flush()
  const slow = deferred<{ available: boolean; timestamp: number; queues: never[]; pools: never[]; models: never[] }>()
  f.setRead(() => slow.promise)
  for (const callback of f.timers.values()) callback()
  for (const callback of f.timers.values()) callback()
  const reads = f.queueReads()
  slow.resolve({ available: true, timestamp: 2000, queues: [], pools: [], models: [] })
  await flush()
  assert.equal(reads, 2)
})
