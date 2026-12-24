/**
 * Correct the shared-agent source tenant after restoring a session's input
 * state (Tencent/WeKnora#3161).
 *
 * Opening a history session restores `agent_id` from the session's
 * `last_request_state`, but not the shared agent's source tenant — the
 * composer keeps whatever `selectedAgentSourceTenantId` happened to be set
 * from a previously selected agent. Two visible breakages follow:
 *  - previously using a shared agent, then opening a session whose last
 *    request used a local (or built-in) agent: the next question carries the
 *    stale source tenant with a local agent id, the backend can't resolve it
 *    and fails with "Shared agent not found" (HTTP 404);
 *  - the reverse direction (a session whose last request used a shared
 *    agent, opened while a local agent is selected): the source tenant is
 *    missing, so the composer reports the agent as not configured.
 *
 * The correction looks the agent up in the own + shared agent lists:
 * built-in or own agents clear the source tenant, shared agents adopt their
 * `source_tenant_id`, and an agent found in neither list clears it once the
 * lists have been fetched.
 *
 * This file intentionally imports nothing so it can be unit-tested directly.
 */

/** An entry of the own-agent list (chatResources.agents, built-ins included). */
export interface OwnAgentLike {
  id?: string | number | null
}

/** An entry of the shared-agent list (organization.sharedAgents). */
export interface SharedAgentLike {
  agent?: { id?: string | number | null } | null
  source_tenant_id?: string | number | null
}

/** Built-in agent ids are the same in every tenant — always treated as own. */
const BUILTIN_AGENT_PREFIX = 'builtin-'

/**
 * Decide the source tenant for an agent from the two lists.
 * @returns null for a built-in or own agent (no source tenant on the
 *          request); the shared agent's source tenant as a string; or
 *          undefined when neither list contains it (lists may not be loaded
 *          yet — the caller decides what to do).
 */
export function lookupAgentSource(
  agentId: string,
  ownAgents: readonly OwnAgentLike[] | null | undefined,
  sharedAgents: readonly SharedAgentLike[] | null | undefined,
): string | null | undefined {
  if (!agentId) return null
  if (agentId.startsWith(BUILTIN_AGENT_PREFIX)) return null
  if ((ownAgents || []).some((a) => a && String(a.id) === agentId)) return null
  const hit = (sharedAgents || []).find((s) => s?.agent && String(s.agent.id) === agentId)
  if (!hit) return undefined
  const source = hit.source_tenant_id
  return source != null && String(source) !== '' ? String(source) : null
}

export interface AgentSourceSettings {
  selectedAgentId?: string | null
  selectedAgentSourceTenantId?: string | null
}

export interface CorrectAgentSourceDeps {
  /** Always read the live settings object (leaving a session swaps it). */
  settings: () => AgentSourceSettings | undefined
  ownAgents: () => readonly OwnAgentLike[] | null | undefined
  sharedAgents: () => readonly SharedAgentLike[] | null | undefined
  /**
   * Whether the shared-agent list has actually been fetched. A shared fetch
   * failure is swallowed downstream (the request coordinator resolves either
   * way), so an empty list alone cannot distinguish "loaded, agent absent"
   * from "never loaded".
   */
  sharedLoaded: () => boolean
  /** Fetch both agent lists (chatResources.ensureAgents — cached). */
  ensureLists: () => Promise<unknown>
}

/**
 * After a session's input state has been restored, correct the source tenant
 * once synchronously from whatever lists are already in memory (same tick as
 * the restore, so no "agent changed → refill KBs" pass is triggered), then
 * fetch the lists and decide for real. An agent that still can't be found is
 * treated as own (no source tenant), but only once both lists have actually
 * been fetched — a failed shared-list load must not clear a source tenant
 * that may well be correct. If the user switches agents while the lists are
 * in flight, the correction is abandoned; a failed fetch leaves the state
 * untouched.
 */
export async function correctSessionAgentSource(agentId: string, deps: CorrectAgentSourceDeps): Promise<void> {
  if (!agentId) return
  const apply = (final: boolean, sharedLoaded: boolean) => {
    const settings = deps.settings()
    if (!settings || settings.selectedAgentId !== agentId) return
    const found = lookupAgentSource(agentId, deps.ownAgents(), deps.sharedAgents())
    if (found === undefined && !(final && sharedLoaded)) return
    const next = found ?? null
    if ((settings.selectedAgentSourceTenantId ?? null) !== next) settings.selectedAgentSourceTenantId = next
  }
  apply(false, false)
  try {
    await deps.ensureLists()
  } catch {
    return
  }
  apply(true, deps.sharedLoaded())
}
