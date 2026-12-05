<template>
  <div class="item-analysis">
    <template v-if="item.index>=0">
      <h3>标准问题与答案</h3>
      <p>{{ question || '问题未记录' }}</p>
      <pre>{{ reference || '标准答案未记录' }}</pre>
      <details v-if="standard"><summary>标准证据、版本与权限预期</summary><pre>{{ json(standard) }}</pre></details>
      <section v-if="standard?.kind==='no-answer'">
        <h3>无答案检索：预期最终排名为空</h3>
        <p v-if="negative?.evaluated===true && item.state==='completed' && !failure">
          最终返回 {{ negative.final_returned_slots }} 个名额；{{ negative.false_positive===true?'误召回（FP）':'正确空结果（TN）' }}。
        </p>
        <p v-else>未获得可验证的成功检索回执，不计为正确空结果。</p>
        <p>该指标只判断检索是否返回内容，不代表模型正确拒答或权限隔离验收。</p>
      </section>
      <p v-if="failure" role="alert">失败原因：{{ failure }}</p>
      <template v-for="group in groups" :key="group.key">
        <h3>{{ group.label }}</h3>
        <p v-if="!group.rows">未记录列表；不能推断该步骤已执行。</p>
        <p v-else-if="!group.rows.length">已记录空列表。</p>
        <table v-else><thead><tr><th>保存顺序</th><th>文档 / Chunk</th><th>分数 / 类型</th><th>正文与定位</th></tr></thead>
          <tbody><tr v-for="(row,index) in group.rows" :key="index">
            <td>{{ index+1 }}</td>
            <template v-if="record(row)">
              <td>{{ text(record(row)?.knowledge_title) || text(record(row)?.knowledge_filename) || '标题未记录' }}
                <br>文档：{{ text(record(row)?.knowledge_id) || '未记录' }}
                <br>Chunk：{{ text(record(row)?.id) || '未记录' }}
                <br>父块：{{ text(record(row)?.parent_chunk_id) || '未记录' }}</td>
              <td>{{ score(record(row)?.score) }}<br>{{ text(record(row)?.chunk_type) || '类型未记录' }}</td>
              <td><details><summary>查看保存正文与来源</summary>
                <pre>{{ text(record(row)?.content) || '正文未记录' }}</pre>
                <pre>{{ json(record(row)?.source_locators) }}</pre>
                <p>数据集来源绑定：{{ originStatus(group.origins?.[index],row) }}</p>
                <pre v-if="boundOrigin(group.origins?.[index],row)">{{ json(boundOrigin(group.origins?.[index],row)) }}</pre>
              </details></td>
            </template>
            <td v-else colspan="3">条目格式无法识别；详见原始回执。</td>
          </tr></tbody>
        </table>
      </template>
      <h3>实际答案与执行信息</h3>
      <pre>{{ text(observed.answer) || '未保存答案正文' }}</pre>
      <p>答案生成：{{ observed.generation_executed===true?'已记录执行':observed.generation_executed===false?'已记录未执行':'未记录' }}。
        保存顺序与分数来自原始回执，不表示自动判定答案或引用正确。</p>
      <details v-if="observed.rerank_diagnostics"><summary>Rerank 执行诊断</summary><pre>{{ json(observed.rerank_diagnostics) }}</pre></details>
      <p v-if="observed.rerank_skipped_no_candidates===true">回执标记：无候选，跳过 Rerank。</p>
      <pre v-if="observed.usage_observed===true">已报告用量：{{ json(observed.usage) }}</pre>
      <p v-else>用量未观测，不能据此计算费用。</p>
    </template>
    <details><summary>原始标准输入与完整回执</summary>
      <h3>标准输入</h3><pre>{{ json(item.input) }}</pre>
      <h3>完整回执</h3><pre>{{ json(item.outcome) }}</pre>
    </details>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { EvaluationItem } from '@/api/evaluation'
