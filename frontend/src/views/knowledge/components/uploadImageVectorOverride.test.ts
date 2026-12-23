import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import test from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import ts from 'typescript'
import { createRenderer, h } from 'vue'
import * as imageProcessingConfig from '../../../utils/imageProcessingConfig'

const require = createRequire(import.meta.url)
const filename = fileURLToPath(new URL('./UploadConfirmDialog.vue', import.meta.url))
const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename })
const script = compileScript(descriptor, { id: 'upload-image-vector-test' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const compiled = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

function fixture(kbInfo: any, props = {}) {
  const exports: any = {}
  runInNewContext(compiled, {
    exports, console,
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key, te: () => false }) }
      if (name === '@/stores/chatResources') return { useChatResourcesStore: () => ({}) }
      if (name === '@/stores/editorResources') return { useEditorResourcesStore: () => ({}) }
      if (name === '@/stores/auth') return { useAuthStore: () => ({ user: { id: 'owner' } }) }
      if (name === '@/stores/ui') return { useUIStore: () => ({}) }
      if (name === '@/api/knowledge-base') return { mergeImageActions: () => ({ ocr: { on: [] } }) }
      if (name === '@/utils/imageProcessingConfig') return imageProcessingConfig
      return { default: {} }
    },
  })
  exports.default.render = () => null
  const renderer = createRenderer<any, any>({
    createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
    insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
    parentNode: () => null, nextSibling: () => null,
  })
  let vm: any
  const results: any[] = []
  const app = renderer.createApp({ setup: () => () => h(exports.default, {
    visible: false, kbInfo, ...props,
    ref: (value: any) => { vm = value },
    onConfirm: (value: any) => results.push(value),
  }) })
  app.mount({})
  vm.initFromKbInfo(kbInfo)
  return { vm, results, dispose: () => app.unmount() }
}

for (const enabled of [false, true]) {
  test(`upload inherits ${enabled} and submits the explicit opposite without changing the KB`, () => {
    const kb = { embedding_model_id: 'shared-embedding', image_processing_config: { image_vector_enabled: enabled } }
    const f = fixture(kb)
    try {
      assert.equal(f.vm.uiState.imageVectorEnabled, enabled)
      f.vm.uiState.imageVectorEnabled = !enabled
      const payload = JSON.parse(JSON.stringify(f.vm.buildProcessOverrides()))
      assert.equal(payload.image_vector_enabled, !enabled)
      assert.equal(kb.image_processing_config.image_vector_enabled, enabled)
      assert.equal('embedding_model_id' in payload, false)
    } finally { f.dispose() }
  })
  test(`reparse restores an explicit ${enabled} over the KB default`, () => {
    const f = fixture({ image_processing_config: { image_vector_enabled: !enabled } })
    try {
      f.vm.applyOverridesToState({ image_vector_enabled: enabled })
      assert.equal(f.vm.uiState.imageVectorEnabled, enabled)
      assert.equal(f.vm.buildProcessOverrides().image_vector_enabled, enabled)
    } finally { f.dispose() }
  })
}

test('old documents inherit the KB value and old KBs default off', () => {
  const f = fixture({ image_processing_config: { image_vector_enabled: true } })
  try {
    f.vm.applyOverridesToState({ summary_enabled: false })
    assert.equal(f.vm.uiState.imageVectorEnabled, true)
    f.vm.initFromKbInfo({})
    assert.equal(f.vm.uiState.imageVectorEnabled, false)
  } finally { f.dispose() }
})

test('image capability warning uses the KB embedding model and tolerates shared models absent from the list', () => {
  const f = fixture({ embedding_model_id: 'embedding' })
  try {
    assert.equal(f.vm.embeddingTakesImages, true)
    f.vm.allModels = [{ id: 'embedding', capabilities: { input: ['text'] } }]
    assert.equal(f.vm.embeddingTakesImages, false)
    f.vm.allModels = [{ id: 'embedding', capabilities: { input: ['text', 'image'] } }]
    assert.equal(f.vm.embeddingTakesImages, true)
  } finally { f.dispose() }
})

for (const pipelineId of ['default', 'smartocr', 'caption_ocr', 'ob_cap_ocr']) {
  for (const params of [undefined, {}, { 'default.caption.thinking_enabled': false }]) {
    test(`reparse replaces KB parameters with document ${pipelineId} parameters ${JSON.stringify(params)}`, () => {
      const kb = {
        vlm_config: { enabled: true, model_id: 'vlm' },
        image_processing_config: { image_pipeline: 'default', image_pipeline_params: { 'default.caption_enabled': false, 'default.caption.thinking_enabled': true } },
      }
      const f = fixture(kb)
      try {
        f.vm.applyOverridesToState({ image_pipeline: pipelineId, image_pipeline_params: params })
        const result = JSON.parse(JSON.stringify(f.vm.buildProcessOverrides()))
        assert.equal(f.vm.uiState.imagePipeline, imageProcessingConfig.normalizeImagePipelineId(pipelineId))
        assert.equal(result.image_pipeline, pipelineId)
        assert.deepEqual(result.image_pipeline_params ?? {}, params ?? {})
        assert.deepEqual(kb.image_processing_config.image_pipeline_params, { 'default.caption_enabled': false, 'default.caption.thinking_enabled': true })
      } finally { f.dispose() }
    })
  }
}

