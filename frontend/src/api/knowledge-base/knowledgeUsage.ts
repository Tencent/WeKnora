import { get } from '../../utils/request'

export interface KnowledgeUsageStat {
  knowledge_id: string
  knowledge_title: string
  knowledge_base_id: string
  retrieve_requests: number
  retrieve_chunk_hits: number
  cited_answers: number
  cited_chunks: number
  avg_score: number
  first_used_at?: string
  last_used_at?: string
}

export interface KnowledgeUsageTrendPoint {
  date: string
  retrieve_requests: number
  retrieve_chunk_hits: number
  cited_answers: number
  cited_chunks: number
}

export interface KnowledgeUsageStatsResponse {
  knowledge_base_id: string
  from: string
  to: string
  timezone: string
  tracking_since?: string
  tracking_complete?: boolean
  top: KnowledgeUsageStat[]
  zero_usage: KnowledgeUsageStat[]
  zero_usage_total: number
  document_total: number
  active_document_total: number
  trend: KnowledgeUsageTrendPoint[]
}

export interface KnowledgeUsageParams {
  from?: string
  to?: string
  top_limit?: number
}

export function getKnowledgeUsageStats(
  kbId: string,
  params: KnowledgeUsageParams = {},
): Promise<{ data: KnowledgeUsageStatsResponse }> {
  const query: Record<string, string | number> = {}
  if (params.from) query.from = params.from
  if (params.to) query.to = params.to
  if (params.top_limit != null) query.top_limit = params.top_limit
  return get<{ data: KnowledgeUsageStatsResponse }>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/usage-stats`,
    Object.keys(query).length ? { params: query } : undefined,
  ) as unknown as Promise<{ data: KnowledgeUsageStatsResponse }>
}
