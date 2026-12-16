import { get, post, put, del } from '@/utils/request'

import type { TenantRole } from '@/api/tenant/members'

// Same-tenant KB membership API (KB ACL v2).
//
// Contract (backend `WeKnora-KB-ACL-设计修订-v2.md` §9.1/§9.2):
//   GET    /api/v1/knowledge-bases/:id/members?q=&page=&page_size=   Viewer + KBAccessRead
//   POST   /api/v1/knowledge-bases/:id/members                        Contributor + KBAccessRead (201)
//   PUT    /api/v1/knowledge-bases/:id/members/:user_id               Contributor + KBAccessRead (200)
//   DELETE /api/v1/knowledge-bases/:id/members/:user_id               Contributor + KBAccessRead (200)
//   PUT    /api/v1/knowledge-bases/:id/visibility                     Contributor + KBAccessRead (200)
//
// These endpoints are default-deny for API keys; the frontend has no API-key
// path for them. Write access is decided server-side (`ResolveKB` + service
// R1/R3): a 403/409 is authoritative even when a UI gate looked enabled.

/** Visibility of a knowledge base (backend default for legacy rows: `tenant`). */
export type KBVisibility = 'tenant' | 'members'

/** Stored KB role of one member. Order: `admin` > `editor` > `viewer`. */
export type KBMemberRole = 'admin' | 'editor' | 'viewer'

/**
 * Why a row is in the member list:
 * - `creator`  the KB creator, always pinned to the first page (role locked);
 * - `member`   an explicit `kb_members` row.
 */
export type KBMemberSource = 'creator' | 'member'

/** One row of `GET /knowledge-bases/:id/members`. */
export interface KBMember {
  user_id: string
  /** Joined from `users`; may be empty when the account was deleted/deactivated. */
  username?: string
  email?: string
  avatar?: string
  role: KBMemberRole
  source: KBMemberSource
  /**
   * Tenant role of the target member. Only returned when the caller can manage
   * members (`caller.can_manage_members=true`); use it as the grant cap (R3).
   */
  tenant_role?: TenantRole
  created_by?: string
  created_at?: string
}

/** Caller block of the member list — `can_manage_members` is the UI authority. */
export interface KBMemberCaller {
  /** Omitted for callers without manage authority; never use it for gating. */
  tenant_role?: TenantRole
  /** Stored KB role (`''` when the caller's role is dormant or absent). */
  my_kb_role: KBMemberRole | ''
  can_manage_members: boolean
}

/**
 * Pagination semantics (backend v2 §9.2): the creator occupies one `page_size`
 * slot on page 1; page N (N>1) maps to `offset=(N-1)*page_size-1`. The frontend
 * only passes `page`/`page_size` through and never computes offsets itself.
 */
export interface KBMemberListData {
  members: KBMember[]
  /** Includes the creator row when it exists and matches `q`. */
  total: number
  page: number
  page_size: number
  caller: KBMemberCaller
}

export interface ListKBMembersParams {
  page?: number
  page_size?: number
  /** Case-insensitive match on email/username, applied server-side. */
  q?: string
}

export interface ListKBMembersResponse {
  success: boolean
  data?: KBMemberListData
  message?: string
}

export interface AddKBMemberRequest {
  user_id: string
  role: KBMemberRole
}

export interface UpdateKBMemberRoleRequest {
  role: KBMemberRole
}

/** POST/PUT members return the upserted single row. */
export interface KBMemberResponse {
  success: boolean
  data?: KBMember
  message?: string
}

/** DELETE members returns a message-only envelope. */
export interface KBMemberSimpleResponse {
  success: boolean
  message?: string
}

/** Non-blocking notice on a successful visibility switch (backend v2 §9.4). */
export interface KBVisibilityWarning {
  reason: string
  agent_id?: string
}

/** `PUT /knowledge-bases/:id/visibility` returns the refreshed KB view. */
export interface UpdateKBVisibilityData {
  id?: string
  visibility?: KBVisibility
  my_kb_role?: KBMemberRole | ''
  member_count?: number
}

export interface UpdateKBVisibilityResponse {
  success: boolean
  data?: UpdateKBVisibilityData
  message?: string
  warnings?: KBVisibilityWarning[]
}

/**
 * Known `details.reason` values of the KB member / visibility write contract
 * (backend v2 §9.3). Kept as a union so error handling can be exhaustive while
 * still accepting unknown strings at runtime.
 */
