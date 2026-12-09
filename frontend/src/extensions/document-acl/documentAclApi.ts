import { get, put } from '@/utils/request'
import type { ACLState, ACLUpdate, ACLSubject } from './model'

const documentPath = (id: string) => `/api/v1/extensions/document-acl/documents/${encodeURIComponent(id)}`

export function getDocumentACL(id: string): Promise<ACLState> {
  return get<ACLState>(documentPath(id))
}

export function updateDocumentACL(id: string, update: ACLUpdate): Promise<{ mode: ACLUpdate['mode']; version: number }> {
  return put<{ mode: ACLUpdate['mode']; version: number }>(documentPath(id), update)
}

export type DocumentSubjectKind = ACLSubject['type']

export interface SubjectPage {
  subjects: Array<{ type: DocumentSubjectKind; id: string; label: string; identity_namespace?: string }>
  has_more: boolean
}

export function listDocumentSubjects(id: string, kind: DocumentSubjectKind, page: number, q: string): Promise<SubjectPage> {
  const params = new URLSearchParams({ document_id: id, type: kind, page: String(page), page_size: '30' })
  if (q) params.set('q', q)
  return get<SubjectPage>(`/api/v1/extensions/document-acl/subjects?${params}`)
}
