import type { EvaluationRun } from '@/api/evaluation'

// Comparisons retain an explicit corpus/config check; missing results never
// become zero scores. Algorithm and engine revision may differ intentionally.
export function comparisonRows(a?:EvaluationRun,b?:EvaluationRun) {
  if (!a || !b || !a.config.model_config_hash || !b.config.model_config_hash || a.total!==b.total || a.state!=='succeeded' || b.state!=='succeeded') return null
  if ([a,b].some(run=>run.config.search_errors_required!==true)) return null
  // Older explicit rerank runs may have silently used retrieval-order fallback.
  // Keep their history, but do not present unverified execution as a comparable score.
  if ([a,b].some(run=>run.config.mode==='rerank' && run.config.rerank_diagnostics_required!==true)) return null
  if (a.config.dataset_id!==b.config.dataset_id || a.config.model_config_hash!==b.config.model_config_hash
      || a.config.top_k!==b.config.top_k || a.config.max_output_tokens!==b.config.max_output_tokens) return null
  const left=a.detail?.metric?.retrieval_metrics, right=b.detail?.metric?.retrieval_metrics
  if (!left || !right) return null
  return Object.keys(left).filter(key=>Number.isFinite(left[key])&&Number.isFinite(right[key]))
    .map(key=>({key,baseline:left[key]!,candidate:right[key]!,delta:right[key]!-left[key]!}))
}
