import type {
  AuditAction,
  AuditLog,
  AuditOutcome,
  ListAuditLogParams,
} from '@/api/tenant/audit-log'

/** Rows requested per page from the audit-log endpoint (server default is 50). */
export const AUDIT_PAGE_SIZE = 50

/**
 * Maximum number of rows kept in the audit table. Older rows stay reachable
 * through the filters, so the list cannot grow without bound in DOM/memory.
 */
export const AUDIT_MAX_ROWS = 500

export interface AuditFilters {
  action?: AuditAction | ''
  outcome?: AuditOutcome | ''
  actor?: string
}

/** Build the request parameters for one audit-log page. */
export function auditQueryParams(
  filters: AuditFilters,
  afterID?: number,
): ListAuditLogParams {
  const params: ListAuditLogParams = { limit: AUDIT_PAGE_SIZE }
  if (afterID) params.after_id = afterID
  if (filters.action) params.action = filters.action
  if (filters.outcome) params.outcome = filters.outcome
  const actor = filters.actor?.trim()
  if (actor) params.actor = actor
  return params
}

/** Append one page and report whether the retained-row cap was reached. */
export function appendAuditRows(
  current: AuditLog[],
  rows: AuditLog[],
  maxRows: number = AUDIT_MAX_ROWS,
): { rows: AuditLog[]; capped: boolean } {
  const merged = [...current, ...rows]
  return {
    rows: merged.slice(0, maxRows),
    capped: merged.length >= maxRows,
  }
}
