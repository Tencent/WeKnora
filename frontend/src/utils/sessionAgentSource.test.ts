import assert from 'node:assert/strict'
import test from 'node:test'
import { correctSessionAgentSource, lookupAgentSource, type AgentSourceSettings } from './sessionAgentSource.ts'

const own = [{ id: 'builtin-quick-answer' }, { id: 'own-agent' }]
const shared = [{ agent: { id: 'shared-x' }, source_tenant_id: 10160 }, { agent: null, source_tenant_id: 1 }]

test('built-in and own agents have no source tenant; shared agents carry theirs; unknown is undefined', () => {
  assert.equal(lookupAgentSource('builtin-quick-answer', own, shared), null)
  assert.equal(lookupAgentSource('builtin-wiki-researcher', [], []), null)
  assert.equal(lookupAgentSource('own-agent', own, shared), null)
  assert.equal(lookupAgentSource('shared-x', own, shared), '10160')
  assert.equal(lookupAgentSource('gone', own, shared), undefined)
  assert.equal(lookupAgentSource('', own, shared), null)
})

test('an agent present in both lists is treated as own', () => {
  assert.equal(lookupAgentSource('own-agent', own, [{ agent: { id: 'own-agent' }, source_tenant_id: 7 }]), null)
})

const deps = (
  settings: AgentSourceSettings,
  lists: { own: unknown[]; shared: unknown[] },
  ensure?: () => Promise<unknown>,
  sharedLoaded = true,
) => ({
  settings: () => settings,
  ownAgents: () => lists.own as never,
  sharedAgents: () => lists.shared as never,
  sharedLoaded: () => sharedLoaded,
  ensureLists: ensure ?? (async () => undefined),
})

test('opening a session that last used a local agent clears the stale source tenant (404 direction)', async () => {
  const settings: AgentSourceSettings = { selectedAgentId: 'builtin-quick-answer', selectedAgentSourceTenantId: '10160' }
  const pending = correctSessionAgentSource('builtin-quick-answer', deps(settings, { own: [], shared: [] }, () => new Promise(() => {})))
  // Built-ins resolve synchronously, without waiting for the lists.
  assert.equal(settings.selectedAgentSourceTenantId, null)
  void pending
})

test('opening a session that last used a shared agent restores its source tenant (not-configured direction)', async () => {
  const settings: AgentSourceSettings = { selectedAgentId: 'shared-x', selectedAgentSourceTenantId: null }
  await correctSessionAgentSource('shared-x', deps(settings, { own, shared }))
  assert.equal(settings.selectedAgentSourceTenantId, '10160')
})

test('while the lists are in flight the state is left alone, then decided; still unknown ends up own', async () => {
  const lists = { own: [] as unknown[], shared: [] as unknown[] }
  const settings: AgentSourceSettings = { selectedAgentId: 'shared-x', selectedAgentSourceTenantId: 'stale' }
  let release!: () => void
  const pending = correctSessionAgentSource('shared-x', deps(settings, lists, () => new Promise<void>((r) => { release = r })))
  assert.equal(settings.selectedAgentSourceTenantId, 'stale')
  lists.own = own
  lists.shared = shared
  release()
  await pending
  assert.equal(settings.selectedAgentSourceTenantId, '10160')

  const gone: AgentSourceSettings = { selectedAgentId: 'gone', selectedAgentSourceTenantId: 'stale' }
  await correctSessionAgentSource('gone', deps(gone, { own, shared }))
  assert.equal(gone.selectedAgentSourceTenantId, null)
})

test('a user switch during the fetch aborts the correction; a failed fetch leaves the state untouched', async () => {
  const settings: AgentSourceSettings = { selectedAgentId: 'shared-x', selectedAgentSourceTenantId: 'stale' }
  await correctSessionAgentSource('shared-x', deps(settings, { own: [], shared: [] }, async () => {
    settings.selectedAgentId = 'own-agent'
    settings.selectedAgentSourceTenantId = null
  }))
  assert.equal(settings.selectedAgentSourceTenantId, null)
  assert.equal(settings.selectedAgentId, 'own-agent')

  const failed: AgentSourceSettings = { selectedAgentId: 'shared-x', selectedAgentSourceTenantId: 'stale' }
  await correctSessionAgentSource('shared-x', deps(failed, { own: [], shared: [] }, async () => { throw new Error('offline') }))
  assert.equal(failed.selectedAgentSourceTenantId, 'stale')
})

test('leaving the session swaps the settings object: judge by the latest one', async () => {
  const session: AgentSourceSettings = { selectedAgentId: 'builtin-quick-answer', selectedAgentSourceTenantId: '10160' }
  let current: AgentSourceSettings | undefined = session
  const defaults: AgentSourceSettings = { selectedAgentId: 'shared-x', selectedAgentSourceTenantId: '10160' }
  await correctSessionAgentSource('builtin-quick-answer', {
    settings: () => current,
    ownAgents: () => own,
    sharedAgents: () => shared,
    sharedLoaded: () => true,
    ensureLists: async () => { current = defaults },
  })
  assert.equal(session.selectedAgentSourceTenantId, null)
  assert.equal(defaults!.selectedAgentSourceTenantId, '10160')
})

test('a failed shared-list load must not clear an existing source tenant', async () => {
  // 共享列表请求失败被下游吞掉：ensureLists 正常返回但 sharedLoaded=false。
  const settings: AgentSourceSettings = { selectedAgentId: 'shared-x', selectedAgentSourceTenantId: '10160' }
  await correctSessionAgentSource('shared-x', deps(settings, { own: [], shared: [] }, async () => undefined, false))
  assert.equal(settings.selectedAgentSourceTenantId, '10160')

  // 列表真正取到后仍找不到 → 视为本空间智能体，清空。
  const later: AgentSourceSettings = { selectedAgentId: 'gone', selectedAgentSourceTenantId: '10160' }
  await correctSessionAgentSource('gone', deps(later, { own, shared }))
  assert.equal(later.selectedAgentSourceTenantId, null)
})
