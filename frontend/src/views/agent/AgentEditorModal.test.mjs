import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'
import { effectScope, nextTick, ref, watch } from 'vue'
import { agentRequiresRerankModel } from '../../utils/agent-readiness.ts'

const source = readFileSync(new URL('./AgentEditorModal.vue', import.meta.url), 'utf8')

test('the agent editor marks rerank required only for the built-in knowledge search', () => {
  const declaration = source.match(/^const needsRerankModel = computed\(\(\) => \{[\s\S]*?^\}\);/m)?.[0]
  assert.ok(declaration)

  const required = ({ allowedTools, ragEnabled, isAgent = true }) => runInNewContext(
    `${declaration}\nneedsRerankModel`,
    {
      computed: evaluate => evaluate(),
      isAgentMode: { value: isAgent },
      kbSelectionMode: { value: 'all' },
      hasKnowledgeBase: { value: true },
      kbOptions: { value: [{ ragEnabled }] },
      allowedToolsToSave: () => allowedTools,
      agentRequiresRerankModel,
    },
  )

  assert.equal(required({ allowedTools: [], ragEnabled: true }), false)
  assert.equal(required({ allowedTools: ['wiki_search'], ragEnabled: true }), false)
  assert.equal(required({ allowedTools: null, ragEnabled: false }), true)
  assert.equal(required({ allowedTools: [], ragEnabled: true, isAgent: false }), true)
})

test('editing an agent keeps the editor open after a successful save', () => {
  assert.match(
    source,
    /await updateAgent\(formData\.value\.id, payload\);\s*modalShell\.markClean\(\);\s*MessagePlugin\.success\(t\('agent\.messages\.updated'\)\);\s*emit\('success'\);/
  )
  assert.doesNotMatch(source, /await updateAgent\(formData\.value\.id, payload\);[\s\S]*?handleClose\(\);/)
})

