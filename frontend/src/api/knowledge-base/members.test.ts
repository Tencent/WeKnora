import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'

import { createServer, type ViteDevServer } from 'vite'

// The KB member API module is loaded through Vite so `@/utils/request` can be
// replaced by a recording transport; the assertions below pin the wire contract
// (URL / method / body) and the `kbMemberErrorReason` classification.

type RecordedCall = {
  method: 'GET' | 'POST' | 'PUT' | 'DELETE'
  url: string
  data?: unknown
  config?: unknown
}

type RequestMock = {
  calls: RecordedCall[]
  setResponder(fn: (call: RecordedCall) => unknown): void
  reset(): void
}

const MOCK_ID = '\0mock:@/utils/request'
const REQUEST_MOCK_SOURCE = `
export const calls = []
let responder = () => ({ success: true, data: undefined })
export function setResponder(fn) { responder = fn }
export function reset() { calls.length = 0; responder = () => ({ success: true, data: undefined }) }
function call(method, url, data, config) {
  const recorded = { method, url, data, config }
  calls.push(recorded)
  return Promise.resolve(responder(recorded))
}
export function get(url, config) { return call('GET', url, undefined, config) }
export function post(url, data) { return call('POST', url, data) }
export function put(url, data) { return call('PUT', url, data) }
export function del(url, data) { return call('DELETE', url, data) }
`

let server: ViteDevServer
let members: typeof import('./members.ts')
let requestMock: RequestMock