for (const kbPipeline of ['default', 'smartocr']) {
  for (const attrsEnabled of [false, true]) {
    test(`legacy reparse override ${attrsEnabled} only retains parameters from ${kbPipeline} when the pipeline matches`, () => {
      const params = { 'default.caption.thinking_enabled': true }
      const f = fixture({
        vlm_config: { enabled: true, model_id: 'vlm' },
        image_processing_config: { image_pipeline: kbPipeline, image_pipeline_params: params },
      })
      try {
        f.vm.applyOverridesToState({ image_attrs_enabled: attrsEnabled })
        const result = JSON.parse(JSON.stringify(f.vm.buildProcessOverrides()))
        const pipeline = attrsEnabled ? 'smartocr' : 'default'
        assert.equal(f.vm.uiState.imagePipeline, pipeline)
        assert.deepEqual(JSON.parse(JSON.stringify(f.vm.uiState.imagePipelineParams)), kbPipeline === pipeline ? params : {})
        assert.deepEqual(result, { image_attrs_enabled: attrsEnabled })
      } finally { f.dispose() }
    })
  }
}

test('reparse inherits KB parameters when the document has no pipeline selection', () => {
  const params = { 'default.caption_enabled': false }
  const f = fixture({
    vlm_config: { enabled: true, model_id: 'vlm' },
    image_processing_config: { image_pipeline: 'default', image_pipeline_params: params },
  })
  try {
    for (const overrides of [undefined, { summary_enabled: false }, { image_pipeline_params: { 'default.caption_enabled': true } }]) {
      f.vm.applyOverridesToState(overrides)
      assert.deepEqual(JSON.parse(JSON.stringify(f.vm.uiState.imagePipelineParams)), params)
      assert.equal(f.vm.buildProcessOverrides().image_pipeline, undefined)
    }
  } finally { f.dispose() }
})

const asJSON = (value: unknown) => JSON.parse(JSON.stringify(value))

test('reparse distinguishes omission, explicit reset and edits after reset', () => {
  const f = fixture({ chunking_config: { chunk_size: 960 } }, {
    mode: 'reparse', reparsePreview: { knowledgeId: 'doc', fileName: '说明书.pdf', fileType: 'pdf' },
  })
  try {
    f.vm.applyOverridesToState({ summary_enabled: false, chunking_config: { chunk_size: 700 } })
    f.vm.handleConfirm()
    assert.equal(f.results[0].processConfig, undefined)
    f.vm.resetProcessSettings()
    assert.equal(f.vm.uiState.chunkingConfig.chunkSize, 960)
    assert.equal(f.vm.uiState.summaryEnabled, true)
    assert.equal(f.vm.uiState.questionGenerationConfig.enabled, false)
    f.vm.handleConfirm()
    assert.deepEqual(asJSON(f.results[1].processConfig), {})
    f.vm.uiState.chunkingConfig.chunkOverlap = 0
    f.vm.handleConfirm()
    assert.deepEqual(asJSON(f.results[2].processConfig), { chunking_config: { chunk_overlap: 0 } })
  } finally { f.dispose() }
})

test('only changed controls are saved, including explicit false, zero and empty rules', () => {
  const kb = {
    chunking_config: {
      chunk_size: 1024, enable_parent_child: true, token_limit: 64,
      parser_engine_rules: [{ file_types: ['pdf'], engine: 'builtin' }],
    },
    question_generation_config: { enabled: true, question_count: 5 },
    vlm_config: { enabled: true, model_id: '当前模型' },
    image_processing_config: { image_pipeline: 'default', image_pipeline_params: { 'default.caption_enabled': true } },
  }
  const f = fixture(kb)
  try {
    assert.deepEqual(asJSON(f.vm.buildProcessOverrides()), {})
    const state = f.vm.uiState
    state.chunkingConfig.parserEngineRules.splice(0)
    state.chunkingConfig.tokenLimit = 0
    state.chunkingConfig.enableParentChild = false
    state.multimodalConfig.customInstructions = '只描述图表'
    state.questionGenerationConfig.enabled = false
    assert.deepEqual(asJSON(f.vm.buildProcessOverrides()), {
      chunking_config: { token_limit: 0, enable_parent_child: false }, parser_engine_rules: [],
      vlm_config: { custom_instructions: '只描述图表' }, question_generation_config: { enabled: false },
    })
    assert.equal(kb.chunking_config.parser_engine_rules.length, 1)
    state.imagePipelineParams['default.caption_enabled'] = false
    const result = asJSON(f.vm.buildProcessOverrides())
    assert.equal(result.image_pipeline, 'default')
    assert.deepEqual(result.image_pipeline_params, { 'default.caption_enabled': false })
    assert.equal(kb.image_processing_config.image_pipeline_params['default.caption_enabled'], true)
  } finally { f.dispose() }
})

