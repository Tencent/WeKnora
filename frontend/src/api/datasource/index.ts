import { get, post, put, del } from '../../utils/request'
import { VALIDATE_CREDENTIALS_TIMEOUT_MS } from './requestPolicy'
import type { KnowledgeProcessOverrides } from '@/types/knowledgeProcess'
import type { SourceDocumentReparseStatus } from '@/views/knowledge/sourceReparse'

export async function reparseSourceDocument(source: string, document: string, config?: KnowledgeProcessOverrides) {
  const response: any = await post(`/api/v1/datasource/${source}/documents/${document}/reparse`,
    config ? { process_config: config } : {})
  return (response.data ?? response) as SourceDocumentReparseStatus
}

// --- Types ---

export interface DataSource {
	sync_health?: { code: string; message: string; action?: string };
  id: string
  tenant_id: number
  knowledge_base_id: string
  name: string
  type: string
  config: any
  sync_schedule: string
  sync_mode: 'incremental' | 'full'
  status: 'active' | 'paused' | 'error'
  conflict_strategy: 'overwrite' | 'skip'
  sync_deletions: boolean
  last_sync_at: string | null
  last_sync_result: any
  error_message: string
  // Single-field "credentials" map from the main response — DataSource
  // credentials are a per-connector atomic set.
  credentials?: { credentials: { configured: boolean } }
  created_at: string
  updated_at: string
  latest_sync_log?: SyncLog
}

/**
 * One user-facing failure sample. The backend sends a stable i18n `code`
 * (+ interpolation `params`) so the UI localises it to the viewer's language;
 * `message` is a fallback when no i18n key exists (old logs decode into it).
 */
export interface SyncItemError {
  title?: string
  code?: string
  params?: Record<string, string>
  message?: string
}

export interface SyncResultDetail {
	deferred?: number
	deferred_documents?: SyncDocumentDeferral[]
	discovered?: number
	unchanged?: number
	unsupported?: number
  total?: number
  created?: number
  updated?: number
  deleted?: number
  skipped?: number
  failed?: number
  /** Per-item failure samples (capped); localised in the sync-log drawer. */
  errors?: SyncItemError[]
}

export interface SyncLog {
  id: string
  data_source_id: string
  status: 'running' | 'success' | 'partial' | 'deferred' | 'failed' | 'canceled'
  execution_claimed?: boolean
  started_at: string
  finished_at: string | null
  items_total: number
  items_created: number
  items_updated: number
  items_deleted: number
  items_skipped: number
  items_failed: number
  error_message: string
  result?: SyncResultDetail
}

export interface SyncDocumentDeferral {
  tenant_id: number
  data_source_id: string
  knowledge_base_id: string
  source_resource_id: string
  external_id: string
  title?: string
  reason_code: string
  reason: string
  requested_by: string
  requested_at: string
  reference: string
}

export function getDocumentDeferrals(id: string) {
  return get(`/api/v1/datasource/${id}/document-deferrals`)
}

export function replaceDocumentDeferrals(id: string, expectedPolicyHash: string, documents: SyncDocumentDeferral[]) {
  return put(`/api/v1/datasource/${id}/document-deferrals`, {
    expected_policy_hash: expectedPolicyHash, documents,
  })
}

export interface ConnectorSystemAccountInfo {
  enabled: boolean
  base_url?: string
  display_name?: string
}

export interface ConnectorMeta {
  system_account?: ConnectorSystemAccountInfo
  type: string
  name: string
  description: string
  icon: string
  priority: number
  auth_type: string
  capabilities: string[]
}

export interface Resource {
  external_id: string
  name: string
  type: string
  description: string
  url: string
  parent_id?: string
  has_children?: boolean
  /** Set only for explicitly resolved targets: 'space' (whole wiki space) or 'node'. */
  scope_type?: 'space' | 'node'
  /** Connector-specific hints, e.g. Confluence Cloud's top-level-container limitation. */
  metadata?: Record<string, any>
}

// --- API calls ---

export function getConnectorTypes() {
  return get('/api/v1/datasource/types')
}

export function listDataSources(kbId: string) {
  return get(`/api/v1/datasource?kb_id=${encodeURIComponent(kbId)}`)
}

export function getDataSource(id: string) {
  return get(`/api/v1/datasource/${id}`)
}

export function createDataSource(data: Partial<DataSource>) {
  return post('/api/v1/datasource', data)
}

export function updateDataSource(id: string, data: Partial<DataSource>) {
  return put(`/api/v1/datasource/${id}`, data)
}

export function deleteDataSource(id: string) {
  return del(`/api/v1/datasource/${id}`)
}

export function validateConnection(id: string) {
  return post(`/api/v1/datasource/${id}/validate`, {})
}

export interface ResourceAccessReport {
  checks: Array<{ index: number; metadata_verified: boolean; content_access: 'not_checked'; code?: string; message?: string }>
  all_metadata_verified: boolean
}