const props=defineProps<{
  item:EvaluationItem;originManifest?:unknown;runId?:string;tenantId?:number|string;datasetId?:string
}>()
function record(value:unknown):Record<string,unknown>|undefined {
  return value!==null && typeof value==='object' && !Array.isArray(value)?value as Record<string,unknown>:undefined
}
const text=(value:unknown)=>typeof value==='string'?value:''
const score=(value:unknown)=>typeof value==='number' && Number.isFinite(value)?String(value):'分数未记录'
const json=(value:unknown)=>JSON.stringify(value,null,2) ?? '未记录'
function boundOrigin(value:unknown,row:unknown):Record<string,unknown>|undefined {
  const resolution=record(value),manifest=record(props.originManifest)
  const index=resolution?.manifest_entry
  if(resolution?.status!=='verified_stored_chunk' || typeof index!=='number' || !Number.isSafeInteger(index) || index<0
      || manifest?.contract!=='evaluation-passage-origin-v1' || !props.runId || manifest.run_id!==props.runId
      || props.item.run_id!==props.runId
      || typeof manifest.tenant_id!=='number' || !Number.isSafeInteger(manifest.tenant_id)
      || String(manifest.tenant_id)!==String(props.tenantId) || manifest.dataset_reference!==props.datasetId
      || manifest.knowledge_base_id!==text(record(row)?.knowledge_base_id)
      || manifest.knowledge_id!==text(record(row)?.knowledge_id)
      || !Array.isArray(manifest.entries))return
  const entry=record(manifest.entries[index]),origin=record(entry?.origin)
  if(entry?.chunk_id!==resolution.chunk_id || resolution.chunk_id!==text(record(row)?.id)
      || origin?.contract!==manifest.contract || origin.dataset_reference!==manifest.dataset_reference)return
  return origin
}
function originStatus(value:unknown,row:unknown):string {
  const status=text(record(value)?.status)
  if(status==='verified_stored_chunk' && !boundOrigin(value,row))return '来源回执未加载或不匹配'
  const labels:Record<string,string>={
    verified_stored_chunk:'已核对存储块；来源为数据集声明',
    not_recorded:'未记录',
    missing_result:'召回条目为空',
    unbound_result:'未绑定到本次语料',
    expanded_or_changed_body:'正文已扩展或变化，请查看独立引用',
    origin_metadata_mismatch:'来源元数据不匹配',
  }
  return labels[status] || (status?'状态无法识别':'未记录')
}
const input=computed(()=>record(props.item.input) || {})
const standard=computed(()=>record(input.value.standard_evidence))
const qa=computed(()=>record(input.value.qa) || input.value)
const question=computed(()=>text(standard.value?.question) || text(qa.value.Question) || text(qa.value.question))
const reference=computed(()=>text(standard.value?.reference_answer) || text(qa.value.Answer) || text(qa.value.answer))
const observed=computed(()=>record(props.item.outcome) || {})
const negative=computed(()=>{
  const value=record(observed.value.retrieval_expectation)
  if (!value || value.contract_version!=='retrieval-no-answer-v1' || value.kind!=='no-answer'
      || value.expectation!=='empty-final-ranking' || value.evaluated!==true
      || observed.value.generation_executed!==false
      || typeof value.final_returned_slots!=='number' || !Number.isSafeInteger(value.final_returned_slots)
      || value.final_returned_slots<0 || value.false_positive!==(value.final_returned_slots>0)) return undefined
  return value
})
const failure=computed(()=>text(observed.value.failure_reason) || props.item.error_code || '')
const groups=computed(()=>[
  {key:'search',originKey:'search_origins',label:'初始召回'},
  {key:'rerank',originKey:'rerank_origins',label:'保存的排序结果'},
  {key:'citation_bodies',originKey:'citation_origins',label:'独立引用正文'},
].map(group=>({...group,
  rows:Array.isArray(observed.value[group.key])?observed.value[group.key] as unknown[]:undefined,
  origins:Array.isArray(observed.value[group.originKey])?observed.value[group.originKey] as unknown[]:undefined,
})))
</script>

<style scoped>
.item-analysis{margin:12px 0;padding:14px;border:1px solid var(--td-component-stroke);border-radius:var(--app-radius-md)}
h3{font-size:var(--app-text-base);margin-top:16px}p,summary{font-size:var(--app-text-md);line-height:1.8}summary{cursor:pointer}
table{width:100%;border-collapse:collapse;font-size:var(--app-text-md)}th,td{padding:10px;text-align:left;vertical-align:top;border-bottom:1px solid var(--td-component-stroke);overflow-wrap:anywhere}
pre{white-space:pre-wrap;overflow-wrap:anywhere;max-height:400px;overflow:auto;padding:10px;background:var(--td-bg-color-secondarycontainer);font-size:var(--app-text-sm)}
[role=alert]{color:var(--td-error-color)}
</style>
