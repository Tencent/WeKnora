import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import { DOMParser } from '@xmldom/xmldom'
import ts from 'typescript'
import * as vue from 'vue'
import { renderToString } from 'vue/server-renderer'

const require = createRequire(import.meta.url)
const { descriptor } = parse(readFileSync(new URL('./SettingsModalShell.vue', import.meta.url), 'utf8'))
const compiled = ts.transpileModule(compileScript(descriptor, {
  id: 'settings-nav-test', inlineTemplate: true,
}).content, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText
const exports = {}
runInNewContext(compiled, { exports, require })

const navGroups = [{ key: 'settings', label: 'Settings', items: [
  { key: 'general', label: 'General', badge: 0 },
  { key: 'members', label: 'Members', badge: 2 },
  { key: 'requests', label: 'Requests', badge: 0, showZeroBadge: true },
] }]

async function render(props = {}, slots = {}) {
  const app = vue.createSSRApp({
    render: () => vue.h(exports.default, {
      visible: true, title: 'Settings', modelValue: 'members', navGroups, ...props,
    }, slots),
  })
  app.config.globalProperties.$t = key => key
  for (const name of ['t-icon', 't-loading']) app.component(name, { render: () => null })
  const context = {}
  const html = await renderToString(app, context)
  const document = new DOMParser().parseFromString(`<root>${html}${context.teleports?.body ?? ''}</root>`, 'text/xml')
  const nodes = Array.from(document.getElementsByTagName('*'))
  return {
    nodes,
    items: nodes.filter(node => (node.getAttribute('class') ?? '').split(/\s+/).includes('nav-item')),
  }
}

test('default settings navigation renders native non-submit buttons', async () => {
  const { items } = await render()
  assert.equal(items.length, 3)
  for (const item of items) {
    assert.equal(item.tagName, 'button', `${item.textContent} must support native keyboard activation`)
    assert.equal(item.getAttribute('type'), 'button')
    assert.notEqual(item.getAttribute('tabindex'), '-1')
  }
})

test('only the selected settings section is marked current', async () => {
  const { items } = await render()
  assert.equal(items[1].getAttribute('aria-current'), 'true')
  assert.ok(!items[0].hasAttribute('aria-current'))
  assert.ok(!items[2].hasAttribute('aria-current'))
})

test('navigation preserves labels, zero-badge policy, and guide identifiers', async () => {
  const { items } = await render({ navItemGuidePrefix: 'org' })
  assert.deepEqual(items.map(item => item.textContent), ['General', 'Members2', 'Requests0'])
  assert.deepEqual(items.map(item => item.getAttribute('data-guide')), ['org-general', 'org-members', 'org-requests'])
})

test('hidden dialogs and empty navigation groups expose no navigation items', async () => {
  const hidden = await render({ visible: false })
  assert.equal(hidden.items.length, 0)
  assert.equal(hidden.nodes.filter(node => node.getAttribute('role') === 'dialog').length, 0)
  assert.equal((await render({ navGroups: [] })).items.length, 0)
})

test('a custom navigation slot replaces the default items', async () => {
  const { items, nodes } = await render({}, {
    nav: () => vue.h('button', { type: 'button', id: 'custom-nav' }, 'Custom section'),
  })
  assert.equal(items.length, 0)
  assert.equal(nodes.filter(node => node.getAttribute('id') === 'custom-nav').length, 1)
})
