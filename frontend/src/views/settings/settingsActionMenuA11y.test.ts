import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import { compileScript, parse } from '@vue/compiler-sfc'
import { Button, Icon } from 'tdesign-vue-next'
import ts from 'typescript'
import { createRenderer, createSSRApp, defineComponent, h, markRaw, nextTick, reactive } from 'vue'
import { renderToString } from 'vue/server-renderer'
import enModel from '../../i18n/locales/en-US/model'

const require = createRequire(import.meta.url)

type Host = {
  tag: string
  text: string
  props: Record<string, any>
  children: Host[]
  parent: Host | null
}

const Passthrough = defineComponent({
  inheritAttrs: false,
  setup(_props, { slots }) {
    return () => slots.default?.() ?? null
  },
})

const EmptyStub = defineComponent({
  inheritAttrs: false,
  setup() {
    return () => null
  },
})

const ButtonStub = defineComponent({
  setup(_props, { slots }) {
    return () => h('button', { type: 'button' }, [slots.icon?.(), slots.default?.()])
  },
})

const IconStub = defineComponent({
  props: { name: String },
  setup(props) {
    return () => h('svg', { 'data-icon': props.name })
  },
})

function resolveEnMessage(key: string): string {
  if (key === 'modelSettings.moreActions') return enModel.modelSettings.moreActions
  return key
}

async function mountView(
  relativePath: string,
  dependencies: Record<string, unknown>,
  props: Record<string, unknown> = {},
) {
  const filename = fileURLToPath(new URL(relativePath, import.meta.url))
  const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename })
  const compiled = ts.transpileModule(
    compileScript(descriptor, { id: 'settings-action-menu-a11y', inlineTemplate: true }).content,
    { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } },
  ).outputText

  const exports: any = {}
  runInNewContext(compiled, {
    exports,
    console,
    window: { setTimeout, clearTimeout },
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === 'vue-i18n') return { useI18n: () => ({ t: resolveEnMessage }) }
      if (name === 'tdesign-vue-next') return { MessagePlugin: {}, DialogPlugin: {} }
      if (name === 'tdesign-icons-vue-next') return { AddIcon: EmptyStub }
      if (name === '@/stores/auth') return { useAuthStore: () => ({ hasRole: () => true }) }
      if (name === '@/utils/assistantDataChange') return { useAssistantDataChange() {} }
      if (name === './providerLogos') return { providerLogo: () => null }
      if (name in dependencies) return dependencies[name]
      if (name.endsWith('.vue')) return { __esModule: true, default: EmptyStub }
      throw new Error(`Unexpected import in ${relativePath}: ${name}`)
    },
  })

  const node = (tag = '', text = ''): Host => markRaw({ tag, text, props: {}, children: [], parent: null })
  const renderer = createRenderer<Host, Host>({
    createElement: tag => node(tag),
    createText: text => node('#text', text),
    createComment: () => node('#comment'),
    insert(child, parent, anchor) {
      if (child.parent) child.parent.children.splice(child.parent.children.indexOf(child), 1)
      child.parent = parent
      const idx = anchor ? parent.children.indexOf(anchor) : -1
      if (idx < 0) parent.children.push(child)
      else parent.children.splice(idx, 0, child)
    },
    remove(child) {
      if (child.parent) child.parent.children.splice(child.parent.children.indexOf(child), 1)
      child.parent = null
    },
    setElementText(el, text) { el.text = text; el.children = [] },
    setText(el, text) { el.text = text },
    patchProp(el, key, _old, value) { el.props[key] = value },
    parentNode: el => el.parent,
    nextSibling: el => el.parent?.children[el.parent.children.indexOf(el) + 1] ?? null,
  })

  const app = renderer.createApp(exports.default, props)
  app.component('t-button', ButtonStub)
  app.component('t-icon', IconStub)
  for (const tag of ['t-dropdown', 't-loading', 't-tooltip', 't-tag']) {
    app.component(tag, Passthrough)
  }
  for (const tag of ['t-empty', 't-form', 't-input', 't-select', 't-option', 't-switch', 't-dropdown-menu', 't-dropdown-item', 't-popconfirm']) {
    app.component(tag, EmptyStub)
  }

  const root = node('root')
  app.mount(root)
  await new Promise<void>(resolve => setImmediate(resolve))
  await nextTick()

  const descendants = (el: Host): Host[] => [el, ...el.children.flatMap(descendants)]
  const textContent = (el: Host): string => el.text + el.children.map(textContent).join('')
  const findEllipsisButtons = () =>
    descendants(root).filter(
      el =>
        el.tag === 'button' &&
        !descendants(el).slice(1).some(child => child.tag === 'button') &&
        descendants(el).some(child => child.tag === 'svg' && child.props['data-icon'] === 'ellipsis'),
    )

  return {
    findEllipsisButtons,
    textContent,
    unmount: () => app.unmount(),
  }
}

