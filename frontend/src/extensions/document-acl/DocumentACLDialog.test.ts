import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import ts from 'typescript'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import * as model from './model.ts'

const source = readFileSync(new URL('./DocumentACLDialog.vue', import.meta.url), 'utf8')
const compiled = ts.transpileModule(compileScript(parse(source).descriptor, { id: 'acl-test', inlineTemplate: true }).content, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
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
async function fixture(get: (id: string) => Promise<model.ACLState>, put: (id: string, value: model.ACLUpdate) => Promise<{ mode: 'inherit' | 'restricted'; version: number }>) {
  const props = vue.reactive({ visible: true, documentId: 'doc-a', documentTitle: 'A', tenantId: 1 })
  const saved: model.ACLState[] = []
  const exports: { default?: vue.Component } = {}
  runInNewContext(compiled, { exports, require(name: string) {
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
  const app = renderer.createApp({ setup: () => () => vue.h(exports.default!, { ...props, 'onUpdate:visible': (v: boolean) => { props.visible = v }, onSaved: (v: model.ACLState) => saved.push(v) }) })
  for (const [name, tag] of [['t-dialog', 'dialog'], ['t-button', 'button'], ['t-radio-group', 'radio-group'], ['t-radio', 'radio']]) app.component(name!, vue.defineComponent({ inheritAttrs: false, setup: (_p, { slots, attrs }) => () => vue.h(tag!, attrs, slots.default?.()) }))
  app.mount(root); await settle()
  const find = (predicate: (el: Host) => boolean) => { const el = all(root).find(predicate); assert.ok(el); return el }
  const click = async (label: string) => { await find(el => el.type === 'button' && textOf(el) === label).props.onClick(); await settle() }
  return { props, root, saved, find, click, close: () => app.unmount() }
}
const restricted: model.ACLState = { mode: 'restricted', status: 'active', version: 4, subjects: [{ type: 'user', id: 'member' }] }
test('saves explicit empty access with the loaded version', async t => {
  let sent: model.ACLUpdate | undefined
  const f = await fixture(async () => restricted, async (_id, value) => { sent = value; return { mode: value.mode, version: 5 } }); t.after(f.close)
  const selector = f.find(el => el.type === 'selector')
  assert.equal(selector.props.documentId, 'doc-a')
  await selector.props.onSelect([]); await settle(); await f.click('save')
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
  await f.click('save')
  assert.deepEqual(JSON.parse(JSON.stringify(sent)), { mode: 'restricted', expected_version: 4, subjects })
})
test('external access is read only and version conflicts stay open', async t => {
  let calls = 0
  const external = await fixture(async () => ({ ...restricted, mode: 'external' }), async () => { calls++; return { mode: 'inherit', version: 5 } }); t.after(external.close)
  assert.equal(all(external.root).some(el => el.type === 'button' && textOf(el) === 'save'), false); assert.equal(calls, 0)
  const conflict = await fixture(async () => restricted, async () => { throw { status: 409 } }); t.after(conflict.close)
  await conflict.click('save'); assert.equal(conflict.props.visible, true); assert.ok(all(conflict.root).some(el => el.props.role === 'alert' && textOf(el) === 'conflict'))
})
test('late reads do not replace the newly selected document', async t => {
  let resolveA!: (state: model.ACLState) => void
  const slow = new Promise<model.ACLState>(resolve => { resolveA = resolve })
  const f = await fixture(id => id === 'doc-a' ? slow : Promise.resolve({ ...restricted, version: 8 }), async (_id, value) => ({ mode: value.mode, version: 9 })); t.after(f.close)
  f.props.documentId = 'doc-b'; await settle(); resolveA(restricted); await settle(); await f.click('save'); assert.equal(f.saved[0]?.version, 9)
})
