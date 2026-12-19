import { del, get, patch, post, put } from '@/utils/request'
import { generateUUID } from '@/api/embed'
import type { RetrievalConfig } from '@/api/retrieval'

export interface Features {
  studio: boolean
  feedback: boolean
  withdrawal?: boolean
  evaluation: boolean
  answers: boolean
  index: boolean
  drafts: boolean
  apply: boolean
  embed: boolean
  im: boolean
}

export interface RecordID { id: string; version: number }
export interface Page<T> { rows: T[]; next?: string }
export interface Library { id: string; name: string; tenant_id: number; type: string; is_temporary?: boolean }
export interface Anchor { knowledge_id: string; chunk_id?: string; revision?: number; quote_hash?: string }
export interface Scope {
  knowledge_base_ids: string[]
  knowledge_ids?: string[]
  tag_scopes?: { knowledge_base_id: string; tag_ids: string[] }[]
}
export interface Node extends Partial<Anchor> {
  id: number
  kb_id?: string
  parent_ids?: number[]
  rank_in?: number
  rank_out?: number
  score?: number
  model_score?: number
  reason?: string
}
export interface Stage {
  kind: string
  branch_id: number
  status: string
  input_count: number
  output_count: number
  elapsed_us?: number
  threshold?: number
  limit?: number
  nodes?: Node[]
  truncated?: boolean
  reason_counts?: Record<string, number>
}
export interface Trace {
  coverage: string
  partial?: boolean
  truncated?: boolean
  invocations?: { id: number; profile: string; stages: Stage[] | null }[]
}
export type Policy = Partial<RetrievalConfig> & { rerank_enabled?: boolean }
export interface ToolExecution { requested_mode: string; mode: string; limit: number; fallback?: string }
export interface Probe {
  tool?: ToolExecution
  executed_profile: string
  effective: Policy
  config_hash: string
  ignored?: string[]
  trace: Trace
  results?: (Anchor & { excerpt: string })[]
  diagnoses?: { status: string; reason?: string; path?: number[] }[]
}
export interface SharePreview { available: boolean; target_kb_id?: string; coverage: string; scope_hash?: string }
export interface Share {
  enabled: boolean
  question?: string
  answer?: string
  comment?: string
  target_kb_id?: string
  scope_hash?: string
  include_diagnostics?: boolean
}
export interface Feedback {
  withdraw_only?: boolean
  message_id: string
  version: number
  vote: 'up' | 'down' | ''
  reasons: string[] | null
  share_state: string
}
export interface Incident extends RecordID {
  question?: string
  kb_id: string
  diagnosis: string
  severity: string
  status: string
  assignee_id: string
  symptom: string
  expected: Anchor[] | null
  updated_at: string
}
export interface Detail {
  case: Incident
  sources: { id: string; submission?: Share; projection_state: string; projection?: Trace[]; expires_at: string }[]
  timeline: { seq: number; ref_id?: string; action: string; to_state: string; reason_code: string; created_at: string }[]
}
export interface Member { test_id: string; rev: number; required: boolean }
export interface Spec {
  question: string
  expect: {
    behavior: string
    required_facts?: string[]
    forbidden_claims?: string[]
    evidence: { all_of: { any_of: Anchor[] }[] }
  }
  scope: Scope
  retrieval_assertion: { stage: string; match: string; k: number }
  severity: string
  cohort: string
  group?: string
  query_input?: string
}
export interface Test extends RecordID {
  question?: string
  severity?: string
  cohort?: string
  state: string
  current_rev: number
  case_id: string
}
export interface TestDetail { test: Test; snapshot: { spec: Spec; rev: number; source_id: string } }
export interface Suite extends RecordID { current_rev: number; name: string }
export interface SuiteDetail { suite: Suite; snapshot: { members: Member[]; rev: number } }
export interface Proposal {
  kind: string
  target_ref: string
  base_rev?: string
  text: string
  original?: string
  evidence: Anchor[]
  required_tests: Member[]
}
export interface RepairView {
  repair: RecordID & { state: string; kind: string; target_ref: string; draft?: Proposal; required_tests: Member[]; verification_run_id?: string }
  current: { revision: string; ready: boolean }
}
export interface Frozen { effective: Record<string, Policy>; ignored?: Record<string, string[]> }
export interface RunPreview { planned: number; executable: number; unchanged: number; ready: boolean; baseline: Frozen; candidate?: Frozen }
export interface Pair { rev: number; test_id: string; repeat: number; baseline: string; candidate?: string; regression: boolean; required: boolean; cohort: string; severity: string }
export interface Report {
  unchanged?: number
  arms?: Record<string, { n: number; p50_ms: number; p95_ms: number; answers?: Report['answers'] }>
  planned: number; executed: number; comparable: number; judged: number
  gains: number; losses: number; failures: number; degraded: number; inconclusive: number
  p50_ms: number; p95_ms: number
  ranking: Record<string, {n: number; hit: number; recall: number; mrr: number; ndcg: number}>
  pairs: Pair[]
  answers?: { reviewed: number; passed: number; citations: number; supported: number; facts: number; grounded: number; false_refusals: number
    answerable: number; unanswerable: number; correct_refusals: number; needs_clarification: number; clarified: number
    covered_groups: number; sent_groups: number
  }
}
export interface Run extends RecordID {
  kb_id?: string
  mode: string; profile: string; purpose: string; status: string; verdict: string; report?: Report
  repair_id: string; suite_id: string; suite_rev: number; parent_run_id: string; created_at: string
  manifest: { consistency: string; hash: string; ready: boolean }
  baseline: { effective: Record<string, Policy> }
  candidate?: { effective: Record<string, Policy> }
}
export interface ResultItem extends RecordID {
  question?: string
  review_round?: number
  test_id: string; test_rev: number; repeat_no: number; arm: string; status: string; error_code: string
  result?: {
    degraded?: boolean
    tool?: ToolExecution
    stages?: {kind: string; status: string; output_count: number; ranking_hash: string}[]
    score: { k: number; verdict: string; reason: string; depth: number; recall: number; rr: number; ndcg: number }
    answer?: { text: string; citations?: Anchor[]; sent_evidence?: Anchor[]; invalid_citations: number; truncated: boolean; fallback: boolean }
    rows?: Anchor[][]
    elapsed_ms: number
  }
}

export type Channel = { root: string; headers: Record<string, string> }
export type Envelope<T> = { success: boolean; data: T }
export const web: Channel = { root: '/api/v1/quality', headers: {} }
export const statusOf = (e: unknown) => Number((e as { $httpStatus?: number })?.$httpStatus ?? (e as { status?: number })?.status)
export const expired = (e: unknown) => [401, 403, 404, 410].includes(statusOf(e))

export async function query<T>(path: string, signal?: AbortSignal, channel: Channel = web): Promise<T> {
  const res = await get<Envelope<T>>(channel.root + path, { signal, headers: channel.headers })
  return res.data
}

export async function submit<T = RecordID>(path: string, body: unknown, options: {
  method?: 'put' | 'post' | 'delete' | 'patch'
  version?: number
  channel?: Channel
  signal?: AbortSignal
  key?: string
} = {}): Promise<T> {
  const { method = 'post', signal, channel = web, version } = options
  const headers: Record<string, string> = { ...channel.headers, 'Idempotency-Key': options.key ?? generateUUID() }
  if (version !== undefined) headers['If-Match'] = '"' + version + '"'
  const config = { signal, headers, timeout: 60000 }
  const request = { post, put, patch, delete: del }[method]
  const res = await request<Envelope<T>>(channel.root + path, body ?? {}, config)
  return res.data
}
