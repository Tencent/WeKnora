import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import ts from 'typescript'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import * as model from './model.ts'

function compile(name: string) {
  const source = readFileSync(new URL(name, import.meta.url), 'utf8')
  return ts.transpileModule(compileScript(parse(source).descriptor, { id: 'acl-test', inlineTemplate: true }).content, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
}
const compiled = compile('./DocumentACLDialog.vue')
type Host = { type: string; props: Record<string, any>; children: Host[]; text: string; parent?: Host }
const node = (type: string): Host => ({ type, props: {}, children: [], text: '' })
const renderer = vue.createRenderer<Host, Host>({
  createElement: node, createText: text => ({ ...node('#text'), text }), createComment: text => ({ ...node('#comment'), text }),
  patchProp: (el, key, _old, value) => { el.props[key] = value }, setText: (el, text) => { el.text = text },
  setElementText: (el, text) => { el.children = []; el.text = text }, parentNode: el => el.parent || null,
  nextSibling: el => el.parent?.children[el.parent.children.indexOf(el) + 1] || null,
  insert(el, parent, anchor) { if (el.parent) el.parent.children.splice(el.parent.children.indexOf(el), 1); el.parent = parent; const i = anchor ? parent.children.indexOf(anchor) : -1; parent.children.splice(i < 0 ? parent.children.length : i, 0, el) },
  remove(el) { el.parent?.children.splice(el.parent.children.indexOf(el), 1); el.parent = undefined },
})
const all = (el: Host): Host[] => [el, ...el.children.flatMap(all)]
const textOf = (el: Host): string => el.text + el.children.map(textOf).join('')
const settle = async () => { for (let i = 0; i < 5; i++) { await Promise.resolve(); await vue.nextTick() } }
async function fixture(get: (id: string) => Promise<model.ACLState>, put: (id: string, value: model.ACLUpdate) => Promise<{ mode: 'inherit' | 'restricted'; version: number }>, targets?: model.BatchTarget[]) {
  const props = vue.reactive({ visible: true, documentId: 'doc-a', documentTitle: 'A', tenantId: 1, userId: 'member' })
  const saved: model.ACLState[] = []
  const exports: { default?: vue.Component } = {}
  runInNewContext(targets ? compile('./DocumentACLBatchDialog.vue') : compiled, { exports, require(name: string) {
    if (name === 'vue') return vue
    if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
    if (name === './model') return model
    if (name === './locales') return { aclMessages: {} }
    if (name === './documentAclApi') return { getDocumentACL: get, updateDocumentACL: put }
    if (name === './DocumentACLStatus.vue') return { __esModule: true, default: vue.defineComponent({ props: ['state'], setup: p => () => vue.h('status', { mode: p.state.mode }) }) }
    if (name === './ACLSubjectSelector.vue') return { __esModule: true, default: vue.defineComponent({ props: ['subjects', 'documentId'], emits: ['update:subjects'], setup: (p, { emit }) => () => vue.h('selector', { subjects: p.subjects, documentId: p.documentId, onSelect: (value: model.ACLSubject[]) => emit('update:subjects', value) }) }) }
    throw new Error(name)
  } })
  const root = node('root')
  const app = renderer.createApp({ setup: () => () => vue.h(exports.default!, { ...props, ...(targets ? { targets, kbId: 'kb' } : {}), 'onUpdate:visible': (v: boolean) => { props.visible = v }, onSaved: (v: model.ACLState) => saved.push(v) }) })
  for (const [name, tag] of [['t-checkbox', 'checkbox'], ['t-button', 'button'], ['t-radio-group', 'radio-group'], ['t-radio', 'radio'], ['t-radio-button', 'radio-button']]) app.component(name!, vue.defineComponent({ inheritAttrs: false, setup: (_p, { slots, attrs }) => () => vue.h(tag!, attrs, slots.default?.()) }))
  app.component('t-dialog', vue.defineComponent({
    inheritAttrs: false,
    setup: (_p, { slots, attrs }) => () => vue.h('dialog', attrs, [
      vue.h('body', slots.default?.()),
      vue.h('footer', slots.footer?.()),
    ]),
  }))
  app.mount(root); await settle()
  if (targets) await settle()
  const find = (predicate: (el: Host) => boolean) => { const el = all(root).find(predicate); assert.ok(el); return el }
  const click = async (label: string) => { await find(el => el.type === 'button' && textOf(el) === label).props.onClick(); await settle() }
  const confirm = async () => { find(el => el.type === 'checkbox').props['onUpdate:modelValue'](true); await settle() }
  const change = async () => { find(el => el.type === 'selector').props.onSelect([...restricted.subjects, { type: 'user', id: 'other' }]); await settle() }
  return { props, root, saved, find, click, confirm, change, close: () => app.unmount() }
}
const restricted: model.ACLState = { mode: 'restricted', status: 'active', version: 4, subjects: [{ type: 'user', id: 'member' }] }
test('saves explicit empty access with the loaded version', async t => {
  let sent: model.ACLUpdate | undefined
  const f = await fixture(async () => restricted, async (_id, value) => { sent = value; return { mode: value.mode, version: 5 } }); t.after(f.close)
  const selector = f.find(el => el.type === 'selector')
  assert.equal(selector.props.documentId, 'doc-a')
  await selector.props.onSelect([]); await settle(); await f.click('save')
  assert.equal(sent, undefined)
  await f.confirm(); await f.click('save')
  assert.deepEqual(JSON.parse(JSON.stringify(sent)), { mode: 'restricted', expected_version: 4, subjects: [] }); assert.equal(f.saved[0]?.version, 5); assert.equal(f.props.visible, false)
})
test('saves machine and external subjects with their type and namespace', async t => {
  const subjects: model.ACLSubject[] = [
    { type: 'api_key', id: '42' },
    { type: 'mcp_endpoint', id: 'ep-1' },
    { type: 'external_group', id: 'group', identity_namespace: 'corp:a' },
  ]
  let sent: model.ACLUpdate | undefined
  const f = await fixture(async () => restricted, async (_id, value) => { sent = value; return { mode: value.mode, version: 5 } })
  t.after(f.close)
  await f.find(el => el.type === 'selector').props.onSelect(subjects)
  await settle()
  await f.confirm()
  await f.click('save')
  assert.deepEqual(JSON.parse(JSON.stringify(sent)), { mode: 'restricted', expected_version: 4, subjects })
})
test('external access is read only and version conflicts stay open', async t => {
  let calls = 0
  const external = await fixture(async () => ({ ...restricted, mode: 'external' }), async () => { calls++; return { mode: 'inherit', version: 5 } }); t.after(external.close)
  assert.equal(all(external.root).some(el => el.type === 'button' && textOf(el) === 'save'), false); assert.equal(calls, 0)
  const conflict = await fixture(async () => restricted, async () => { throw { status: 409 } }); t.after(conflict.close)
  await conflict.change(); await conflict.click('save'); assert.equal(conflict.props.visible, true); assert.ok(all(conflict.root).some(el => el.props.role === 'alert' && textOf(el) === 'conflict'))
})
test('late reads do not replace the newly selected document', async t => {
  let resolveA!: (state: model.ACLState) => void
  const slow = new Promise<model.ACLState>(resolve => { resolveA = resolve })
  const f = await fixture(id => id === 'doc-a' ? slow : Promise.resolve({ ...restricted, version: 8 }), async (_id, value) => ({ mode: value.mode, version: 9 })); t.after(f.close)
  f.props.documentId = 'doc-b'; await settle(); resolveA(restricted); await settle(); await f.change(); await f.click('save'); assert.equal(f.saved[0]?.version, 9)
})

test('no-op saves are skipped and risk confirmation expires when the selection changes', async t => {
  let calls = 0
  const f = await fixture(async () => restricted, async (_id, value) => { calls++; return { mode: value.mode, version: 5 } })
  t.after(f.close)
  await f.click('save')
  assert.equal(calls, 0)
  const selector = f.find(el => el.type === 'selector')
  selector.props.onSelect([{ type: 'user', id: 'other' }])
  await settle()
  await f.confirm()
  selector.props.onSelect([])
  await settle()
  await f.click('save')
  assert.equal(calls, 0)
  f.find(el => el.type === 'radio-group').props['onUpdate:modelValue']('inherit')
  await settle()
  await f.click('save')
  assert.equal(calls, 0)
  await f.confirm()
  await f.click('save')
  assert.equal(f.saved[0]?.mode, 'inherit')
  assert.deepEqual(Array.from(f.saved[0]!.subjects), [])
})

test('transient save errors keep the draft and allow retry without a reload', async t => {
  let calls = 0
  const f = await fixture(async () => restricted, async (_id, value) => {
    if (++calls === 1) throw { status: 503 }
    return { mode: value.mode, version: 5 }
  })
  t.after(f.close)
  await f.change()
  await f.click('save')
  assert.equal(f.props.visible, true)
  await f.click('save')
  assert.equal(f.saved[0]?.subjects.length, 2)
})

test('cancel protects unsaved changes and allows continuing or explicitly discarding', async t => {
  const f = await fixture(async () => restricted, async () => { throw new Error('unexpected write') })
  t.after(f.close)
  await f.change(); await f.click('cancel')
  assert.equal(f.props.visible, true)
  await f.click('continueEditing')
  assert.equal(f.find(el => el.type === 'selector').props.subjects.length, 2)
  await f.click('cancel'); await f.click('discard')
  assert.equal(f.props.visible, false)
  assert.equal(f.saved.length, 0)
})

test('the close icon puts unsaved choices outside the scrollable body in both editors', async t => {
  for (const targets of [undefined, [{ id: 'doc-a', title: 'A' }]]) {
    const f = await fixture(async () => restricted, async () => { throw new Error('unexpected write') }, targets)
    t.after(f.close)
    await f.change()
    f.find(el => el.type === 'dialog').props.onClose({ trigger: 'close-btn' })
    await settle()
    const footer = f.find(el => el.type === 'footer')
    assert.match(textOf(footer), /unsaved/)
    assert.deepEqual(all(footer).filter(el => el.type === 'button').map(textOf), ['discard', 'continueEditing'])
    await f.click('continueEditing')
    assert.equal(f.find(el => el.type === 'selector').props.subjects.length, 2)
    assert.equal(f.saved.length, 0)
  }
})

test('bulk preview skips ineligible rows and requires a fresh review of conflicts', async t => {
  const reads: string[] = []
  const writes: [string, number][] = []
  const targets: model.BatchTarget[] = ['a', 'b', 'c', 'd'].map(id => ({ id, title: id }))
  targets.push({ id: 'e', title: 'e', skip: 'forbidden' })
  const f = await fixture(async id => {
    reads.push(id)
    if (id === 'c') return { ...restricted, mode: 'inherit', subjects: [] }
    if (id === 'd') return { ...restricted, mode: 'external' }
    if (id === 'b' && writes.length) return { ...restricted, version: 8, subjects: [] }
    return restricted
  }, async (id, value) => {
    writes.push([id, value.expected_version])
    if (id === 'b' && value.expected_version === 4) throw { status: 409 }
    return { mode: value.mode, version: value.expected_version + 1 }
  }, targets)
  t.after(f.close)
  f.find(el => el.type === 'selector').props.onSelect([{ type: 'user', id: 'other' }])
  await settle(); await f.click('preview')
  assert.deepEqual(reads, ['a', 'b', 'c', 'd'])
  assert.equal(writes.length, 0)
  await f.click('apply')
  assert.deepEqual(writes, [['a', 4], ['b', 4]])
  await f.click('retry')
  assert.deepEqual(reads, ['a', 'b', 'c', 'd', 'b'])
  await f.click('apply')
  assert.equal(writes.length, 2)
  await f.confirm(); await f.click('apply')
  assert.deepEqual(writes, [['a', 4], ['b', 4], ['b', 8]])
})

test('bulk changes distinguish a busy document from a stale policy', async t => {
  const targets = ['copy', 'move', 'changed'].map(id => ({ id, title: id }))
  const f = await fixture(async () => restricted, async id => {
    const message = id === 'copy' ? 'knowledge base copy in progress'
      : id === 'move' ? 'document move in progress' : 'document ACL version conflict'
    throw { status: 409, message }
  }, targets)
  t.after(f.close)
  await f.change()
  await f.click('preview')
  await f.click('apply')
  const errors = all(f.root).filter(el => el.type === 'span' && el.props.class === 'error')
  assert.deepEqual(errors.map(textOf), ['busy', 'busy', 'conflict'])
})
