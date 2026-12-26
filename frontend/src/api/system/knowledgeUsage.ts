import { get } from '@/utils/request'
import type { KnowledgeUsageStatsResponse } from '@/api/knowledge-base/knowledgeUsage'

export interface SystemKnowledgeUsageSummary {
  workspace_count: number
  knowledge_base_count: number
  document_total: number
  active_document_total: number
  zero_usage_total: number
  retrieve_requests: number
  retrieve_chunk_hits: number
  cited_answers: number
  cited_chunks: number
}

export interface SystemKnowledgeUsageWorkspace {
  tenant_id: number
  tenant_name: string
}

export interface SystemKnowledgeUsageKBRow {
  tenant_id: number
  tenant_name: string
  knowledge_base_id: string
  knowledge_base_name: string
  document_total: number
  active_document_total: number
  zero_usage_total: number
  retrieve_requests: number
  retrieve_chunk_hits: number
  cited_answers: number
  cited_chunks: number
  last_used_at?: string
}

export interface SystemKnowledgeUsageOverviewResponse {
  timezone: string
  from: string
  to: string
  summary: SystemKnowledgeUsageSummary
  workspaces: SystemKnowledgeUsageWorkspace[]
  items: SystemKnowledgeUsageKBRow[]
  total: number
  page: number
  page_size: number
}

export interface SystemKnowledgeUsageDetailResponse extends KnowledgeUsageStatsResponse {
  tenant_id: number
  tenant_name?: string
  knowledge_base_name?: string
}

export interface SystemKnowledgeUsageListParams {
  from?: string
  to?: string
  tenant_id?: number
  search?: string
  sort?: string
  page?: number
  page_size?: number
}

export interface SystemKnowledgeUsageDetailParams {
  from?: string
  to?: string
  top_limit?: number
}

const endpoint = '/api/v1/system/admin/knowledge-usage'

export function listSystemKnowledgeUsage(
  params: SystemKnowledgeUsageListParams = {},
): Promise<{ data: SystemKnowledgeUsageOverviewResponse }> {
  const query: Record<string, string | number> = {}
  if (params.from) query.from = params.from
  if (params.to) query.to = params.to
  if (params.tenant_id) query.tenant_id = params.tenant_id
  if (params.search) query.search = params.search
  if (params.sort) query.sort = params.sort
  if (params.page) query.page = params.page
  if (params.page_size) query.page_size = params.page_size
  return get<{ data: SystemKnowledgeUsageOverviewResponse }>(
    endpoint,
    Object.keys(query).length ? { params: query } : undefined,
  ) as unknown as Promise<{ data: SystemKnowledgeUsageOverviewResponse }>
}

export function getSystemKnowledgeUsageDetail(
  kbId: string,
  params: SystemKnowledgeUsageDetailParams = {},
): Promise<{ data: SystemKnowledgeUsageDetailResponse }> {
  const query: Record<string, string | number> = {}
  if (params.from) query.from = params.from
  if (params.to) query.to = params.to
  if (params.top_limit != null) query.top_limit = params.top_limit
  return get<{ data: SystemKnowledgeUsageDetailResponse }>(
    `${endpoint}/${encodeURIComponent(kbId)}`,
    Object.keys(query).length ? { params: query } : undefined,
  ) as unknown as Promise<{ data: SystemKnowledgeUsageDetailResponse }>
}