before(async () => {
  server = await createServer({
    configFile: false,
    plugins: [{
      name: 'kb-members-api-test',
      enforce: 'pre',
      resolveId(id) {
        if (id === MOCK_ID) return id
      },
      load(id) {
        if (id === MOCK_ID) return REQUEST_MOCK_SOURCE
      },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: {
      alias: [
        { find: '@/utils/request', replacement: MOCK_ID },
        { find: '@', replacement: fileURLToPath(new URL('../', import.meta.url)) },
      ],
    },
    server: { middlewareMode: true, hmr: false },
    appType: 'custom',
  })
  members = await server.ssrLoadModule('/src/api/knowledge-base/members.ts') as typeof members
  requestMock = await server.ssrLoadModule(MOCK_ID) as RequestMock
})

after(async () => {
  await server?.close()
})

// ---------------------------------------------------------------------------
// listKBMembers
// ---------------------------------------------------------------------------

test('listKBMembers GETs the paged member endpoint and returns the envelope', async () => {
  requestMock.reset()
  const payload = {
    success: true,
    data: {
      members: [{
        user_id: 'u_1', username: 'alice', email: 'alice@example.com',
        role: 'admin', source: 'creator', tenant_role: 'contributor',
      }],
      total: 1, page: 1, page_size: 20,
      caller: { tenant_role: 'admin', my_kb_role: 'admin', can_manage_members: true },
    },
  }
  requestMock.setResponder(() => payload)

  const result = await members.listKBMembers('kb-1', { page: 1, page_size: 20 })

  assert.equal(result, payload)
  assert.equal(requestMock.calls.length, 1)
  assert.equal(requestMock.calls[0].method, 'GET')
  assert.equal(
    requestMock.calls[0].url,
    '/api/v1/knowledge-bases/kb-1/members?page=1&page_size=20',
  )
  assert.equal(requestMock.calls[0].data, undefined)
})

test('listKBMembers serializes q and drops empty paging values', async () => {
  requestMock.reset()

  await members.listKBMembers('kb-1', { q: '  alice@example.com  ' })
  assert.equal(
    requestMock.calls[0].url,
    '/api/v1/knowledge-bases/kb-1/members?q=alice%40example.com',
  )

  requestMock.reset()
  await members.listKBMembers('kb-1')
  assert.equal(requestMock.calls[0].url, '/api/v1/knowledge-bases/kb-1/members')

  requestMock.reset()
  await members.listKBMembers('kb-1', { q: '   ', page: 0, page_size: -1 })
  assert.equal(requestMock.calls[0].url, '/api/v1/knowledge-bases/kb-1/members')
})

test('listKBMembers escapes the KB id in the path', async () => {
  requestMock.reset()
  await members.listKBMembers('kb/with space', { page: 2 })
  assert.equal(
    requestMock.calls[0].url,
    '/api/v1/knowledge-bases/kb%2Fwith%20space/members?page=2',
  )
})

test('buildListKBMembersQuery keeps the wire format stable', () => {
  assert.equal(members.buildListKBMembersQuery(undefined), '')
  assert.equal(members.buildListKBMembersQuery({}), '')
  assert.equal(
    members.buildListKBMembersQuery({ page: 3, page_size: 50, q: 'bob' }),
    '?page=3&page_size=50&q=bob',
  )
})

// ---------------------------------------------------------------------------
// write endpoints
// ---------------------------------------------------------------------------

test('addKBMember POSTs {user_id, role}', async () => {
  requestMock.reset()
  requestMock.setResponder(() => ({ success: true, data: { user_id: 'u_2', role: 'editor', source: 'member' } }))

  const result = await members.addKBMember('kb-1', { user_id: 'u_2', role: 'editor' })

  assert.equal(result.success, true)
  assert.equal(requestMock.calls[0].method, 'POST')
  assert.equal(requestMock.calls[0].url, '/api/v1/knowledge-bases/kb-1/members')
  assert.deepEqual(requestMock.calls[0].data, { user_id: 'u_2', role: 'editor' })
})

test('updateKBMemberRole PUTs {role} to the member path', async () => {
  requestMock.reset()
  await members.updateKBMemberRole('kb-1', 'u_2', 'admin')

  assert.equal(requestMock.calls[0].method, 'PUT')
  assert.equal(requestMock.calls[0].url, '/api/v1/knowledge-bases/kb-1/members/u_2')
  assert.deepEqual(requestMock.calls[0].data, { role: 'admin' })
})

test('removeKBMember DELETEs the member path and escapes the user id', async () => {
  requestMock.reset()
  await members.removeKBMember('kb-1', 'u_2')

  assert.equal(requestMock.calls[0].method, 'DELETE')
  assert.equal(requestMock.calls[0].url, '/api/v1/knowledge-bases/kb-1/members/u_2')

  requestMock.reset()
  await members.removeKBMember('kb-1', 'u/slash')
  assert.equal(
    requestMock.calls[0].url,
    '/api/v1/knowledge-bases/kb-1/members/u%2Fslash',
  )
})

test('updateKBVisibility PUTs {visibility} and passes warnings through', async () => {
  requestMock.reset()
  const response = {
    success: true,
    data: { id: 'kb-1', visibility: 'members', my_kb_role: 'admin', member_count: 1 },
    warnings: [{ reason: 'shared_agent_all_scope', agent_id: 'agent-1' }],
  }
  requestMock.setResponder(() => response)

  const result = await members.updateKBVisibility('kb-1', 'members')

  assert.equal(requestMock.calls[0].method, 'PUT')
  assert.equal(requestMock.calls[0].url, '/api/v1/knowledge-bases/kb-1/visibility')
  assert.deepEqual(requestMock.calls[0].data, { visibility: 'members' })
  assert.equal(result, response)
})

// ---------------------------------------------------------------------------
// kbMemberErrorReason: reason-driven classification (v2 §5.3)
// ---------------------------------------------------------------------------

function apiError(status: number, reason?: string, extra: Record<string, unknown> = {}): unknown {
  return {
    status,
    message: 'server message',
    error: {
      code: status === 403 ? 1002 : status === 404 ? 1003 : status === 409 ? 1005 : 1010,
      message: 'server message',
      details: { ...(reason ? { reason } : {}), ...extra },
    },
  }
}

const REASON_TOKEN_CASES: Array<[string, string, number]> = [
  ['invalid_role', 'invalid', 400],
  ['invalid_visibility', 'invalid', 400],
  ['role_exceeds_tenant_cap', 'roleCap', 400],
  ['role_exceeds_grantor', 'forbidden', 403],
  ['no_manage_authority', 'forbidden', 403],
  ['kb_not_found', 'notFound', 404],
  ['kb_not_visible', 'notFound', 404],
  ['not_own_workspace', 'notFound', 404],
  ['member_not_found', 'memberNotFound', 404],
  ['user_not_found', 'userNotFound', 404],
  ['user_not_in_workspace', 'userNotFound', 404],
  ['member_exists', 'memberExists', 409],
  ['creator_protected', 'creatorProtected', 409],
  ['kb_transfer_visibility_mismatch', 'transferVisibilityMismatch', 403],
  ['kb_copy_requires_owner', 'copyRequiresOwner', 403],
  ['kb_shared_to_org', 'blockedKbSharedToOrg', 409],
  ['shared_agent_conflict', 'blockedSharedAgent', 409],
  ['embed_channel_conflict', 'blockedEmbed', 409],
  ['im_channel_conflict', 'blockedIm', 409],
  ['automation_conflict', 'blockedAutomation', 409],
]

test('kbMemberErrorReason maps every backend details.reason', () => {
  for (const [reason, token, status] of REASON_TOKEN_CASES) {
    assert.equal(
      members.kbMemberErrorReason(apiError(status, reason)),
      token,
      `${reason} should map to ${token}`,
    )
  }
})

test('kbMemberErrorReason falls back to the HTTP status for unknown reasons', () => {
  assert.equal(members.kbMemberErrorReason(apiError(403, 'something_new')), 'forbidden')
  assert.equal(members.kbMemberErrorReason(apiError(404, 'something_new')), 'notFound')
  assert.equal(members.kbMemberErrorReason(apiError(409, 'something_new')), 'blockedUnknown')
  assert.equal(members.kbMemberErrorReason(apiError(429)), 'rateLimited')
  assert.equal(members.kbMemberErrorReason(apiError(503)), 'serviceUnavailable')
  assert.equal(members.kbMemberErrorReason(apiError(500)), 'server')
  assert.equal(members.kbMemberErrorReason(apiError(502)), 'server')
  // A rejected request without an HTTP status is a transport/network failure.
  assert.equal(members.kbMemberErrorReason({ message: 'Network Error' }), 'network')
  assert.equal(members.kbMemberErrorReason(null), 'network')
  assert.equal(members.kbMemberErrorReason(undefined), 'network')
})

test('kbMemberErrorReason treats kb_not_shareable as an unknown blocked visibility reason', () => {
  // Not triggered by the member UI (the share tab is hidden for members KBs);
  // shared copy `shareBlockedHint` handles it, so it degrades to blockedUnknown.
  assert.equal(
    members.kbMemberErrorReason(apiError(409, 'kb_not_shareable')),
    'blockedUnknown',
  )
})

// ---------------------------------------------------------------------------
// Error passthrough helpers: code / reason / conflicts / message
// ---------------------------------------------------------------------------

test('error helpers preserve backend code, details.reason and conflicts', () => {
  const err = apiError(409, 'shared_agent_conflict', {
    conflicts: [{ type: 'shared_agent', count: 2, ids: ['agent-1', 'agent-2'] }],
  })

  assert.equal(members.kbMemberErrorStatus(err), 409)
  assert.equal(members.kbMemberErrorCode(err), 1005)
  assert.deepEqual(members.kbMemberErrorDetails(err), {
    reason: 'shared_agent_conflict',
    conflicts: [{ type: 'shared_agent', count: 2, ids: ['agent-1', 'agent-2'] }],
  })
  assert.equal(members.kbMemberErrorMessage(err), 'server message')
})

test('error helpers tolerate missing or partial error payloads', () => {
  assert.equal(members.kbMemberErrorStatus({ message: 'x' }), undefined)
  assert.equal(members.kbMemberErrorCode({ message: 'x' }), undefined)
  assert.deepEqual(members.kbMemberErrorDetails({ message: 'x' }), {})
  assert.equal(members.kbMemberErrorMessage({ message: 'flat' }), 'flat')
  assert.equal(members.kbMemberErrorMessage({}), undefined)
  assert.equal(members.kbMemberErrorMessage(null), undefined)
  // request.ts spreads backend data at the top level as well; keep reading the
  // nested backend error first, then the flat `message`.
  assert.equal(
    members.kbMemberErrorMessage({ message: 'flat', error: { message: 'nested' } }),
    'nested',
  )
})
