import { post } from '@/utils/request'

export interface EntityGraphResult {
  knowledge_base_id: string
  query: string
  entities: Array<{ id: string; name: string; attributes: string[]; source_chunk_ids: string[] }>
  relationships: Array<{ id: string; source_id: string; target_id: string; type: string }>
  source_chunks: Array<{ id: string; title: string; content: string; content_truncated: boolean }>
  meta: { truncated: boolean }
}

export function searchEntityGraph(kbId: string, query: string) {
  return post<{ success: boolean; data: EntityGraphResult }>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/graph-search`,
    { query, max_nodes: 20, max_relations: 30, max_source_chunks: 20 },
  )
}
