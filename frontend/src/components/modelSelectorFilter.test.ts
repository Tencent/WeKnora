import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'

import type { ModelConfig } from '@/api/model'

import { filterModelsByType } from './modelSelectorFilter.ts'
import { createCachedResource } from '../stores/resourceCache'
import { fixture, flush } from '../test-utils/vueFixture'
import { isDefaultModelForType } from '../utils/modelDefaults'
import * as contextWindow from '../utils/contextWindow'

const selectorSource = readFileSync(new URL('./ModelSelector.vue', import.meta.url), 'utf8')
const kbEditorSource = readFileSync(new URL('../views/knowledge/KnowledgeBaseEditorModal.vue', import.meta.url), 'utf8')
const agentEditorSource = readFileSync(new URL('../views/agent/AgentEditorModal.vue', import.meta.url), 'utf8')
const modelSettingsSource = readFileSync(new URL('../views/settings/ModelSettings.vue', import.meta.url), 'utf8')

function model(overrides: Partial<ModelConfig> & Pick<ModelConfig, 'id' | 'type'>): ModelConfig {
  return {
    name: overrides.name ?? overrides.id!,
    source: 'remote',
    parameters: {},
    ...overrides,
  }
}

const fixtures: ModelConfig[] = [
  model({ id: 'vllm-1', name: 'MiniMax-M3', display_name: 'MiniMax M3', type: 'VLLM' }),
  model({ id: 'chat-vision', name: 'MiniMax-M3', display_name: 'MiniMax M3', type: 'KnowledgeQA', parameters: { supports_vision: true } }),
  model({ id: 'chat-text', type: 'KnowledgeQA' }),
  model({ id: 'embed-vision', type: 'Embedding', parameters: { supports_vision: true } }),
  model({ id: 'embed-1', type: 'Embedding' }),
]

test('VLLM selector includes native VLLM and vision-capable chat models', () => {
  const ids = filterModelsByType(fixtures, 'VLLM').map((m) => m.id)
  assert.deepEqual(ids, ['vllm-1', 'chat-vision'])
})

test('VLLM selector keeps the standard model-name presentation without type suffixes', () => {
  assert.match(selectorSource, /:label="modelDisplayName\(model\)"/)
  assert.doesNotMatch(selectorSource, /modelOptionTypeLabel|modelOptionLabel|vlmOptionType/)
})