export type KBMemberErrorReasonCode =
  // 400 — enum / grant cap violations (the UI should not produce them)
  | 'invalid_role'
  | 'invalid_visibility'
  | 'role_exceeds_tenant_cap'
  | 'role_exceeds_grantor'
  // 403 — manage authority / copy-move visibility rules
  | 'no_manage_authority'
  | 'kb_transfer_visibility_mismatch'
  | 'kb_copy_requires_owner'
  // 404 — KB not visible vs. member row already gone
  | 'kb_not_found'
  | 'kb_not_visible'
  | 'not_own_workspace'
  | 'member_not_found'
  | 'user_not_found'
  | 'user_not_in_workspace'
  // 409 — idempotency / protected creator / visibility switch probes
  | 'member_exists'
  | 'creator_protected'
  | 'kb_shared_to_org'
  | 'shared_agent_conflict'
  | 'embed_channel_conflict'
  | 'im_channel_conflict'
  | 'automation_conflict'
  | 'kb_not_shareable'

/**
 * Semantic token returned by {@link kbMemberErrorReason}. Components map the
 * token to copy/actions (backend v2 §5.3); it deliberately contains no i18n key.
 */
export type KBMemberErrorToken =
  | 'invalid'
  | 'roleCap'
  | 'forbidden'
  | 'notFound'
  | 'memberNotFound'
  | 'userNotFound'
  | 'memberExists'
  | 'creatorProtected'
  | 'transferVisibilityMismatch'
  | 'copyRequiresOwner'
  | 'blockedKbSharedToOrg'
  | 'blockedSharedAgent'
  | 'blockedEmbed'
  | 'blockedIm'
  | 'blockedAutomation'
  | 'blockedUnknown'
  | 'rateLimited'
  | 'serviceUnavailable'
  | 'server'
  | 'network'

/** Conflict detail of a blocked visibility switch (backend v2 §9.3). */
export interface KBReferenceConflict {
  type: string
  count?: number
  ids?: string[]
}

/** Backend `details` payload; only `reason` is consumed by the UI today. */
export interface KBMemberErrorDetails {
  reason?: KBMemberErrorReasonCode | string
  conflicts?: KBReferenceConflict[]
}

/**
 * Error shape thrown by `utils/request.ts`: `{status, message, ...data}` where
 * `data` is the backend `{success:false, error:{code,message,details}}` spread.
 */
export interface KBMemberApiError {
  status?: number
  message?: string
  error?: {
    code?: number
    message?: string
    details?: KBMemberErrorDetails
  }
}

type UnknownRecord = Record<string, unknown>

function asRecord(value: unknown): UnknownRecord | undefined {
  return value !== null && typeof value === 'object' ? (value as UnknownRecord) : undefined
}

/** HTTP status carried by a rejected request, when the server answered. */
export function kbMemberErrorStatus(err: unknown): number | undefined {
  const status = asRecord(err)?.status
  return typeof status === 'number' ? status : undefined
}

/** Backend `error.code` (1000/1002/1003/1005/1008/1010), when present. */
export function kbMemberErrorCode(err: unknown): number | undefined {
  const code = asRecord(asRecord(err)?.error)?.code
  return typeof code === 'number' ? code : undefined
}

/**
 * Backend `details.reason` plus `details.conflicts`, preserved verbatim so the
 * UI never loses the server's classification (e.g. which visibility probe hit).
 */
export function kbMemberErrorDetails(err: unknown): KBMemberErrorDetails {
  const details = asRecord(asRecord(asRecord(err)?.error)?.details)
  if (!details) return {}
  const reason = typeof details.reason === 'string' ? details.reason : undefined
  const conflicts = Array.isArray(details.conflicts)
    ? (details.conflicts as KBReferenceConflict[])
    : undefined
  return { ...(reason ? { reason } : {}), ...(conflicts ? { conflicts } : {}) }
}

/** Server-provided human-readable message, when present. */
export function kbMemberErrorMessage(err: unknown): string | undefined {
  const record = asRecord(err)
  const nested = asRecord(record?.error)
  const message = typeof nested?.message === 'string'
    ? nested.message
    : typeof record?.message === 'string'
      ? record.message
      : undefined
  return message || undefined
}

/**
 * Classify a KB member / visibility error into a semantic token.
 *
 * `details.reason` wins (the 5 visibility probes are only distinguishable by
 * reason); otherwise the HTTP status decides. Used by the member UI to pick
 * copy/actions and by unit tests to assert the mapping without a DOM.
 */
