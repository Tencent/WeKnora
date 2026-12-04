import { get, post } from '@/utils/request'

export type DocumentProgressStatus = 'all' | 'unfinished' | 'failed' | 'completed'
export interface DocumentStageProgress {
  name: string
  status: string
  error_code?: string
  started_at?: string
  finished_at?: string
  duration_ms?: number
}
export interface DocumentProgress {
  id: string
  tenant_id: number
  knowledge_base_id: string
  knowledge_base_name: string
  title: string
  parse_status: string
  ingestion_status: string
  attempt: number
  wiki_status: string
  wiki_pending: number
  wiki_retries: number
  failure_count: number
  can_start: boolean
  stages: DocumentStageProgress[]
  updated_at: string
}
export interface DocumentProgressPage {
  documents: DocumentProgress[]
  total: number
  page: number
  page_size: number
}
export interface DocumentProgressDetail {
  document: DocumentProgress
  failures: Array<{ id: number; task_type: string; last_error: string; fail_count: number; failed_at: string }>
  has_more_failures: boolean
}
export interface WikiStartRequest {
  count: number
  knowledge_id?: string
  knowledge_base_id?: string
  search?: string
}
export interface WikiStartResult {
  requested: number
  started: number
  already_queued: number
}

const endpoint = '/api/v1/system/admin/runtime/documents'
function progressEndpoint(knowledgeBaseId?: string): string {
  if (knowledgeBaseId === undefined) return endpoint
  if (!knowledgeBaseId || knowledgeBaseId.trim() !== knowledgeBaseId || knowledgeBaseId.length > 64) {
    throw new Error('Invalid knowledge base scope')
  }
  return `/api/v1/knowledgebase/${encodeURIComponent(knowledgeBaseId)}/wiki/document-progress`
}
export function listDocumentProgress(params: {
  page: number; page_size: number; status: DocumentProgressStatus; search?: string; kb_id?: string
}, knowledgeBaseId?: string): Promise<{ data: DocumentProgressPage }> {
  return get(progressEndpoint(knowledgeBaseId), { params })
}
export function getDocumentProgress(id: string, knowledgeBaseId?: string): Promise<{ data: DocumentProgressDetail }> {
  return get(`${progressEndpoint(knowledgeBaseId)}/${encodeURIComponent(id)}`)
}
export function startDocumentWiki(request: WikiStartRequest, knowledgeBaseId?: string): Promise<{ data: WikiStartResult }> {
  const path = progressEndpoint(knowledgeBaseId)
  return post(`${path}/${knowledgeBaseId === undefined ? 'wiki-start' : 'start'}`, request)
}
