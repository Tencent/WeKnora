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
import * as uploadImageParser from '../../../utils/uploadImageParser'

const require = createRequire(import.meta.url)
const filename = fileURLToPath(new URL('./UploadConfirmDialog.vue', import.meta.url))
const { descriptor } = parse(readFileSync(filename, 'utf8'), { filename })
const script = compileScript(descriptor, { id: 'upload-image-vector-test' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')
const compiled = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText

function fixture(kbInfo: any, props: Record<string, unknown> = {}) {
  const exports: any = {}
  const warnings: string[] = []
  const confirmed: any[] = []
  runInNewContext(compiled, {
    exports, console, URL,
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key, te: () => false }) }
      if (name === '@/stores/chatResources') return { useChatResourcesStore: () => ({}) }
      if (name === '@/stores/editorResources') return { useEditorResourcesStore: () => ({}) }
      if (name === '@/stores/ui') return { useUIStore: () => ({}) }
      if (name === '@/api/knowledge-base') return { mergeImageActions: () => ({ ocr: { on: [] } }) }
      if (name === '@/utils/imageProcessingConfig') return imageProcessingConfig
      if (name === '@/utils/uploadImageParser') return uploadImageParser
      if (name === 'tdesign-vue-next') return { MessagePlugin: { warning: (message: string) => warnings.push(message) } }
      return { default: {} }
    },
    document: { querySelector: () => null },
  })
  exports.default.render = () => null
  const renderer = createRenderer<any, any>({
    createElement: () => ({}), createText: () => ({}), createComment: () => ({}),
    insert() {}, remove() {}, setElementText() {}, setText() {}, patchProp() {},
    parentNode: () => null, nextSibling: () => null,
  })
  let vm: any
  const app = renderer.createApp({ setup: () => () => h(exports.default, {
    visible: false, kbInfo, ...props, ref: (value: any) => { vm = value },
    onConfirm: (value: any) => confirmed.push(value),
  }) })
  app.mount({})
  vm.initFromKbInfo(kbInfo)
  return { vm, warnings, confirmed, dispose: () => app.unmount() }
}

const nativeImageRule = { file_types: ['png', 'jpg', 'jpeg'], engine: 'unlimited_ocr' }

test('OCR-only image uploads confirm without enabling multimodal enrichment', () => {
  const f = fixture({ chunking_config: { parser_engine_rules: [nativeImageRule] } })
  try {
    f.vm.localFiles = [new File(['png'], 'scan.PNG'), new File(['jpg'], 'scan.jpeg')]
    assert.equal(f.vm.hasImages, true)
    assert.equal(f.vm.canConfirm, true)
    assert.equal(f.vm.issueSectionKeys.has('multimodal'), false)
    assert.equal(f.vm.validateBeforeConfirm(), true)
    assert.equal(f.vm.uiState.multimodalConfig.enabled, false)
    f.vm.handleConfirm()
    assert.equal(f.confirmed.length, 1)
    const config = f.confirmed[0].processConfig
    assert.equal(config.enable_multimodel, false)
    assert.equal(config.vlm_config.enabled, false)
    assert.equal(config.image_attrs_enabled, false)
    assert.equal(config.image_vector_enabled, false)
    assert.equal('image_pipeline' in config, false)
    assert.equal(f.warnings.length, 0)
  } finally { f.dispose() }
})

test('current edited parser rules control the prerequisites instead of saved KB rules', () => {
  const f = fixture({ chunking_config: { parser_engine_rules: [nativeImageRule] } })
  try {
    f.vm.localFiles = [new File(['png'], 'scan.png')]
    assert.equal(f.vm.canConfirm, true)
    f.vm.handleParserEngineRulesUpdate([{ file_types: ['png'], engine: 'builtin' }])
    assert.equal(f.vm.canConfirm, false)
    f.vm.handleParserEngineRulesUpdate([nativeImageRule])
    assert.equal(f.vm.canConfirm, true)
    f.vm.applyOverridesToState({ parser_engine_rules: [] })
    assert.equal(f.vm.canConfirm, false)
  } finally { f.dispose() }
})

