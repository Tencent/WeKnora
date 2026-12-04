import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test, type TestContext } from 'node:test'
import * as vue from 'vue'
import { renderToString } from '@vue/server-renderer'
import { compileScript, parse } from '@vue/compiler-sfc'
import { fixture } from '../../test-utils/vueFixture.ts'
import type { EvaluationItem } from '../../api/evaluation.ts'

async function render(t:TestContext, input:unknown, outcome:unknown, index=0) {
  const {descriptor}=parse(readFileSync(new URL('./EvaluationItemAnalysis.vue',import.meta.url),'utf8'))
  const source=compileScript(descriptor,{id:'evaluation-item-analysis',inlineTemplate:true}).content
  const component=fixture(t).evaluate(source,{vue}).default
  const item:EvaluationItem={index,state:'completed',latency_ms:10,input,outcome}
  return renderToString(vue.createSSRApp(component,{item}))
}

test('analysis renders exact saved order, scores, row identities and escaped source text',async t=>{
  const html=await render(t,{
    qa:{Question:'legacy question',Answer:'legacy answer'},
    standard_evidence:{question:'spec question',reference_answer:'00123, 12.50%',expected_access:'allow',
      expected_citations:[{document_id:'versioned-doc',document_version:'v4'}]},
  },{
    search:[{id:'zero-score',knowledge_id:'doc',knowledge_title:'first title',content:'<script>alert(1)</script>',
      score:0,chunk_type:'table',parent_chunk_id:'parent',source_locators:[{type:'sheet',sheet:'规格',row_start:12}]},
      {id:'negative-score',score:-1,content:'00123, 12.50%'}],
    rerank:[{id:'negative-score',score:.75},{id:'zero-score',score:0}],citation_bodies:[],
    answer:'retained answer',generation_executed:true,usage_observed:true,usage:{total_tokens:7},
  })
  assert.ok(html.includes('spec question') && html.includes('00123, 12.50%'))
  assert.ok(html.includes('versioned-doc') && html.includes('v4') && html.includes('row_start'))
  const initial=html.slice(html.indexOf('初始召回'),html.indexOf('保存的排序结果'))
  assert.ok(initial.indexOf('zero-score')<initial.indexOf('negative-score'))
  assert.ok(initial.includes('>0<br>') && initial.includes('>-1<br>'))
  assert.ok(initial.includes('parent') && initial.includes('table') && initial.includes('规格'))
  assert.ok(html.includes('&lt;script&gt;alert(1)&lt;/script&gt;'))
  assert.ok(!html.includes('<script>') && !html.includes('<a '))
  assert.ok(html.includes('已报告用量') && html.includes('total_tokens'))
})

test('analysis distinguishes saved empty lists from absent historical observations',async t=>{
  const html=await render(t,{Question:'historical question',Answer:'historical answer'},
    {search:[],rerank:null,usage_observed:false,usage:{total_tokens:0}})
  assert.ok(html.includes('historical question') && html.includes('historical answer'))
  assert.ok(html.includes('已记录空列表') && html.includes('不能推断该步骤已执行'))
  assert.ok(html.includes('用量未观测，不能据此计算费用'))
  assert.ok(!html.includes('已报告用量') && html.includes('答案生成：未记录'))
})

test('analysis retains malformed ranking positions and real failure diagnostics',async t=>{
  const html=await render(t,null,{search:[null,{id:'position-two',score:'0.9'}],
    failure_reason:'<provider failed>',rerank_skipped_no_candidates:true,
    rerank_diagnostics:{executed:false,reason:'no_candidates'}})
  assert.ok(html.includes('条目格式无法识别') && html.includes('>2</td>'))
  assert.ok(html.includes('分数未记录') && html.includes('&lt;provider failed&gt;'))
  assert.ok(html.includes('无候选，跳过 Rerank') && html.includes('no_candidates'))
})

test('corpus receipts retain raw inputs without inventing question or generation results',async t=>{
  const html=await render(t,{corpus_sha256:'fixed-corpus'},{knowledge_id:'isolated-only'},-1)
  assert.ok(html.includes('fixed-corpus') && html.includes('isolated-only'))
  assert.ok(!html.includes('实际答案') && !html.includes('已记录执行'))
})

test('no-answer analysis shows only verified negative receipts and never labels missing data a true negative',async t=>{
 const input={standard_evidence:{kind:'no-answer',question:'fixture unknown specification'}}
 const receipt={contract_version:'retrieval-no-answer-v1',kind:'no-answer',expectation:'empty-final-ranking',
  evaluated:true,initial_candidate_count:1,final_returned_slots:0,false_positive:false}
 await t.test('verified',async child=>{
  const html=await render(child,input,{generation_executed:false,retrieval_expectation:receipt})
  assert.ok(html.includes('正确空结果（TN）'))
 })
 await t.test('absent',async child=>{
  const html=await render(child,input,{generation_executed:false})
  assert.ok(html.includes('不计为正确空结果'))
  assert.ok(!html.includes('正确空结果（TN）'))
 })
 await t.test('corrupt',async child=>{
  const html=await render(child,input,{generation_executed:false,retrieval_expectation:{...receipt,final_returned_slots:1}})
  assert.ok(!html.includes('正确空结果（TN）'))
 })
})