test('the first successful create stays open for integration setup', () => {
  const createBranch = source.match(
    /if \(editorMode\.value === 'create'\) \{([\s\S]*?)^\s{4}\} else \{/m
  )?.[1]

  assert.ok(createBranch, 'expected to find the create branch')
  assert.doesNotMatch(createBranch, /handleClose\(\)/)
  assert.match(createBranch, /savedAgent\.value = created;/)
})

test('save button labels distinguish create from save', () => {
  assert.match(
    source,
    /const saveButtonLabel = computed\(\(\) =>\s*editorMode\.value === 'create'\s*\? t\('agent\.editor\.buttons\.create'\)\s*: t\('common\.save'\)\s*\)/
  )
  assert.match(source, /saveButtonLabel/)
})

test('shows a post-create hint after the first successful save', () => {
  assert.match(source, /const isPostCreateSession = computed\(\(\) => !!savedAgent\.value\)/)
  assert.match(source, /settings-footer-note/)
  assert.match(source, /agent\.editor\.postCreateHint\.title/)
})

// Locate a settings row by the i18n key of its label and return the attributes
// that sit before class="setting-row" — i.e. whatever v-if guards that row.
// Anchoring on the label keeps these assertions stable across reformatting.
function settingRowGuard(labelKey) {
  const key = labelKey.replace(/\./g, '\\.')
  const row = source.match(
    new RegExp(
      `<div([^>]*)class="setting-row">\\s*<div class="setting-info">\\s*<label>\\{\\{ \\$t\\('${key}'\\) \\}\\}`
    )
  )
  assert.ok(row, `expected to find the ${labelKey} row`)
  return row[1]
}

test('conversation settings stay reachable in smart-reasoning mode', () => {
  // Agent mode keeps the section: it explains that history follows the context
  // window and hosts retain_retrieval_history, so it must not be gated on mode.
  assert.match(source, /v-show="currentSection === 'conversation'"/)
  assert.doesNotMatch(source, /currentSection === 'conversation' && !isAgentMode/)

  // The nav entry is pushed unconditionally; a re-introduced guard would indent it.
  const navItems = source.match(/const navItems = computed\(\(\) => \{([\s\S]*?)^\}\);/m)?.[1]
  assert.ok(navItems, 'expected to find the nav items computed')
  assert.match(navItems, /^  items\.push\(\{ key: 'conversation'/m)

  // Switching to agent mode must not evict the user from the section.
  // Tolerates the watch being dropped entirely by a later cleanup.
  const modeWatch = source.match(/watch\(isAgentMode, \(isAgent\) => \{([\s\S]*?)^\}\);/m)?.[1] ?? ''
  assert.doesNotMatch(modeWatch, /conversation/)
})

test('history turns stays hidden in smart-reasoning mode', () => {
  // The agent path sizes history by the context window and never reads
  // history_turns (session_agent_qa.go -> LoadAgentHistory), so an input there
  // would change nothing. KnowledgeQA still caps its history by it.
  const guard = settingRowGuard('agent.editor.historyTurns')
  assert.match(guard, /v-if="!isAgentMode && formData\.config\.multi_turn_enabled"/)
})

test('multi-turn switch stays hidden in smart-reasoning mode', () => {
  // CustomAgent.EnsureDefaults pins MultiTurnEnabled to true for smart-reasoning,
  // so an editable switch would silently revert after save.
  const guard = settingRowGuard('agent.editor.multiTurn')
  assert.match(guard, /v-if="!isAgentMode"/)
})

test('query rewrite stays hidden in smart-reasoning mode', () => {
  // enable_rewrite is consumed by the KnowledgeQA pipeline only.
  const guard = settingRowGuard('agent.editor.enableRewrite')
  assert.match(guard, /!isAgentMode/)
})

test('the section description matches what the mode actually shows', () => {
  // The default copy mentions query rewriting, which agent mode does not show.
  assert.match(source, /isAgentMode\.value\s*\?\s*t\('agentEditor\.desc\.conversationSectionAgent'\)/)
  assert.match(source, /<p class="section-description">\{\{ conversationSectionDesc \}\}<\/p>/)
})

test('history turns can be raised beyond the old 20 cap', () => {
  // KnowledgeQA history is capped by turns alone; 20 was too tight for the
  // windows current models have.
  const input = source.match(/<t-input-number v-model="formData\.config\.history_turns"[^>]*>/)
  assert.ok(input, 'expected to find the history turns input')
  assert.match(input[0], /:max="100"/)
})

test('retrieval retention is offered to agents that actually have a knowledge base', () => {
  // retain_retrieval_history is read only by the agent path
  // (internal/agent/observe.go) and only rewrites KB/Wiki tool results, so it
  // is meaningless without a knowledge base.
  const guard = settingRowGuard('agent.editor.retainRetrievalHistory')
  assert.match(guard, /isAgentMode && hasKnowledgeBase/)
})

test('skills and sandbox share one editor section', () => {
  const navItems = source.match(/const navItems = computed\(\(\) => \{([\s\S]*?)^\}\);/m)?.[1]
  assert.ok(navItems, 'expected to find the nav items computed')
  assert.match(navItems, /key: 'skills'/)
  assert.match(navItems, /icon: SKILL_ICON/)
  assert.doesNotMatch(navItems, /key: 'sandbox'/)

  const capabilityGroup = source.match(/pickItems\(\['multimodal', 'tools', 'mcp', 'skills'\]\)/)
  assert.ok(capabilityGroup, 'expected the capability group to list skills without a separate sandbox tab')

  assert.match(source, /v-show="currentSection === 'skills' && isAgentMode"/)
  assert.doesNotMatch(source, /currentSection === 'sandbox' && isAgentMode/)
  assert.match(source, /sandbox: 'skills'/)
  assert.match(source, /formData\.config\.sandbox_config_id/)
  assert.match(source, /:disabled="!canEnableSkills"/)
  assert.match(source, /sandbox-option/)
  assert.doesNotMatch(source, /skill-info-box/)
})

test('agent skill picker uses the catalog and only enables ready installs', () => {
  assert.match(source, /function autoBindSoleSandbox\(/)
  assert.match(source, /canEnableSkills/)
  assert.match(source, /catalogSkillRows/)
  assert.match(source, /showCatalogSkillList/)
  assert.match(source, /skillsSelectionMode\.value !== 'none'/)
  assert.match(source, /:disabled="!skill\.selectable"/)
  assert.match(source, /catalogSkillGroups/)
  assert.match(source, /installPartial/)
  assert.match(source, /installCatalogToCurrent/)
  assert.match(source, /agent\.editor\.installToThisSandbox/)
  assert.match(source, /skill-pick-list/)
  assert.match(source, /skill-pick-group/)
  assert.match(source, /skill-pick__badge/)
  assert.match(source, /skillStatusIcon/)
  assert.match(source, /isSkillBusy/)
  assert.match(source, /viewInstallProgress/)
  assert.match(source, /openSkillInstallProgress/)
  assert.doesNotMatch(source, /await openSkillInstallProgress\(skill\)/)
  assert.match(source, /SandboxSkillsPanel/)
  assert.match(source, /focus-skill-id/)
  assert.match(source, /skillsGroupUnavailable/)
  assert.match(source, /selectedSandboxSummary/)
  assert.match(source, /line-clamp: 2/)
  assert.doesNotMatch(source, /skillsSelectionMode === 'selected' && catalogSkillRows/)
  assert.doesNotMatch(source, /skill-list-summary/)
  assert.doesNotMatch(source, /skill-ready-stat/)
})

test('agent skill picker offers upgrades to admins only and keeps upgrading skills selected', () => {
  assert.match(source, /from '@\/utils\/skillUpgrade'/)
  assert.match(source, /const upgradable = Boolean\(inst && installUpgradable\(item, inst\)\)/)
  assert.match(source, /canInstallSkills\.value && hasSandboxSelected\.value && skill\.upgradable/)
  assert.match(source, /v-if="canUpgradeSkillRow\(skill\)"/)
  assert.match(source, /v-else-if="canUpgradeSkillRow\(skill\)"/)
  assert.match(source, /agent\.editor\.upgradeOnThisSandbox/)
  // The progress drawer reads admin-only endpoints, so it is not offered to others.
  assert.match(source, /v-else-if="canInstallSkills && isSkillBusy\(skill\)"/)
  assert.match(source, /skill\.selectable \|\| \(skill\.installed && isSkillBusy\(skill\)\)/)
})

test('a skill whose previous version still runs stays selectable during and after an upgrade', () => {
  assert.match(source, /installEnabled && \(installStatus === 'ready' \|\| Boolean\(servedNote\)\)/)
  assert.match(source, /v-if="skill\.selectable && skill\.servedNote"/)
  // Installing the catalog version over a failed upgrade is the upgrade retried.
  assert.match(source, /installsAnUpgrade\(skill\) \? \$t\('settings\.skills\.upgrade'\) : \$t\('agent\.editor\.installShort'\)/)
  assert.match(source, /return skill\.upgradable \|\| Boolean\(skill\.servedNote\)/)
})

test('retrieval strategy settings are hidden in agent mode, where search_knowledge ignores them', () => {
  // search_knowledge reads the global retrieval configuration; showing the
  // per-agent thresholds in agent mode let users tune values with no effect.
  assert.match(source, /v-show="currentSection === 'retrieval' && hasKnowledgeBase && !isAgentMode"/)
  assert.match(source, /if \(hasKnowledgeBase\.value && !isAgentMode\.value\) \{\s*items\.push\(\{ key: 'retrieval'/)
  const modeWatch = source.match(/watch\(isAgentMode, \(isAgent\) => \{([\s\S]*?)^\}\);/m)?.[1] ?? ''
  assert.match(modeWatch, /isAgent && \([^)]*currentSection\.value === 'retrieval'/)
})

async function mcpFixture(t, config) {
  const init = source.match(/const initMcpSelectionMode = \(\) => \{[\s\S]*?^\};/m)?.[0]
  const start = source.indexOf('watch(mcpSelectionMode,')
  const end = source.indexOf('watch(() => formData.value.config.sandbox_config_id', start)
  assert.ok(init && start >= 0 && end > start, 'expected MCP initialization and watchers')
  const state = {
    watch,
    formData: ref({ config: { mcp_selection_mode: 'none', mcp_services: [] } }),
    loadedConfig: structuredClone(config),
    mcpSelectionMode: ref('none'),
    isInitializing: ref(true),
  }
  const scope = effectScope()
  t.after(() => scope.stop())
  // Run the component's actual initialization and watchers with Vue's scheduler.
  scope.run(() => runInNewContext(`${source.slice(start, end)}\n${init}\nformData.value = { config: loadedConfig };\ninitMcpSelectionMode();`, state))
  await nextTick(() => { state.isInitializing.value = false })
  return state
}

test('empty MCP config opens as none without rewriting persisted config', async t => {
  const config = { mcp_selection_mode: '', mcp_services: [] }
  const state = await mcpFixture(t, config)
  assert.equal(state.mcpSelectionMode.value, 'none')
  assert.deepEqual(state.formData.value.config, config)
})

test('MCP hydration preserves saved modes and legacy service lists', async t => {
  for (const mode of ['', 'none', 'selected', 'all']) {
    const config = { mcp_selection_mode: mode, mcp_services: ['service-a'] }
    const state = await mcpFixture(t, config)
    assert.equal(state.mcpSelectionMode.value, mode || 'selected')
    assert.deepEqual(state.formData.value.config, config)
  }
})

test('editing a legacy service list persists selected mode without toggling the radio', async t => {
  const state = await mcpFixture(t, { mcp_selection_mode: '', mcp_services: ['service-a'] })
  assert.equal(state.mcpSelectionMode.value, 'selected')
  // t-select replaces the v-model array while leaving the radio unchanged.
  state.formData.value.config.mcp_services = ['service-b']
  await nextTick()
  assert.deepEqual(state.formData.value.config, {
    mcp_selection_mode: 'selected', mcp_services: ['service-b'],
  })
})

test('clearing a legacy service list persists selected with no services', async t => {
  const state = await mcpFixture(t, { mcp_selection_mode: '', mcp_services: ['service-a'] })
  state.formData.value.config.mcp_services.splice(0)
  await nextTick()
  assert.equal(state.formData.value.config.mcp_selection_mode, 'selected')
  assert.deepEqual(state.formData.value.config.mcp_services, [])
})

test('switching MCP modes still clears lists only for all and none', async t => {
  const state = await mcpFixture(t, { mcp_selection_mode: '', mcp_services: ['service-a'] })
  for (const mode of ['all', 'selected', 'none']) {
    state.mcpSelectionMode.value = mode
    await nextTick()
    assert.equal(state.formData.value.config.mcp_selection_mode, mode)
    assert.equal(state.formData.value.config.mcp_services.length, 0)
    if (mode === 'selected') {
      state.formData.value.config.mcp_services = ['service-b']
      await nextTick()
      assert.deepEqual(state.formData.value.config.mcp_services, ['service-b'])
    }
  }
})