test('the first effective image rule controls the upload gate', () => {
  const builtin = { file_types: [' .PNG '], engine: 'builtin' }
  const f = fixture({ chunking_config: { parser_engine_rules: [builtin, nativeImageRule] } })
  try {
    f.vm.localFiles = [new File(['png'], 'scan.png')]
    assert.equal(f.vm.canConfirm, false)
    f.vm.handleParserEngineRulesUpdate([nativeImageRule, builtin])
    assert.equal(f.vm.canConfirm, true)
  } finally { f.dispose() }
})

test('explicitly enabled multimodal enrichment still requires its selected VLM', () => {
  const f = fixture({ chunking_config: { parser_engine_rules: [nativeImageRule] }, vlm_config: { enabled: true } })
  try {
    f.vm.localFiles = [new File(['png'], 'scan.png')]
    assert.equal(f.vm.canConfirm, false)
    assert.equal(f.vm.issueSectionKeys.has('multimodal'), true)
    assert.equal(f.vm.validateBeforeConfirm(), false)
  } finally { f.dispose() }
})

for (const files of [['scan.png', 'photo.gif'], ['photo.webp'], ['scan.png', 'photo.jpg']]) {
  test(`${files.join('+')} preserves VLM requirements when not all image rules select OCR`, () => {
    const f = fixture({ chunking_config: { parser_engine_rules: [{ file_types: ['png'], engine: 'unlimited_ocr' }] } })
    try {
      f.vm.localFiles = files.map(name => new File(['image'], name))
      assert.equal(f.vm.canConfirm, false)
      assert.equal(f.vm.issueSectionKeys.has('multimodal'), true)
      assert.equal(f.vm.validateBeforeConfirm(), false)
      assert.equal(f.vm.uiState.multimodalConfig.enabled, true)
    } finally { f.dispose() }
  })
}

test('manual embedded images still need VLM even when image rules select OCR', () => {
  const f = fixture({ chunking_config: { parser_engine_rules: [nativeImageRule] } }, {
    mode: 'manual', manualPreview: { content: '![scan](https://example.com/scan.png)' },
  })
  try {
    assert.equal(f.vm.hasImages, true)
    assert.equal(f.vm.canConfirm, false)
    assert.equal(f.vm.validateBeforeConfirm(), false)
  } finally { f.dispose() }
})

test('reparse applies document parser overrides before checking image prerequisites', () => {
  const f = fixture({}, { mode: 'reparse', reparsePreview: { fileType: 'jpeg' } })
  try {
    assert.equal(f.vm.canConfirm, false)
    f.vm.applyOverridesToState({ parser_engine_rules: [nativeImageRule] })
    assert.equal(f.vm.canConfirm, true)
    f.vm.applyOverridesToState({ parser_engine_rules: [] })
    assert.equal(f.vm.canConfirm, false)
  } finally { f.dispose() }
})

test('image file URLs use their explicit OCR rule without turning multimodal on', () => {
  const f = fixture({ chunking_config: { parser_engine_rules: [nativeImageRule] } })
  try {
    f.vm.localUrls = ['https://example.com/scan.png']
    assert.equal(f.vm.hasImages, true)
    assert.equal(f.vm.canConfirm, true)
    assert.equal(f.vm.validateBeforeConfirm(), true)
    assert.equal(f.vm.uiState.multimodalConfig.enabled, false)
  } finally { f.dispose() }
})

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
        assert.equal(result.image_pipeline, imageProcessingConfig.normalizeImagePipelineId(pipelineId))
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
        assert.equal(result.image_pipeline, pipeline)
        assert.deepEqual(result.image_pipeline_params ?? {}, kbPipeline === pipeline ? params : {})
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
      assert.deepEqual(JSON.parse(JSON.stringify(f.vm.buildProcessOverrides().image_pipeline_params)), params)
    }
  } finally { f.dispose() }
})
