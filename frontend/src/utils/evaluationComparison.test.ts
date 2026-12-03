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