test('VLM selection, knowledge-base and agent saves, and deletion preserve the selected model ID', () => {
  assert.match(selectorSource, /:key="model\.id"[\s\S]*:value="model\.id"/)
  assert.match(selectorSource, /emit\('update:selectedModelId', value \|\| ''\)/)
  assert.match(kbEditorSource, /handleMultimodalVLLMChange[\s\S]*vllmModelId = modelId/)
  assert.match(kbEditorSource, /vlm_config = \{[\s\S]*model_id:[\s\S]*vllmModelId/)
  assert.match(agentEditorSource, /model-type="VLLM"[\s\S]*formData\.config\.vlm_model_id[\s\S]*formData\.config\.vlm_model_id = val/)
  assert.match(agentEditorSource, /const payload = \{ \.\.\.formData\.value, config: serializeAgentPrompts/)
  assert.match(agentEditorSource, /updateAgent\(formData\.value\.id, payload\)/)
  assert.match(modelSettingsSource, /@confirm="deleteModel\(model\._modelType, model\.id\)"/)
  assert.match(modelSettingsSource, /allModels\.value\.find\(m => m\.id === modelId\)/)
  assert.match(modelSettingsSource, /await deleteModelAPI\(modelId\)/)
})

test('VLLM selector excludes non-vision chat and other types even with supports_vision', () => {
  const ids = filterModelsByType(fixtures, 'VLLM')
  assert.ok(!ids.some((m) => m.id === 'chat-text'))
  assert.ok(!ids.some((m) => m.id === 'embed-vision'))
})

test('non-VLLM selectors still filter strictly by type', () => {
  const ids = filterModelsByType(fixtures, 'KnowledgeQA').map((m) => m.id)
  assert.deepEqual(ids, ['chat-vision', 'chat-text'])
})

type SelectorState = {
  models: ModelConfig[]
  selectedModel: ModelConfig | null | undefined
  loading: boolean
  refresh: () => Promise<void>
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

function selectorFixture(t: TestContext, providedModels?: ModelConfig[]) {
  t.mock.method(console, 'error', () => {})
  const f = fixture(t)
  const requests: ReturnType<typeof deferred<ModelConfig[]>>[] = []
  const errors: string[] = []
  const snapshot = vue.reactive({ allModels: [...fixtures] })
  // Use the production cache: failed refreshes retain the previous snapshot.
  const resource = createCachedResource<ModelConfig[]>(() => {
    const request = deferred<ModelConfig[]>()
    requests.push(request)
    return request.promise
  }, models => { snapshot.allModels = models })
  resource.markLoaded()
  const chatResources = { get allModels() { return snapshot.allModels }, ensureModels: () => resource.ensure() }
  const script = compileScript(parse(selectorSource).descriptor, { id: 'model-selector-snapshot-test' }).content
    .replace(/__expose\(\{\s*refresh: loadModels\s*\}\)/, '')
    .replace('return __returned__', '__expose({ ...__returned__, refresh: loadModels }); return __returned__')
  const compiled = f.evaluate(script, {
    vue,
    '@/stores/chatResources': { useChatResourcesStore: () => chatResources },
    'tdesign-vue-next': { MessagePlugin: { error: (message: string) => errors.push(message) } },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    './modelSelectorFilter': { filterModelsByType },
    '@/utils/modelDefaults': { isDefaultModelForType },
    '@/utils/contextWindow': contextWindow,
  })
  compiled.default.render = () => null
  const props = vue.reactive({
    modelType: 'Embedding' as ModelConfig['type'], selectedModelId: 'embed-1',
    allModels: providedModels,
  })
  let state!: SelectorState
  f.mount({ setup: () => () => vue.h(compiled.default, {
    ...props,
    ref: (value: unknown) => { if (value) state = value as SelectorState },
  }) })
  return {
    state, props, snapshot, requests, errors,
    ids: () => Array.from(state.models, row => row.id),
    succeed: async (index: number, models: ModelConfig[]) => { requests[index]!.resolve(models); await flush() },
    fail: async (index: number) => { requests[index]!.reject(new Error('temporary model list failure')); await flush() },
  }
}

test('a failed selector refresh preserves the cached options and selected-model presentation', async t => {
  const h = selectorFixture(t)
  assert.equal(h.state.loading, true)
  assert.deepEqual(h.ids(), ['embed-vision', 'embed-1'])
  await h.fail(0)
  assert.deepEqual(h.ids(), ['embed-vision', 'embed-1'])
  assert.equal(h.state.selectedModel?.id, 'embed-1')
  assert.equal(h.snapshot.allModels.length, fixtures.length)
  assert.equal(h.state.loading, false)
  assert.deepEqual(h.errors, ['model.loadFailed'])
})

for (const outcome of ['success', 'failure']) {
  for (const empty of [false, true]) {
    test(`explicit ${empty ? 'empty ' : ''}parent models stay authoritative after an earlier refresh ${outcome}`, async t => {
      const h = selectorFixture(t)
      h.props.allModels = empty ? [] : [model({ id: 'parent-embedding', type: 'Embedding' })]
      h.props.selectedModelId = empty ? '' : 'parent-embedding'
      await flush()
      const expected = empty ? [] : ['parent-embedding']
      assert.deepEqual(h.ids(), expected)
      if (outcome === 'success') await h.succeed(0, [model({ id: 'store-embedding', type: 'Embedding' })])
      else await h.fail(0)
      assert.deepEqual(h.ids(), expected)
      assert.equal(h.state.selectedModel?.id ?? null, empty ? null : 'parent-embedding')
      assert.equal(h.state.loading, false)
      assert.equal(h.errors.length, outcome === 'failure' ? 1 : 0)
      await h.state.refresh()
      assert.equal(h.requests.length, 1, 'provided models must not start another store refresh')
    })
  }
}

test('normal refresh, type changes, and a genuine empty result still follow the current store', async t => {
  const h = selectorFixture(t)
  h.props.modelType = 'VLLM'
  h.props.selectedModelId = 'chat-vision'
  await flush()
  await h.succeed(0, fixtures)
  assert.deepEqual(h.ids(), ['vllm-1', 'chat-vision'])
  assert.equal(h.state.selectedModel?.id, 'chat-vision')
  const refresh = h.state.refresh()
  await h.succeed(1, [])
  await refresh
  assert.deepEqual(h.ids(), [])
  assert.equal(h.state.selectedModel, undefined)
  assert.equal(h.snapshot.allModels.length, 0)
  assert.deepEqual(h.errors, [])
})

test('an explicit source avoids fetching and hands back to the store when omitted', async t => {
  const h = selectorFixture(t, [model({ id: 'parent-embedding', type: 'Embedding' })])
  assert.deepEqual(h.ids(), ['parent-embedding'])
  assert.equal(h.requests.length, 0)
  h.snapshot.allModels = [model({ id: 'store-embedding', type: 'Embedding' })]
  await flush()
  assert.deepEqual(h.ids(), ['parent-embedding'])
  h.props.allModels = undefined
  h.props.selectedModelId = 'store-embedding'
  await flush()
  assert.deepEqual(h.ids(), ['store-embedding'])
  assert.equal(h.state.selectedModel?.id, 'store-embedding')
})
