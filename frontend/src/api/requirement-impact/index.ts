import { get, post } from '@/utils/request';

// ---------------------------------------------------------------------------
// Requirement impact API — persisted regression-scope reports.
//
// A config workbook ingest compares business-ID-keyed rows against the stored
// baseline and writes only the diff; the report binds the version pair and
// keeps per-change evidence pointing back into the PRD workbook.
// ---------------------------------------------------------------------------

export interface ImpactRule {
  ID: string;
  Field: string;
  Feature: string;
  Source: string;
  SourceKnowledgeID?: string;
  RowID?: string | null;
  Tests?: string[] | null;
}

export interface ImpactChange {
  Field: string;
  RowID: string;
  Kind: 'added' | 'modified' | 'deleted';
  Before: unknown;
  After: unknown;
}

export interface ImpactMatch {
  Rule: ImpactRule;
  Version: 'before' | 'after';
}

export interface ImpactItem {
  Change: ImpactChange;
  Matches?: ImpactMatch[] | null;
  NeedsReview: boolean;
}

export interface ImpactScope {
  Changes?: ImpactItem[] | null;
  NeedsReview: boolean;
  Features?: string[] | null;
  Tests?: string[] | null;
}

export interface ImpactStats {
  scanned_rows: number;
  scanned_rules: number;
  written_rows: number;
  deleted_rows: number;
  written_rules: number;
  model_calls: number;
  wiki_refreshes: number;
}

export interface ImpactReport {
  id: number;
  table: string;
  before_knowledge_id: string;
  after_knowledge_id: string;
  mode: 'incremental' | 'full';
  status: 'complete' | 'needs_review';
  scope: ImpactScope;
  stats: ImpactStats;
  created_at: string;
  updated_at: string;
}

export interface ImpactIngestResult {
  kind: 'config' | 'requirement';
  knowledge_id: string;
  tables?: string[];
  stats: ImpactStats;
  reports?: ImpactReport[];
}

export function listImpactReports(kbId: string, limit = 20) {
  return get(`/api/v1/knowledge-bases/${kbId}/impact-reports?limit=${limit}`) as unknown as Promise<{
    success: boolean;
    data: ImpactReport[];
  }>;
}

export function getImpactReport(kbId: string, reportId: number) {
  return get(`/api/v1/knowledge-bases/${kbId}/impact-reports/${reportId}`) as unknown as Promise<{
    success: boolean;
    data: ImpactReport;
  }>;
}

export function analyzeKnowledgeImpact(
  kbId: string,
  knowledgeId: string,
  params?: { mode?: 'incremental' | 'full'; sheet?: string; last_column?: string },
) {
  const query = new URLSearchParams();
  if (params?.mode) query.set('mode', params.mode);
  if (params?.sheet) query.set('sheet', params.sheet);
  if (params?.last_column) query.set('last_column', params.last_column);
  const qs = query.toString();
  return post(
    `/api/v1/knowledge-bases/${kbId}/knowledge/${knowledgeId}/impact-analysis${qs ? `?${qs}` : ''}`,
    {},
  ) as unknown as Promise<{ success: boolean; data: ImpactIngestResult }>;
}

export interface IterationDraft {
  iteration?: string;
  pending: string[];
  cases: Array<{
    id: string; point: string; precondition: string; data: string; steps: string; expected: string;
    links: Array<{ target: string; label: string }>;
  }>;
  evidence?: Array<{
    id: string; role: 'frontend' | 'backend' | 'config' | 'prd'; path: string;
    base: string; head: string; changed: boolean; excerpt: string; truncated: boolean;
  }>;
}

export function generateIterationCases(kbId: string, knowledgeId: string) {
  return post<{ success: boolean; data: IterationDraft }>(
    `/api/v1/knowledge-bases/${encodeURIComponent(kbId)}/knowledge/${encodeURIComponent(knowledgeId)}/iteration-cases`,
    {}, { timeout: 65000 },
  );
}