const cases: Array<{
  name: string
  path: string
  dependencies: Record<string, unknown>
  props?: Record<string, unknown>
}> = [
  {
    name: 'VectorStoreSettings',
    path: './VectorStoreSettings.vue',
    dependencies: {
      '@/api/vector-store': {
        listVectorStores: async () => ({
          data: [{ id: 'vs-1', name: 'Prod Milvus', engine_type: 'milvus', source: 'user', connection_config: {} }],
        }),
        listVectorStoreTypes: async () => [],
      },
    },
  },
  {
    name: 'StorageBackendSettings',
    path: './StorageBackendSettings.vue',
    dependencies: {
      '@/api/storage-backend': {
        listStorageBackends: async () => ({
          data: [{ id: 'sb-1', name: 'Primary S3', provider: 's3', source: 'user', config: {} }],
          default_storage_backend_id: '',
        }),
        listStorageBackendTypes: async () => ({ data: ['s3'] }),
      },
    },
  },
  {
    name: 'WebSearchSettings',
    path: './WebSearchSettings.vue',
    dependencies: {
      '@/api/web-search-provider': {
        listWebSearchProviderTypes: async () => [],
      },
      '@/components/settings/useConfirmDelete': { useConfirmDelete: () => () => {} },
      '@/stores/chatResources': {
        useChatResourcesStore: () =>
          reactive({
            webSearchProviders: [{ id: 'ws-1', name: 'DuckDuckGo', provider: 'duckduckgo', is_default: true }],
            ensureWebSearchProviders: async () => {},
          }),
      },
    },
  },
  {
    name: 'DataSourceSettings',
    path: '../knowledge/settings/DataSourceSettings.vue',
    props: { kbId: 'kb-1' },
    dependencies: {
      '@/composables/useConnectorLabel': { useConnectorLabel: () => ({ connectorLabel: (type: string) => type }) },
      '@/utils/cronHumanize': { humanizeCron: () => 'Hourly', relativeTime: () => '1m ago' },
      '@/api/datasource': {
        listDataSources: async () => ({
          data: [{ id: 'ds-1', name: 'Docs Wiki', type: 'feishu', sync_mode: 'incremental', status: 'active', sync_schedule: '0 * * * *' }],
        }),
      },
    },
  },
]

for (const tc of cases) {
  test(`${tc.name}: icon-only action menu button exposes an accessible name`, async t => {
    const view = await mountView(tc.path, tc.dependencies, tc.props)
    t.after(view.unmount)

    const buttons = view.findEllipsisButtons()
    assert.equal(buttons.length, 1, `expected one ellipsis action button in ${tc.name}`)
    assert.equal(view.textContent(buttons[0]!).trim(), '', 'ellipsis trigger is icon-only')
    assert.equal(buttons[0]!.props['aria-label'], 'More actions')
  })
}

test('TDesign icon-only button forwards aria-label to the native button element', async () => {
  const defaultSlot = await renderToString(
    createSSRApp({
      render: () =>
        h(
          Button,
          { variant: 'text', shape: 'square', size: 'small', 'aria-label': enModel.modelSettings.moreActions },
          () => h(Icon, { name: 'ellipsis' }),
        ),
    }),
  )
  const iconSlot = await renderToString(
    createSSRApp({
      render: () =>
        h(
          Button,
          { variant: 'text', shape: 'square', size: 'small', 'aria-label': enModel.modelSettings.moreActions },
          { icon: () => h(Icon, { name: 'ellipsis' }) },
        ),
    }),
  )
  assert.match(defaultSlot, /<button\b[^>]*aria-label="More actions"/)
  assert.match(iconSlot, /<button\b[^>]*aria-label="More actions"/)
})
