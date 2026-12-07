import { get, post, del } from '@/utils/request'
import type { TenantMember, TenantRole } from '@/api/tenant/members'

// TenantInvitationStatus mirrors internal/types/tenant_invitation.go's
// five-state machine. pending is the only non-terminal state; the rest
// are recorded for the audit trail.
export type TenantInvitationStatus =
  | 'pending'
  | 'accepted'
  | 'declined'
  | 'revoked'
  | 'expired'

// TenantInvitation is the API projection of a tenant_invitations row,
// hydrated with the inviter / invitee user fields and the tenant name
// when the backend has them. Missing optional fields render as the
// raw id in the UI rather than dropping the row.
export interface TenantInvitation {
  id: number
  tenant_id: number
  tenant_name?: string
  invitee_user_id: string
  invitee_email?: string
  invitee_name?: string
  invited_by?: string | null
  inviter_email?: string
  inviter_name?: string
  role: TenantRole
  status: TenantInvitationStatus
  message?: string
  expires_at: string
  responded_at?: string | null
  created_at: string
  // invite_url is set on share-link rows that are still pending. The
  // backend re-emits it on every list/get so Owners can copy the
  // link on demand without "copy now or revoke" pressure.
  invite_url?: string
  // is_share_link distinguishes share-link rows (no specific invitee,
  // multi-use, copyable URL) from per-user invitations.
  is_share_link?: boolean
  // accepted_count counts how many users have completed registration
  // through this invitation. Surfaced in the management UI for
  // share-link rows ("已加入 N 人").
  accepted_count?: number
}

export interface ListInvitationsResponse {
  success: boolean
  data?: {
    invitations: TenantInvitation[]
    total: number
    page?: number
    page_size?: number
  }
  message?: string
}

export interface ListTenantInvitationsParams {
  includeTerminal?: boolean
  page?: number
  page_size?: number
}

function buildTenantInvitationsQuery(options: ListTenantInvitationsParams): string {
  const u = new URLSearchParams()
  if (options.includeTerminal) u.set('include_terminal', 'true')
  if (options.page != null && options.page > 0) u.set('page', String(options.page))
  if (options.page_size != null && options.page_size > 0) u.set('page_size', String(options.page_size))
  const qs = u.toString()
  return qs ? `?${qs}` : ''
}

export interface CreateInvitationRequest {
  // Exactly one of email (legacy) or user_id (member picker) is required.
  email?: string
  user_id?: string
  role: TenantRole
  message?: string
}

// ---- invitation candidates (member picker) -----------------------------

export type InvitationCandidateStatus = 'available' | 'pending'

// InvitationCandidate mirrors internal/types.InvitationCandidate: identity
// fields only. `username` is the OA account for OA-provisioned users.
export interface InvitationCandidate {
  user_id: string
  name?: string
  company_name?: string
  username: string
  employee_no?: string
  email: string
  department?: string
  status: InvitationCandidateStatus
}

export interface ListInvitationCandidatesParams {
  q?: string
  page?: number
  page_size?: number
}

export interface ListInvitationCandidatesResponse {
  success: boolean
  data?: {
    candidates: InvitationCandidate[]
    total: number
    page: number
    page_size: number
  }
  message?: string
}

export type InvitationBatchStatus =
  | 'invited'
  | 'added'
  | 'already_member'
  | 'already_invited'
  | 'not_found'
  | 'ineligible'
  | 'failed'

export interface InvitationBatchResult {
  user_id: string
  status: InvitationBatchStatus
  retryable: boolean
  message?: string
  invitation_id?: number
}

export interface InvitationBatchSummary {
  total: number
  succeeded: number
  duplicate: number
  failed: number
}

export interface BatchInvitationResponse {
  success: boolean
  data?: {
    results: InvitationBatchResult[]
    summary: InvitationBatchSummary
    auto_accept: boolean
  }
  message?: string
}

/**
 * Browse / search registered, active accounts that can be invited to this
 * workspace (empty `q` lists everyone, paged). Owner-only; API keys denied.
 * Backend: GET /api/v1/tenants/:id/invitation-candidates.
 */
export async function listInvitationCandidates(
  tenantId: number,
  params: ListInvitationCandidatesParams = {},
): Promise<ListInvitationCandidatesResponse> {
  const u = new URLSearchParams()
  const q = (params.q ?? '').trim()
  if (q) u.set('q', q)
  if (params.page != null && params.page > 0) u.set('page', String(params.page))
  if (params.page_size != null && params.page_size > 0) u.set('page_size', String(params.page_size))
  const qs = u.toString()
  return (await get(
    `/api/v1/tenants/${tenantId}/invitation-candidates${qs ? `?${qs}` : ''}`,
  )) as unknown as ListInvitationCandidatesResponse
}

/**
 * Invite several registered users with one role. Always 200 on a processed
 * batch; inspect per-user `results`. Re-submit only `retryable` failures.
 * Backend: POST /api/v1/tenants/:id/invitations/batch (Owner+).
 */
export async function createInvitationsBatch(
  tenantId: number,
  body: { user_ids: string[]; role: TenantRole; message?: string },
): Promise<BatchInvitationResponse> {
  return (await post(
    `/api/v1/tenants/${tenantId}/invitations/batch`,
    body,
  )) as unknown as BatchInvitationResponse
}

export interface CreateInvitationResponse {
  success: boolean
  // With tenant.auto_accept_invitation enabled the backend returns a
  // TenantMember (user_id set) instead of a pending TenantInvitation.
  data?: TenantInvitation | TenantMember
  message?: string
}

export interface SimpleResponse {
  success: boolean
  message?: string
}

