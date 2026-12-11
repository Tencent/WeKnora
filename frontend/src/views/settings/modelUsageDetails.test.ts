import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

const source = readFileSync(new URL('./ModelSettings.vue', import.meta.url), 'utf8')
const agentListSource = readFileSync(new URL('../agent/AgentList.vue', import.meta.url), 'utf8')
const knowledgeBaseEditorSource = readFileSync(
  new URL('../knowledge/KnowledgeBaseEditorModal.vue', import.meta.url),
  'utf8',
)
const agentEditorSource = readFileSync(new URL('../agent/AgentEditorModal.vue', import.meta.url), 'utf8')

test('model deletion renders structured usage groups and localized fallback errors', () => {
  assert.match(source, /error instanceof ModelInUseError/)
  assert.match(source, /usageConflict\.knowledge_bases/)
  assert.match(source, /usageConflict\.agents/)
  assert.match(source, /usageConflict\.long_term_memory\.bindings/)
  assert.match(source, /MessagePlugin\.error\(error\.message \|\| t\('modelSettings\.toasts\.deleteFailed'\)\)/)
})

test('referenced knowledge bases and agents open their relevant configuration pages', () => {
  assert.match(source, /openUsageResource\('knowledge_base', resource\.id, resource\.bindings\)/)
  assert.match(source, /openUsageResource\('agent', resource\.id, resource\.bindings\)/)
  assert.match(source, /uiStore\.closeKBEditor\(\)/)
  assert.match(source, /uiStore\.closeSettings\(\)/)
  assert.match(source, /await nextTick\(\)/)
  assert.match(
    source,
    /const routeName = router\.currentRoute\.value\.name[\s\S]*canFocusExistingKnowledgeBase[\s\S]*KNOWLEDGE_BASE_EDITOR_HOST_ROUTES\.has\(routeName\)[\s\S]*focusKbEditorSection\(knowledgeBaseSection\)/,
  )
  assert.match(source, /await router\.push\(modelUsageResourceRoute\(kind, id, bindings\)\)/)
  assert.match(source, /uiStore\.openKBSettings\(id, knowledgeBaseSection\)/)
  assert.match(
    agentListSource,
    /editingAgent\.value\?\.id === agent\.id[\s\S]*focusAgentEditorSection\(requestedSection\)[\s\S]*editorVisible\.value = false\s*await nextTick\(\)\s*if \(generation !== editOpenGeneration\) return[\s\S]*editorVisible\.value = true/,
  )
  assert.match(agentListSource, /const agent = resolveAgentForEdit\([\s\S]*if \(!agent\) return[\s\S]*router\.replace/)
  // 加载遮罩由 SettingsModalShell 的 :loading 渲染（旧写法是模板内 v-if），两种都接受
  assert.match(agentEditorSource, /(?:v-if|:loading)="editorInitializing"[\s\S]*:disabled="editorInitializing"/)
  assert.match(agentEditorSource, /generation !== editorInitializationGeneration \|\| !props\.visible/)
  assert.match(knowledgeBaseEditorSource, /(?:v-if|:loading)="loading"/)
  assert.match(knowledgeBaseEditorSource, /isCurrentKBLoad\(generation, kbId\)/)
  assert.match(knowledgeBaseEditorSource, /generation !== kbEditorLoadGeneration \|\| !props\.visible/)
  assert.match(knowledgeBaseEditorSource, /setTimeout\(\(\) => \{\s*if \(props\.visible\) return\s*resetState\(\)/)
})

test('knowledge base editor disables saving during loading or CSV import', () => {
  const disabled = knowledgeBaseEditorSource.match(
    /<t-button\b(?=[^>]*\sdata-guide="kb-create-submit")[^>]*\s:disabled="([^"]+)"/,
  )?.[1]
  assert.ok(disabled, 'expected a disabled binding on the knowledge base save button')
  assert.equal(runInNewContext(disabled, { loading: true, importingSynonyms: false }), true)
  assert.equal(runInNewContext(disabled, { loading: false, importingSynonyms: true }), true)
  assert.equal(runInNewContext(disabled, { loading: false, importingSynonyms: false }), false)
})