export function kbMemberErrorReason(err: unknown): KBMemberErrorToken {
  const status = kbMemberErrorStatus(err)
  const reason = kbMemberErrorDetails(err).reason

  switch (reason) {
    case 'invalid_role':
    case 'invalid_visibility':
      return 'invalid'
    case 'role_exceeds_tenant_cap':
      return 'roleCap'
    case 'role_exceeds_grantor':
    case 'no_manage_authority':
      return 'forbidden'
    case 'kb_not_found':
    case 'kb_not_visible':
    case 'not_own_workspace':
      return 'notFound'
    case 'member_not_found':
      return 'memberNotFound'
    case 'user_not_found':
    case 'user_not_in_workspace':
      return 'userNotFound'
    case 'member_exists':
      return 'memberExists'
    case 'creator_protected':
      return 'creatorProtected'
    case 'kb_transfer_visibility_mismatch':
      return 'transferVisibilityMismatch'
    case 'kb_copy_requires_owner':
      return 'copyRequiresOwner'
    case 'kb_shared_to_org':
      return 'blockedKbSharedToOrg'
    case 'shared_agent_conflict':
      return 'blockedSharedAgent'
    case 'embed_channel_conflict':
      return 'blockedEmbed'
    case 'im_channel_conflict':
      return 'blockedIm'
    case 'automation_conflict':
      return 'blockedAutomation'
    default:
      if (status === 403) return 'forbidden'
      if (status === 404) return 'notFound'
      if (status === 409) return 'blockedUnknown'
      if (status === 429) return 'rateLimited'
      if (status === 503) return 'serviceUnavailable'
      if (status !== undefined && status >= 500) return 'server'
      return 'network'
  }
}

function membersBasePath(kbId: string): string {
  return `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/members`
}

/** Serialize the member list query; empty `q` is dropped, paging is 1-based. */
export function buildListKBMembersQuery(params: ListKBMembersParams | undefined): string {
  if (!params) return ''
  const query = new URLSearchParams()
  if (params.page != null && params.page > 0) query.set('page', String(params.page))
  if (params.page_size != null && params.page_size > 0) {
    query.set('page_size', String(params.page_size))
  }
  const q = params.q?.trim()
  if (q) query.set('q', q)
  const qs = query.toString()
  return qs ? `?${qs}` : ''
}

/**
 * Paginated member list of one KB.
 * Backend: `GET /api/v1/knowledge-bases/:id/members` (Viewer + KBAccessRead).
 */
export async function listKBMembers(
  kbId: string,
  params: ListKBMembersParams = {},
): Promise<ListKBMembersResponse> {
  const qs = buildListKBMembersQuery(params)
  return (await get(
    `${membersBasePath(kbId)}${qs}`,
  )) as unknown as ListKBMembersResponse
}

/**
 * Add one member (no UPSERT: an existing member yields 409 `member_exists`).
 * Backend: `POST /api/v1/knowledge-bases/:id/members` (Contributor + KBAccessRead).
 */
export async function addKBMember(
  kbId: string,
  body: AddKBMemberRequest,
): Promise<KBMemberResponse> {
  return (await post(membersBasePath(kbId), body)) as unknown as KBMemberResponse
}

/**
 * Change one member's KB role. Same role is an idempotent 200 (no audit row).
 * Backend: `PUT /api/v1/knowledge-bases/:id/members/:user_id`.
 */
export async function updateKBMemberRole(
  kbId: string,
  userId: string,
  role: KBMemberRole,
): Promise<KBMemberResponse> {
  const body: UpdateKBMemberRoleRequest = { role }
  return (await put(
    `${membersBasePath(kbId)}/${encodeURIComponent(userId)}`,
    body,
  )) as unknown as KBMemberResponse
}

/**
 * Remove one member. A missing row yields 404 `member_not_found`; the UI
 * converges it into "already removed".
 * Backend: `DELETE /api/v1/knowledge-bases/:id/members/:user_id`.
 */
export async function removeKBMember(
  kbId: string,
  userId: string,
): Promise<KBMemberSimpleResponse> {
  return (await del(
    `${membersBasePath(kbId)}/${encodeURIComponent(userId)}`,
  )) as unknown as KBMemberSimpleResponse
}

/**
 * Switch KB visibility. `tenant -> members` can be rejected with one of five
 * 409 probes (`kb_shared_to_org` / `shared_agent_conflict` /
 * `embed_channel_conflict` / `im_channel_conflict` / `automation_conflict`),
 * each carrying `details.reason`.
 * Backend: `PUT /api/v1/knowledge-bases/:id/visibility`.
 */
export async function updateKBVisibility(
  kbId: string,
  visibility: KBVisibility,
): Promise<UpdateKBVisibilityResponse> {
  return (await put(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/visibility`,
    { visibility },
  )) as unknown as UpdateKBVisibilityResponse
}