export async function probeResourceAccess(id: string, resourceIds: string[]): Promise<ResourceAccessReport> {
  const response: any = await post(`/api/v1/datasource/${id}/resource-access`, { resource_ids: resourceIds }, { timeout: 35_000 })
  return response.data ?? response
}

// Validate credentials without persisting (during creation or credential replacement).
export function validateCredentials(type: string, credentials: Record<string, any>) {
  return post(
    '/api/v1/datasource/validate-credentials',
    { type, credentials },
    { timeout: VALIDATE_CREDENTIALS_TIMEOUT_MS },
  )
}

// listResources lists selectable resources for a data source. Pass parentId to
// lazily load the direct children of a resource (e.g. expanding a Feishu wiki
// space/node), which avoids traversing the whole tree up front.
export function listResources(id: string, parentId?: string) {
  const query = parentId ? `?parent_id=${encodeURIComponent(parentId)}` : ''
  return get(`/api/v1/datasource/${id}/resources${query}`, { timeout: 120000 })
}

export interface ResourcePage {
  items: Resource[]
  next_cursor?: string
}

export function listResourcePage(id: string, options: { cursor?: string; q?: string; limit?: number; parentId?: string; spaceKey?: string; revealId?: string } = {}) {
  const query = new URLSearchParams({ paged: 'true', limit: String(options.limit || 50) })
  if (options.cursor) query.set('cursor', options.cursor)
  if (options.q) query.set('q', options.q)
  if (options.parentId) query.set('parent_id', options.parentId)
  if (options.spaceKey) query.set('space_key', options.spaceKey)
  if (options.revealId) query.set('reveal_id', options.revealId)
  return get<ResourcePage>(`/api/v1/datasource/${id}/resources?${query}`, { timeout: 60000 })
}

// resolveResourceAncestors returns the ExternalIDs of every parent that must be
// expanded to reveal the given (possibly deeply nested) selections in a lazily
// loaded picker. Used when editing a data source to restore an existing selection.
export function resolveResourceAncestors(id: string, resourceIds: string[]) {
  return post(`/api/v1/datasource/${id}/resource-ancestors`, { resource_ids: resourceIds }, { timeout: 120000 })
}

/** A requested ID the backend could not resolve, with a safe reason code. */
export interface UnresolvedResourceTarget {
  resource_id: string
  reason: 'invalid' | 'not_found' | 'forbidden' | 'unknown'
}

export interface ResourceTargetResolution {
  resources: Resource[]
  unresolved?: UnresolvedResourceTarget[]
}

// resolveResources resolves explicitly named wiki targets without enumerating
// anything else. Two exclusive modes:
//   - { input }        a pasted Feishu wiki space/node link or bare token
//   - { resource_ids } saved IDs, restored while editing a data source
// Requires a Feishu wiki source bound to the platform-managed application.
export function resolveResources(
  id: string,
  payload: { input: string } | { resource_ids: string[] },
) {
  return post<ResourceTargetResolution>(
    `/api/v1/datasource/${id}/resources/resolve`,
    payload,
    { timeout: 120000 },
  )
}

export function triggerSync(id: string) {
  return post(`/api/v1/datasource/${id}/sync`, {})
}

export function pauseDataSource(id: string) {
  return post(`/api/v1/datasource/${id}/pause`, {})
}

export function resumeDataSource(id: string) {
  return post(`/api/v1/datasource/${id}/resume`, {})
}

export function getSyncLogs(id: string, limit = 20, offset = 0) {
  return get(`/api/v1/datasource/${id}/logs?limit=${limit}&offset=${offset}`)
}

// ----------------------------------------------------------------------------
// Data source credential subresource. Unlike the other three resources,
// DataSource exposes a single logical field "credentials" because connector
// auth is a per-connector atomic map. See internal/handler/dto/datasource.go.
// ----------------------------------------------------------------------------

export interface DataSourceCredentialsResponse {
  fields: {
    credentials: { configured: boolean }
  }
}

export async function putDataSourceCredentials(
  id: string,
  credentials: Record<string, unknown>,
): Promise<DataSourceCredentialsResponse> {
  const response: any = await put(`/api/v1/datasource/${id}/credentials`, { credentials })
  return (response.data ?? response) as DataSourceCredentialsResponse
}

export async function deleteDataSourceCredentials(id: string): Promise<void> {
  await del(`/api/v1/datasource/${id}/credentials/credentials`)
}

export async function switchDataSourceCredentialMode(
  id: string,
  mode: 'system' | 'custom',
  credentials?: Record<string, unknown>,
): Promise<DataSource> {
  const response: any = await post(`/api/v1/datasource/${id}/credential-mode`, {
    mode,
    ...(credentials ? { credentials } : {}),
  })
  return (response.data ?? response) as DataSource
}