export interface AcceptInvitationResponse {
  success: boolean
  data?: {
    membership: {
      tenant_id: number
      role: TenantRole
      status: string
      joined_at: string
    }
  }
  message?: string
}

// AcceptInvitationByTokenResponse：已登录用户用 token 加入空间的响应（tenant_name 供前端展示）。
export interface AcceptInvitationByTokenResponse {
  success: boolean
  data?: {
    membership: {
      tenant_id: number
      role: TenantRole
      status: string
      joined_at: string
    }
    tenant_name?: string
  }
  message?: string
}

export interface PendingCountResponse {
  success: boolean
  data?: { pending_count: number }
  message?: string
}

/**
 * List invitations for a tenant. Defaults to pending only; pass
 * includeTerminal=true to also surface accepted/declined/revoked/
 * expired rows for the history view. Supports `page` / `page_size`.
 * Backend: GET /api/v1/tenants/:id/invitations (Viewer+).
 */
export async function listTenantInvitations(
  tenantId: number,
  options: ListTenantInvitationsParams = {},
): Promise<ListInvitationsResponse> {
  const qs = buildTenantInvitationsQuery(options)
  return (await get(
    `/api/v1/tenants/${tenantId}/invitations${qs}`,
  )) as unknown as ListInvitationsResponse
}

/**
 * Send a new invitation. The invitee will see it in /me/invitations
 * and must accept before they actually become a member.
 * Backend: POST /api/v1/tenants/:id/invitations (Owner+).
 *
 * 404 when the email is not a registered user (ask them to register).
 * 409 when an existing pending invitation already covers this pair, or
 * when the invitee is already an active member.
 */
export async function createInvitation(
  tenantId: number,
  body: CreateInvitationRequest,
): Promise<CreateInvitationResponse> {
  return (await post(
    `/api/v1/tenants/${tenantId}/invitations`,
    body,
  )) as unknown as CreateInvitationResponse
}

/**
 * Revoke a still-pending invitation. Already-finalised rows return
 * 409; rows from another tenant render as 404 to avoid existence
 * leaks across tenants.
 * Backend: DELETE /api/v1/tenants/:id/invitations/:inv_id (Owner+).
 */
export async function revokeInvitation(
  tenantId: number,
  invId: number,
): Promise<SimpleResponse> {
  return (await del(
    `/api/v1/tenants/${tenantId}/invitations/${invId}`,
  )) as unknown as SimpleResponse
}

/**
 * List MY invitations. Defaults to pending only — the inbox page
 * filters terminal rows by default; pass includeTerminal=true for a
 * history view if/when the UI grows one.
 * Backend: GET /api/v1/me/invitations (authenticated).
 */
export async function listMyInvitations(
  options: { includeTerminal?: boolean } = {},
): Promise<ListInvitationsResponse> {
  const qs = options.includeTerminal ? '?include_terminal=true' : ''
  return (await get(`/api/v1/me/invitations${qs}`)) as unknown as ListInvitationsResponse
}

/**
 * Lightweight pending-count endpoint used by the avatar-row badge
 * poller. Separate from the list endpoint so polling doesn't transfer
 * the full payload every cycle.
 * Backend: GET /api/v1/me/invitations/pending-count (authenticated).
 */
export async function getMyPendingInvitationCount(): Promise<PendingCountResponse> {
  return (await get(
    `/api/v1/me/invitations/pending-count`,
  )) as unknown as PendingCountResponse
}

/**
 * Accept one of MY pending invitations. On success the backend also
 * creates the tenant_members row in the same flow; the caller should
 * then refresh memberships in the auth store.
 * Backend: POST /api/v1/me/invitations/:inv_id/accept (authenticated).
 */
export async function acceptInvitation(invId: number): Promise<AcceptInvitationResponse> {
  return (await post(
    `/api/v1/me/invitations/${invId}/accept`,
  )) as unknown as AcceptInvitationResponse
}

/**
 * 已登录用户用共享链接 token 加入空间（需鉴权，不创建新账号）。
 * 用于 invite_only 模式下的邀请链接流程：链接导向登录而非注册，登录后再兑换 token。
 * Backend: POST /api/v1/me/invitations/accept-by-token (authenticated).
 */
export async function acceptInvitationByToken(
  token: string,
): Promise<AcceptInvitationByTokenResponse> {
  return (await post(
    `/api/v1/me/invitations/accept-by-token`,
    { token },
  )) as unknown as AcceptInvitationByTokenResponse
}

/**
 * Decline one of MY pending invitations.
 * Backend: POST /api/v1/me/invitations/:inv_id/decline (authenticated).
 */
export async function declineInvitation(invId: number): Promise<SimpleResponse> {
  return (await post(
    `/api/v1/me/invitations/${invId}/decline`,
  )) as unknown as SimpleResponse
}

// ---- share-link API ----------------------------------------------------

export interface CreateInviteLinkRequest {
  role: TenantRole
  message?: string
}

export interface CreateInviteLinkResponse {
  success: boolean
  data?: TenantInvitation
  message?: string
}

/**
 * Generate a multi-use share-link invitation for the tenant. The
 * returned row carries `invite_url` (composed from the persisted
 * plaintext token) which the SPA copies into clipboards. The link
 * stays valid until expiry or revocation; revoking is the same DELETE
 * as a per-user invitation.
 *
 * Backend: POST /api/v1/tenants/:id/invite-links (Owner+).
 */
export async function createInviteLink(
  tenantId: number,
  body: CreateInviteLinkRequest,
): Promise<CreateInviteLinkResponse> {
  return (await post(
    `/api/v1/tenants/${tenantId}/invite-links`,
    body,
  )) as unknown as CreateInviteLinkResponse
}
