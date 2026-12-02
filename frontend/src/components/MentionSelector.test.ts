import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

const here = dirname(fileURLToPath(import.meta.url))
const source = readFileSync(join(here, 'MentionSelector.vue'), 'utf8')

test('MCP mention hover shows catalog summary instead of a bare name', () => {
  assert.match(source, /mentionDetail.mcpToolCount/)
  assert.match(source, /mentionDetail.mcpNotSynced/)
  assert.match(source, /mentionDetail.mcpStale/)
  assert.match(source, /item.type === 'mcp' && item.catalogSynced/)
  assert.doesNotMatch(source, /detail-type-badge doc">MCP/)
  assert.doesNotMatch(source, /t-dialog/)
})

test('mention menu exposes a search box that is editable only when opened from the button', () => {
  assert.match(source, /class="mention-search__input"/)
  assert.match(source, /:readonly="!searchable"/)
  assert.match(source, /emit\('update:query'/)
  assert.match(source, /emit\('close'\)/)
})

test('global search caps each group and lets the user drill into the full group', () => {
  assert.match(source, /const FLAT_GROUP_LIMIT = 5/)
  assert.match(source, /mentionDetail\.viewAll/)
  assert.match(source, /enterActiveGroup/)
  // 分组内输入关键词时保持在分组内过滤，而不是跳回全局结果
  assert.match(source, /isFlatMode = computed\(\(\) => !currentGroupType\.value && trimmedQuery\.value\.length > 0\)/)
})

test('mention menu follows the shared popover look of the other input selectors', () => {
  assert.match(source, /border-radius: var\(--app-radius-lg\)/)
  assert.match(source, /box-shadow: var\(--td-shadow-2\)/)
  assert.doesNotMatch(source, /label: '标签'/)
})

test('composer passes scope guidance only to non-embedded shared-agent mentions', () => {
  const composer = readFileSync(join(here, 'Input-field.vue'), 'utf8')
  const start = composer.indexOf('const mentionKnowledgeScopeHint =')
  const end = composer.indexOf('\n);', start)
  assert.ok(start >= 0 && end > start)
  const expression = composer.slice(start, end + 3)
  const context = {
    computed: (get: () => string) => get,
    props: { embeddedMode: false },
    settingsStore: { selectedAgentSourceTenantId: 'source-workspace' },
    selectedAgentId: { value: 'selected-agent' },
    t: (key: string) => key,
  }
  const hint = runInNewContext(`${expression}\nmentionKnowledgeScopeHint`, context) as () => string
  assert.equal(hint(), 'mentionDetail.sharedAgentKnowledgeScope')
  context.props.embeddedMode = true
  assert.equal(hint(), '')
  context.props.embeddedMode = false
  context.settingsStore.selectedAgentSourceTenantId = ''
  assert.equal(hint(), '')
  assert.match(composer, /:knowledge-scope-hint="mentionKnowledgeScopeHint"/)
})

test('the scope guidance appears in the root or knowledge-base group, without altering other groups', () => {
  const start = source.indexOf('const showKnowledgeScopeHint =')
  const expression = source.slice(start, source.indexOf(';', start) + 1)
  const context = {
    computed: (get: () => boolean) => get,
    props: { knowledgeScopeHint: 'Scope explanation' },
    currentGroupType: { value: null as string | null },
  }
  const shown = runInNewContext(`${expression}\nshowKnowledgeScopeHint`, context) as () => boolean
  assert.equal(shown(), true)
  context.currentGroupType.value = 'kb'
  assert.equal(shown(), true)
  context.currentGroupType.value = 'skill'
  assert.equal(shown(), false)
  context.currentGroupType.value = null
  context.props.knowledgeScopeHint = ''
  assert.equal(shown(), false)
})
