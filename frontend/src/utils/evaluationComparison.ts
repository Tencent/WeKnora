import type { EvaluationRun } from '@/api/evaluation'

// Comparisons retain an explicit corpus/config check; missing results never
// become zero scores. Algorithm and engine revision may differ intentionally.
// These are configuration-compatible observation snapshots, not a controlled
// experiment: the retained contract does not pin shared index statistics.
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
  const negativeA=a.detail?.metric?.retrieval_negative_metrics, negativeB=b.detail?.metric?.retrieval_negative_metrics
  const contract='retrieval-no-answer-v1'
  if (negativeA || negativeB || a.config.retrieval_expectation_contract || b.config.retrieval_expectation_contract) {
    if (!negativeA || !negativeB || [a,b].some(run=>run.config.retrieval_expectation_contract!==contract)) return null
    for (const [run,negative] of [[a,negativeA],[b,negativeB]] as const) {
      const {evaluated_no_answer_count:n,false_positive_count:fp,true_negative_count:tn,answerable_evaluated_count:p,false_positive_rate:rate}=negative
      if (negative.contract_version!==contract || ![n,fp,tn,p].every(Number.isSafeInteger)
          || n<=0 || fp<0 || tn<0 || p<0 || fp+tn!==n || n+p!==run.total
          || rate===undefined || !Number.isFinite(rate) || Math.abs(rate-fp/n)>1e-12
          || run.detail?.metric?.positive_metrics_applicable!==(p>0)) return null
    }
    if (negativeA.evaluated_no_answer_count!==negativeB.evaluated_no_answer_count) return null
  }
  const positive=a.detail?.metric?.positive_metrics_applicable!==false && b.detail?.metric?.positive_metrics_applicable!==false
  const rows=(positive?Object.keys(left):[]).filter(key=>Number.isFinite(left[key])&&Number.isFinite(right[key]))
    .map(key=>({key,baseline:left[key]!,candidate:right[key]!,delta:right[key]!-left[key]!}))
  if (negativeA && negativeB) rows.push({key:'no_answer_false_positive_rate_lower_is_better',
    baseline:negativeA.false_positive_rate!,candidate:negativeB.false_positive_rate!,
    delta:negativeB.false_positive_rate!-negativeA.false_positive_rate!})
  return rows
}
