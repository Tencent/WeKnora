import { get, put } from '@/utils/request'
import type { ACLState, ACLUpdate, ACLSubject } from './model'

const documentPath = (id: string, kb?: string) => `/api/v1/extensions/document-acl/documents/${encodeURIComponent(id)}`
  + (kb ? `?expected_kb_id=${encodeURIComponent(kb)}` : '')

export function getDocumentACL(id: string, kb?: string): Promise<ACLState> {
  return get<ACLState>(documentPath(id, kb))
}

export function updateDocumentACL(id: string, update: ACLUpdate, kb?: string): Promise<{ mode: ACLUpdate['mode']; version: number }> {
  return put<{ mode: ACLUpdate['mode']; version: number }>(documentPath(id, kb), update)
}

export type DocumentSubjectKind = ACLSubject['type']

export interface SubjectPage {
  subjects: Array<{ type: DocumentSubjectKind; id: string; label: string; identity_namespace?: string }>
  has_more: boolean
}

export function listDocumentSubjects(id: string, kind: DocumentSubjectKind, page: number, q: string, kb?: string): Promise<SubjectPage> {
  const params = new URLSearchParams({ document_id: id, type: kind, page: String(page), page_size: '30' })
  if (kb) params.set('expected_kb_id', kb)
  if (q) params.set('q', q)
  return get<SubjectPage>(`/api/v1/extensions/document-acl/subjects?${params}`)
}

export interface RestrictedReference {
  id: string
  updated_at: string
  grant_count: number
}

const basePath = (kb: string) => `/api/v1/extensions/document-acl/knowledge-bases/${encodeURIComponent(kb)}`

export async function getUploadOptions(kb: string) {
  const options = await get<{ can_restrict: boolean; tenant_id: number }>(`${basePath(kb)}/upload-options`)
  if (typeof options?.can_restrict !== 'boolean' || !Number.isSafeInteger(options.tenant_id) || options.tenant_id <= 0) {
    throw new Error('Invalid document access options')
  }
  return options
}

export function listRestricted(kb: string, page: number) {
  return get<{ items: RestrictedReference[]; has_more: boolean }>(`${basePath(kb)}/restricted?page=${page}`)
}
