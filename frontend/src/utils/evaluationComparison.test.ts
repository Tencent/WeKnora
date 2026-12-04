import assert from 'node:assert/strict'
import test from 'node:test'
import { comparisonRows } from './evaluationComparison.ts'
import type { EvaluationRun } from '../api/evaluation.ts'
function run(mode:'hybrid'|'rerank'):EvaluationRun {
 return { id:mode,state:'succeeded',control:'run',total:2,finished:2,created_at:'',
  pipeline_step_budget:3,pipeline_steps_started:3,
  config:{mode,dataset_id:'jsonl:spec:version',knowledge_base_id:'',top_k:5,max_questions:20,max_output_tokens:256,model_config_hash:'frozen',rerank_diagnostics_required:mode==='rerank',search_errors_required:true},
  detail:{metric:{retrieval_metrics:{recall:.5,mrr:.25},generation_metrics:{}}},
 }
}
test('A/B exposes the actual metric delta for comparable completed runs',()=>{
 const a=run('hybrid'),b=run('rerank')
 b.detail!.metric!.retrieval_metrics.recall=1
 assert.deepEqual(comparisonRows(a,b)?.find(r=>r.key==='recall'),{key:'recall',baseline:.5,candidate:1,delta:.5})
})

test('A/B retains history but refuses legacy rerank scores without execution evidence',()=>{
 const a=run('hybrid'),b=run('rerank')
 b.config.rerank_diagnostics_required=undefined
 assert.equal(comparisonRows(a,b),null)
 assert.equal(comparisonRows(b,a),null)
 assert.equal(b.state,'succeeded')
 b.config.rerank_diagnostics_required=false
 assert.equal(comparisonRows(a,b),null)
})

test('A/B retains but does not score historical runs with unverified retrieval degradation',()=>{
 const a=run('hybrid'),b=run('hybrid')
 b.config.search_errors_required=undefined
 assert.equal(comparisonRows(a,b),null)
 assert.equal(b.state,'succeeded')
})
test('A/B refuses incomplete results or different fixed material rather than inventing zeros',()=>{
 for(const change of [
  (r:EvaluationRun)=>{r.state='failed'},
  (r:EvaluationRun)=>{r.config.dataset_id='different-version'},
  (r:EvaluationRun)=>{r.config.model_config_hash='rotated'},
  (r:EvaluationRun)=>{r.config.model_config_hash=undefined},
  (r:EvaluationRun)=>{r.config.top_k=10},
  (r:EvaluationRun)=>{r.total=1},
  (r:EvaluationRun)=>{r.detail=undefined},
 ]){
  const a=run('hybrid'),b=run('rerank');change(b);assert.equal(comparisonRows(a,b),null)
 }
})

function negativeRun(fp:number,positive=0):EvaluationRun {
 const r=run('hybrid');r.total=2+positive;r.finished=r.total
 r.config.retrieval_expectation_contract='retrieval-no-answer-v1'
 r.detail!.metric!.positive_metrics_applicable=positive>0
 r.detail!.metric!.retrieval_negative_metrics={contract_version:'retrieval-no-answer-v1',
  evaluated_no_answer_count:2,false_positive_count:fp,true_negative_count:2-fp,
  false_positive_rate:fp/2,answerable_evaluated_count:positive}
 return r
}

test('all-negative A/B exposes lower-is-better false-positive rate without fake positive scores',()=>{
 const rows=comparisonRows(negativeRun(2),negativeRun(1))
 assert.deepEqual(rows,[{key:'no_answer_false_positive_rate_lower_is_better',baseline:1,candidate:.5,delta:-.5}])
})

test('negative A/B refuses missing, unverified, incomplete and inconsistent observations',()=>{
 for(const change of [
  (r:EvaluationRun)=>{r.config.retrieval_expectation_contract=undefined},
  (r:EvaluationRun)=>{r.detail!.metric!.retrieval_negative_metrics=undefined},
  (r:EvaluationRun)=>{r.detail!.metric!.retrieval_negative_metrics!.evaluated_no_answer_count=0},
  (r:EvaluationRun)=>{r.detail!.metric!.retrieval_negative_metrics!.false_positive_rate=undefined},
  (r:EvaluationRun)=>{r.detail!.metric!.retrieval_negative_metrics!.false_positive_rate=0},
  (r:EvaluationRun)=>{r.detail!.metric!.positive_metrics_applicable=true},
 ]){
  const a=negativeRun(2),b=negativeRun(1);change(b);assert.equal(comparisonRows(a,b),null)
 }
})

test('mixed A/B preserves positive metrics and reports negative metrics separately',()=>{
 const rows=comparisonRows(negativeRun(2,1),negativeRun(1,1))!
 assert.equal(rows.find(r=>r.key==='recall')?.baseline,.5)
 assert.equal(rows.find(r=>r.key==='no_answer_false_positive_rate_lower_is_better')?.delta,-.5)
})
