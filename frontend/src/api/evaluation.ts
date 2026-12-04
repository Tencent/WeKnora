import { get, post } from '@/utils/request'

export interface DatasetVersion {
  dataset_id: string; version: string; question_count: number; passage_count: number
}
export interface EvaluationConfig {
  dataset_id: string; mode: 'bm25'|'vector'|'hybrid'|'rerank'|'rag'; knowledge_base_id: string
  max_questions: number; max_output_tokens: number; top_k: number
  engine_revision?: string; model_config_hash?: string
  rerank_diagnostics_required?: boolean
  search_errors_required?: boolean
  retrieval_expectation_contract?: string
}
export interface RetrievalNegativeMetrics {
  contract_version: string; evaluated_no_answer_count: number; false_positive_count: number
  true_negative_count: number; false_positive_rate?: number; answerable_evaluated_count: number
}
export interface EvaluationRun {
  id: string; state: string; control: string; total: number; finished: number; error_code?: string
  revision?: number
  config: EvaluationConfig; created_at: string; pipeline_steps_started: number; pipeline_step_budget: number
  detail?: { metric?: {
    retrieval_metrics: Record<string,number>; generation_metrics: Record<string,number>
    retrieval_negative_metrics?: RetrievalNegativeMetrics; positive_metrics_applicable?: boolean
  } }
}
export interface EvaluationItem {
  index: number; state: string; error_code?: string; latency_ms: number
  run_id?: string; invocation_id?: string
  input: unknown; outcome: unknown
}
const root='/api/v1/evaluation'
export const evaluationAPI = {
  datasets: () => get<{data:DatasetVersion[]}>(root+'/datasets'),
  importDataset: (dataset_id:string,questions_jsonl:string,corpus_jsonl:string) =>
    post<{evaluation_dataset_id:string}>(root+'/datasets',{dataset_id,questions_jsonl,corpus_jsonl}),
  exportDataset: (d:DatasetVersion) => get<{data:{questions_jsonl:string;corpus_jsonl:string}}>(root+'/datasets/'+encodeURIComponent(d.dataset_id)+'/versions/'+d.version),
  list: (before='') => get<{data:EvaluationRun[];next_cursor?:string}>(root+'/runs'+(before?'?before='+encodeURIComponent(before):'')),
  start: (config:EvaluationConfig,idempotency_key:string) => post<{data:EvaluationRun}>(root+'/runs',{...config,idempotency_key}),
  detail: (id:string,offset=0) => get<{data:EvaluationRun;items:EvaluationItem[]}>(root+'/runs/'+encodeURIComponent(id)+'?offset='+offset),
  control: (id:string,action:string) => post<{data:EvaluationRun}>(root+'/runs/'+encodeURIComponent(id)+'/control',{action}),
}

export { comparisonRows } from '@/utils/evaluationComparison'