test('a reparse edit preserves API-only options and removes reverted nested parser choices', () => {
  const f = fixture({ chunking_config: { parser_engine_rules: [] } })
  try {
    f.vm.applyOverridesToState({
      chunking_config: { parser_engine_rules: [{ file_types: ['md'], engine: 'old' }] },
      question_generation_config: { model_id: 'custom' },
      parser_engine_overrides: { pdf_force_scanned: 'true', mineru_language: 'zh' },
    })
    f.vm.handleParserEngineRulesUpdate([])
    f.vm.uiState.pdfForceScanned = false
    f.vm.uiState.questionGenerationConfig.enabled = true
    assert.deepEqual(asJSON(f.vm.buildProcessOverrides()), {
      question_generation_config: { model_id: 'custom', enabled: true },
      parser_engine_overrides: { mineru_language: 'zh' },
    })
  } finally { f.dispose() }
})

test('inline VLM and legacy chunk strategy match the server without copying a connection', () => {
  const f = fixture({
    vlm_config: { model_name: 'vision', base_url: 'https://example.com', enabled: false },
    chunking_config: { chunk_size: 0, chunk_overlap: 0 },
  }, { mode: 'reparse', reparsePreview: { knowledgeId: 'doc', fileName: '示例.png', fileType: 'png' } })
  try {
    assert.equal(f.vm.uiState.multimodalConfig.enabled, true)
    assert.equal(f.vm.canConfirm, true)
    assert.equal(f.vm.uiState.chunkingConfig.strategy, 'legacy')
    assert.equal(f.vm.uiState.chunkingConfig.chunkOverlap, 80)
    f.vm.uiState.chunkingConfig.strategy = 'auto'
    assert.deepEqual(asJSON(f.vm.buildProcessOverrides()), { chunking_config: { strategy: 'auto' } })
  } finally { f.dispose() }
})

test('a configured chunk size keeps an explicit zero overlap', () => {
  const f = fixture({ chunking_config: { chunk_size: 800, chunk_overlap: 0 } })
  try {
    assert.equal(f.vm.uiState.chunkingConfig.chunkOverlap, 0)
    assert.deepEqual(asJSON(f.vm.buildProcessOverrides()), {})
  } finally { f.dispose() }
})

test('document legacy inline VLM allows reparse confirmation and clears stale fields when switching to a registered model', () => {
  const inlineOverride = {
    enable_multimodel: true,
    vlm_config: {
      enabled: true,
      model_name: 'legacy-vision',
      base_url: 'https://legacy.example.com',
      interface_type: 'openai',
    },
  }
  const f = fixture({ vlm_config: { enabled: false } }, {
    mode: 'reparse', reparsePreview: { knowledgeId: 'doc', fileName: '图谱.png', fileType: 'png' },
  })
  try {
    f.vm.applyOverridesToState(inlineOverride)
    assert.equal(f.vm.canConfirm, true)
    f.vm.uiState.summaryEnabled = false
    assert.deepEqual(asJSON(f.vm.buildProcessOverrides()), {
      summary_enabled: false,
      ...inlineOverride,
    })
    f.vm.handleMultimodalVLLMChange('vlm-registered')
    assert.deepEqual(asJSON(f.vm.buildProcessOverrides()), {
      summary_enabled: false,
      enable_multimodel: true,
      vlm_config: { enabled: true, model_id: 'vlm-registered' },
    })
  } finally { f.dispose() }

  // Explicit empty model_id alongside a valid inline endpoint must also allow confirmation.
  const fEmpty = fixture({ vlm_config: { enabled: false } }, {
    mode: 'reparse', reparsePreview: { knowledgeId: 'doc', fileName: '图谱.png', fileType: 'png' },
  })
  try {
    fEmpty.vm.applyOverridesToState({
      enable_multimodel: true,
      vlm_config: {
        enabled: true,
        model_id: '',
        model_name: 'legacy-vision',
        base_url: 'https://legacy.example.com',
        interface_type: 'openai',
      },
    })
    assert.equal(fEmpty.vm.canConfirm, true)
  } finally { fEmpty.dispose() }

  // Switching a doc's inline VLM back to the KB's registered model drops stale inline fields.
  const f2 = fixture({ vlm_config: { enabled: true, model_id: 'kb-vlm' } }, {
    mode: 'reparse', reparsePreview: { knowledgeId: 'doc', fileName: '图谱.png', fileType: 'png' },
  })
  try {
    f2.vm.applyOverridesToState({
      vlm_config: { model_name: 'legacy-vision', base_url: 'https://legacy.example.com', interface_type: 'openai' },
    })
    assert.equal(f2.vm.uiState.multimodalConfig.vllmModelId, '')
    assert.equal(f2.vm.canConfirm, true)
    f2.vm.handleMultimodalVLLMChange('kb-vlm')
    assert.deepEqual(asJSON(f2.vm.buildProcessOverrides()), {})
  } finally { f2.dispose() }
})
