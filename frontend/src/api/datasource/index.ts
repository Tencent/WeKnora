import { get, post, put, del } from '../../utils/request'

// --- Types ---

export interface DataSource {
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

export interface SyncDeletedItem {
  external_id?: string
  source_resource_id?: string
  title?: string
}

export interface SyncResultDetail {
  total?: number
  created?: number
  updated?: number
  deleted?: number
  skipped?: number
  failed?: number
  /** Per-item failure samples (capped); localised in the sync-log drawer. */
  errors?: SyncItemError[]
  /** Per-item source-deletion samples (capped); shown in the sync-log drawer. */
  deleted_items?: SyncDeletedItem[]
}

export interface SyncLog {
  id: string
  data_source_id: string
  status: 'running' | 'success' | 'partial' | 'failed' | 'canceled'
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

export interface ConnectorMeta {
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

// Validation can wait for WeCom rate-limit retries, including on draft writes.
function validationRequestConfig(type?: string) {
  return type === 'wecom_drive' ? { timeout: 120000 } : undefined
}

export function createDataSource(data: Partial<DataSource>) {
  return post('/api/v1/datasource', data, validationRequestConfig(data.type))
}

export function updateDataSource(id: string, data: Partial<DataSource>) {
  return put(`/api/v1/datasource/${id}`, data, validationRequestConfig(data.type))
}

export function deleteDataSource(id: string) {
  return del(`/api/v1/datasource/${id}`)
}

export function validateConnection(id: string, type?: string) {
  return post(`/api/v1/datasource/${id}/validate`, {}, validationRequestConfig(type))
}

// Validate credentials without persisting (during creation or credential replacement).
export function validateCredentials(type: string, credentials: Record<string, any>, rssSourceId?: string) {
  return post('/api/v1/datasource/validate-credentials', {
    type, credentials, ...(rssSourceId && { rss_source_id: rssSourceId }),
  }, validationRequestConfig(type))
}

// Keep new headers and their destinations together even if a validation fails.
export function updateRSSDataSource(id: string, source: Partial<DataSource>, authHeaders: string) {
  return put(`/api/v1/datasource/${id}/credentials`, {
    rss_update: { source, auth_headers: authHeaders },
  })
}

// listResources lists selectable resources for a data source. Pass parentId to
// lazily load the direct children of a resource (e.g. expanding a Feishu wiki
// space/node), which avoids traversing the whole tree up front.
export function listResources(id: string, parentId?: string) {
  const query = parentId ? `?parent_id=${encodeURIComponent(parentId)}` : ''
  return get(`/api/v1/datasource/${id}/resources${query}`, { timeout: 120000 })
}

// Only connectors with cursor support opt into the paginated response.
export function listResourcePage(id: string, parentId: string, cursor?: string, signal?: AbortSignal) {
  return get<{ resources: Resource[]; next_cursor?: string }>(`/api/v1/datasource/${id}/resources`, {
    params: { parent_id: parentId, page_size: 100, cursor },
    signal,
    timeout: 120000,
  })
}

// resolveResourceAncestors returns the ExternalIDs of every parent that must be
// expanded to reveal the given (possibly deeply nested) selections in a lazily
// loaded picker. Used when editing a data source to restore an existing selection.
export function resolveResourceAncestors(id: string, resourceIds: string[]) {
  return post(`/api/v1/datasource/${id}/resource-ancestors`, { resource_ids: resourceIds }, { timeout: 120000 })
}

export function triggerSync(id: string) {
  return post(`/api/v1/datasource/${id}/sync`, {})
}

export function pauseDataSource(id: string) {
  return post(`/api/v1/datasource/${id}/pause`, {})
}

export function resumeDataSource(id: string, type?: string) {
  return post(`/api/v1/datasource/${id}/resume`, {}, validationRequestConfig(type))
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
  type?: string,
): Promise<DataSourceCredentialsResponse> {
  const response: any = await put(`/api/v1/datasource/${id}/credentials`, { credentials }, validationRequestConfig(type))
  return (response.data ?? response) as DataSourceCredentialsResponse
}

export async function deleteDataSourceCredentials(id: string): Promise<void> {
  await del(`/api/v1/datasource/${id}/credentials/credentials`)
}

export interface SharePointPreview {
  scanned: number
  matched: number
  filtered: number
  unsupported: number
  invalid: number
  truncated: boolean
  samples: string[] | null
}

export async function previewSharePoint(id: string, resourceIds: string[], settings: Record<string, unknown>) {
  const result: any = await post(`/api/v1/datasource/${encodeURIComponent(id)}/preview`, {
    resource_ids: resourceIds,
    settings,
  })
  return (result.data ?? result) as SharePointPreview
}

export interface SharePointExtensionGroup {
  key: string
  extensions: string[]
}

// Selectable extension groups for the SharePoint extension picker. Static
// metadata: no credentials or saved source required.
export async function getSharePointExtensions() {
  const result: any = await get('/api/v1/datasource/sharepoint/extensions')
  return (result?.data ?? result) as SharePointExtensionGroup[]
}

interface SharePointAuthorizationRequest {
  knowledge_base_id: string
  data_source_id?: string
  site_url: string
  name: string
  origin?: string
  scope_mode?: string
}

export function beginSharePointAuthorization(payload: SharePointAuthorizationRequest) {
  return post('/api/v1/datasource/sharepoint-oauth/begin', payload)
}

export function finishSharePointAuthorization(payload: SharePointAuthorizationRequest & {
  state: string
  ticket: string
  code: string
}) {
  return post('/api/v1/datasource/sharepoint-oauth/finish', payload)
}
