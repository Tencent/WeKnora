import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const source = readFileSync(new URL('./creatChat.vue', import.meta.url), 'utf8')

test('new-session createSessions includes project_dir only through withOptionalProjectDir', () => {
  assert.match(source, /withOptionalProjectDir/)
  assert.match(source, /createSessions\(withOptionalProjectDir/)
  assert.match(source, /selectedProjectDir/)
  assert.match(source, /hostSandboxEnabled/)
  assert.doesNotMatch(source, /approvalMode|GetApprovalMode|SetApprovalMode/)
})

test('new-session page has a single project button flush above the composer', () => {
  assert.match(source, /pickHostProjectDir/)
  assert.match(source, /create-chat-composer/)
  assert.match(source, /createChat\.openProject/)
  assert.doesNotMatch(source, /wailsjs\/go\/main\/App/)
  assert.doesNotMatch(source, /PickProjectFile/)
  assert.doesNotMatch(source, /createChat\.openFile/)
  assert.doesNotMatch(source, /t-select/)
  assert.doesNotMatch(source, /project-dir-picker/)
})

// Opening an agent from the command palette pushes /platform/creatChat with
// ?agent_id= (plus source_tenant_id for shared agents). The page must sync
// that selection into the settings store before the first mount — child
// components read it during their own setup, so onMounted is too late — and
// again when the query changes, because navigating from this page to itself
// only updates the query and never remounts the component.
test('new-session page applies ?agent_id= from the query', () => {
  assert.match(source, /const applyAgentFromQuery = \(\) => \{/)
  assert.match(source, /onBeforeMount\(applyAgentFromQuery\)/)
  assert.match(
    source,
    /watch\(\(\) => route\.query\.agent_id, applyAgentFromQuery\)/,
  )
  const block = source.slice(source.indexOf('const applyAgentFromQuery'))
  assert.match(block, /route\.query\.agent_id/)
  assert.match(block, /route\.query\.source_tenant_id/)
  assert.match(
    block,
    /selectAgent\(agentIdFromQuery, sourceTenantIdFromQuery\)/,
  )
  assert.match(block, /selectAgent\(agentIdFromQuery, null\)/)
})
