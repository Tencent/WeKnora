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

function fixture(kbInfo: any, props: Record<string, unknown> = {}) {
  const exports: any = {}
  runInNewContext(compiled, {
    exports, console,
    require(name: string) {
      if (name === 'vue') return require('vue')
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key, te: () => false }) }
      if (name === '@/stores/chatResources') return { useChatResourcesStore: () => ({}) }
      if (name === '@/stores/editorResources') return { useEditorResourcesStore: () => ({}) }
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
  const app = renderer.createApp({ setup: () => () => h(exports.default, { visible: false, kbInfo, ...props, ref: (value: any) => { vm = value } }) })
  app.mount({})
  vm.initFromKbInfo(kbInfo)
  return { vm, dispose: () => app.unmount() }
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

test('重新解析在知识库与文档设置之间切换并隔离本次编辑', () => {
  const kb = { chunking_config: { child_chunk_size: 512 } }
  const f = fixture(kb, { mode: 'reparse', reparsePreview: { processOverrides: { chunking_config: { child_chunk_size: 256 } } } })
  try {
    assert.equal(f.vm.reparseSource, 'kb')
    assert.equal(f.vm.buildProcessOverrides().chunking_config.child_chunk_size, 512)
    f.vm.setReparseSource('previous')
    assert.equal(f.vm.buildProcessOverrides().chunking_config.child_chunk_size, 256)
    f.vm.uiState.chunkingConfig.childChunkSize = 768
    assert.equal(f.vm.buildProcessOverrides().chunking_config.child_chunk_size, 768)
    assert.equal(kb.chunking_config.child_chunk_size, 512)
    f.vm.setReparseSource('kb')
    assert.equal(f.vm.buildProcessOverrides().chunking_config.child_chunk_size, 512)
  } finally { f.dispose() }
})

test('批量保留每篇设置时确认结果省略 processConfig', () => {
  const results: any[] = []
  const f = fixture({}, { mode: 'reparse', reparsePreview: { batch: { count: 2, skipped: 1, fileTypes: ['pdf', 'md'] } },
    onConfirm: (value: unknown) => results.push(value) })
  try {
    assert.equal(f.vm.hasPdf, false, '混选文档时不能向所有文件统一强制 PDF 扫描')
    f.vm.setReparseSource('each')
    assert.equal(f.vm.canConfirm, true)
    f.vm.handleConfirm()
    assert.equal(results.length, 1)
    assert.equal('processConfig' in results[0], false)
  } finally { f.dispose() }
})
