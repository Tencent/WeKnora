import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import ts from 'typescript'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import * as model from './model.ts'

const source = readFileSync(new URL('./ACLSubjectSelector.vue', import.meta.url), 'utf8')
const compiled = ts.transpileModule(compileScript(parse(source).descriptor, { id: 'acl-selector-test', inlineTemplate: true }).content, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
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

test('adds active members and removes selected subjects without changing other grants', async t => {
  const props = vue.reactive<{ tenantId: number; documentId?: string; subjects: model.ACLSubject[] }>({ tenantId: 7, subjects: [] })
  const calls: number[] = []
  const documentCalls: Array<[string, string, number, string]> = []
  const exports: { default?: vue.Component } = {}
  runInNewContext(compiled, { exports, setTimeout, clearTimeout, require(name: string) {
    if (name === 'vue') return vue
    if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
    if (name === './model') return model
    if (name === './locales') return { aclMessages: {} }
    if (name === '@/api/tenant/members') return { listMembers: async (tenant: number) => { calls.push(tenant); return { success: true, data: { total: 2, members: [{ user_id: 'u1', username: 'Alice', status: 'active' }, { user_id: 'u2', username: 'Suspended', status: 'suspended' }] } } } }
    if (name === './documentAclApi') return { listDocumentSubjects: async (id: string, kind: string, page: number, q: string) => {
      documentCalls.push([id, kind, page, q])
      if (kind === 'api_key' || kind === 'mcp_endpoint') {
        return { subjects: [{ type: kind, id: 'u3', label: kind }], has_more: false }
      }
      if (kind === 'external_group') {
        return { subjects: ['corp:a', 'corp:b'].map(identity_namespace => ({ type: kind, id: 'team', identity_namespace, label: 'team' })), has_more: false }
      }
      return page === 1
        ? { subjects: [], has_more: true }
        : { subjects: [{ type: 'user', id: 'u3', label: 'Document candidate' }], has_more: false }
    } }
    throw new Error(name)
  } })
  const root = node('root')
  const app = renderer.createApp({ setup: () => () => vue.h(exports.default!, { ...props, 'onUpdate:subjects': (value: model.ACLSubject[]) => { props.subjects = value } }) })
  for (const [name, tag] of [['t-checkbox', 'checkbox'], ['t-icon', 'icon'], ['t-input', 'input'], ['t-button', 'button'], ['t-select', 'select']]) app.component(name!, vue.defineComponent({ inheritAttrs: false, setup: (_p, { slots, attrs }) => () => vue.h(tag!, attrs, slots.default?.()) }))
  app.mount(root); t.after(() => app.unmount()); await new Promise(resolve => setTimeout(resolve, 250)); await settle()
  assert.deepEqual(calls, [7]); assert.equal(all(root).some(el => textOf(el) === 'Suspended'), false)
  const checkbox = (name: string) => {
    const el = all(root).find(el => el.type === 'checkbox' && el.props['aria-label'] === name)
    assert.ok(el, name)
    return el
  }
  const toggle = async (name: string) => { checkbox(name).props.onChange(); await settle() }
  const waitForLoad = async () => { await vue.nextTick(); await new Promise(resolve => setTimeout(resolve, 250)); await settle() }
  await toggle('Alice')
  assert.equal(checkbox('Alice').props.checked, true)
  assert.equal(all(root).some(el => el.props.class === 'acl-advanced'), false)

  // A filtered page can be empty even when more candidates are available.
  props.documentId = 'doc-1'
  await waitForLoad()
  const more = all(root).find(el => el.type === 'button' && textOf(el) === 'more')
  assert.ok(more)
  await more.props.onClick()
  await settle()
  assert.deepEqual(documentCalls, [['doc-1', 'user', 1, ''], ['doc-1', 'user', 2, '']])
  await toggle('Document candidate')
  const search = all(root).find(el => el.type === 'input')
  assert.ok(search)
  search.props['onUpdate:modelValue']('  bob  ')
  await waitForLoad()
  assert.deepEqual(documentCalls.at(-1), ['doc-1', 'user', 1, 'bob'])
  assert.equal(all(root).some(el => el.type === 'checkbox'), false)
  search.props['onUpdate:modelValue']('')
  await waitForLoad()
  assert.equal(checkbox('Document candidate').props.checked, true)

  all(root).find(el => el.props.class === 'acl-advanced')!.props.onClick()
  await waitForLoad()
  await toggle('api_key')
  const kindPicker = all(root).find(el => el.type === 'select')
  assert.ok(kindPicker)
  kindPicker.props['onUpdate:modelValue']('mcp_endpoint')
  await waitForLoad()
  await toggle('mcp_endpoint')
  await toggle('mcp_endpoint')
  kindPicker.props['onUpdate:modelValue']('external_group')
  await waitForLoad()
  for (const namespace of ['corp:a', 'corp:b']) await toggle(namespace + ' · team')
  assert.deepEqual(JSON.parse(JSON.stringify(props.subjects)), [
    { type: 'user', id: 'u1' }, { type: 'user', id: 'u3' }, { type: 'api_key', id: 'u3' },
    { type: 'external_group', id: 'team', identity_namespace: 'corp:a' },
    { type: 'external_group', id: 'team', identity_namespace: 'corp:b' },
  ])
  all(root).find(el => el.type === 'button' && textOf(el) === 'subjectUser')!.props.onClick()
  await waitForLoad()
  assert.equal(textOf(all(root).find(el => el.props.class === 'acl-badge')!), '3')
  assert.equal(checkbox('Document candidate').props.checked, true)
})
