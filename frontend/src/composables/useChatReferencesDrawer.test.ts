import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import ts from 'typescript'
import { createRenderer, defineComponent, h } from 'vue'
import type { ChatReferencesDrawerContext } from './useChatReferencesDrawer.ts'

const require = createRequire(import.meta.url)
// The composable imports referenceSources through the @/ alias, which tsx
// does not resolve, so run it in a sandbox like the SFC tests do.
const compiled = ts.transpileModule(
  readFileSync(new URL('./useChatReferencesDrawer.ts', import.meta.url), 'utf8'),
  { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } },
).outputText
const exports: any = {}
runInNewContext(compiled, {
  exports,
  console,
  require(name: string) {
    if (name === 'vue') return require('vue')
    if (name === '@/utils/referenceSources') return require('../utils/referenceSources.ts')
    throw new Error(`Unexpected import: ${name}`)
  },
})
const { provideChatReferencesDrawer } = exports as typeof import('./useChatReferencesDrawer.ts')

type Host = { parent?: Host; children: Host[]; text?: string }

test('open carries the user question for chunk keyword highlighting', () => {
  let ctx!: ChatReferencesDrawerContext | null
  const node = (): Host => ({ children: [] })
  const renderer = createRenderer<Host, Host>({
    createElement: node,
    createText: (text: string) => ({ ...node(), text }),
    createComment: node,
    insert(child, parent) { child.parent = parent; parent.children.push(child) },
    remove(child) { const siblings = child.parent?.children; if (siblings) siblings.splice(siblings.indexOf(child), 1) },
    setElementText(el, text) { el.text = text },
    setText(el, text) { el.text = text },
    patchProp() {},
    parentNode: el => el.parent || null,
    nextSibling: () => null,
  })
  const refs = [{ id: 'chunk-1', knowledge_id: 'doc-1', knowledge_title: 'Policy', content: 'refund rules' }]
  const HostComponent = defineComponent({
    setup() {
      ctx = provideChatReferencesDrawer()
      return () => h('div')
    },
  })
  const app = renderer.createApp(HostComponent)
  const root = node()
  app.mount(root)
  assert.ok(ctx, 'drawer context is provided')
  ctx.open({ references: refs as never, query: '增值税 税率' })
  assert.equal(ctx.query.value, '增值税 税率')
  assert.equal(ctx.visible.value, true)
  // Opening without a question clears it, so stale keywords never leak
  // into another answer's references.
  ctx.open({ references: refs as never })
  assert.equal(ctx.query.value, '')
  app.unmount()
})
