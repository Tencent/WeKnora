<template>
  <main class="evaluation-center">
    <header><div><h1>企业评测中心</h1><p>固定语料版本与检索配置，保留实际召回、答案和任务历史。</p></div>
      <t-button :loading="busy" variant="outline" @click="refresh">刷新</t-button></header>
    <t-alert v-if="error" theme="error" :message="error" />
    <t-alert theme="info" message="BM25、Vector、Hybrid、Rerank 支持有答案与无答案检索题，RAG 仅支持有答案题。Wiki、MCP 和权限评测尚未开放。暂停在当前调用结束后生效，未知结果不会自动重放。" />
    <section class="setup">
      <h2>数据集与运行配置</h2>
      <div class="fields">
        <label>数据集版本<select v-model="config.dataset_id"><option value="">请选择</option>
          <option v-for="d in datasets" :key="key(d)" :value="key(d)">{{ d.dataset_id }} · {{ d.version.slice(0,12) }} · {{ d.question_count }} 题</option></select></label>
        <label>模式<select v-model="config.mode"><option v-for="m in modes" :key="m" :value="m">{{ m }}</option></select></label>
        <label>配置模板知识库（可选）<select v-model="config.knowledge_base_id"><option value="">继承企业默认模型</option>
          <option v-for="kb in knowledgeBases" :key="kb.id" :value="kb.id">{{ kb.name }}</option></select></label>
        <label>题数预算<input v-model.number="config.max_questions" type="number" min="1" max="300"></label>
        <label>TopK<input v-model.number="config.top_k" type="number" min="1" max="20"></label>
        <label>每题最大输出 Token<input v-model.number="config.max_output_tokens" type="number" min="32" max="1024"></label>
      </div>
      <p>只在新建的隔离知识库中索引完整语料（含干扰材料），不复制或重建业务知识库。全局最多 2 个运行任务，每任务最多 2 题并发；语料最多 1000 段、1 MiB。</p>
      <p>题数、输出上限和流水线步骤不等于物理模型调用次数或费用上限。Embedding、Rerank 及答案生成可能产生费用；当前不提供金额预算承诺。</p>
      <t-button :disabled="!config.dataset_id || busy" :loading="busy" @click="start">启动隔离评测</t-button>
      <p v-if="pendingKey">本次请求标识已保留。请求异常时再次启动会复用该标识，避免网络重试重复创建任务。</p>
      <details><summary>导入 / 导出 JSONL 版本</summary>
        <label>数据集名称<input v-model="importName" maxlength="64"></label>
        <label>问题 JSONL<input type="file" accept=".jsonl,.json" @change="readFile($event,'questions')"></label>
        <label>完整语料 JSONL<input type="file" accept=".jsonl,.json" @change="readFile($event,'corpus')"></label>
        <t-button :disabled="!questions || !corpus || busy" @click="importDataset">校验并导入</t-button>
        <t-button variant="outline" :disabled="!config.dataset_id || busy" @click="exportDataset">导出所选版本</t-button>
      </details>
    </section>
    <section><h2>任务历史（最近 100 条）</h2>
      <table><thead><tr><th>任务 / 语料</th><th>模式 / 版本</th><th>状态 / 进度</th><th>操作</th></tr></thead><tbody>
        <tr v-for="run in runs" :key="run.id">
          <td>{{ run.id.slice(0,8) }}<br>{{ run.config.dataset_id.slice(0,55) }}</td>
          <td>{{ run.config.mode }}<br>{{ run.config.engine_revision?.slice(0,12) }}</td>
          <td>{{ run.state }} · {{ run.finished }}/{{ run.total }}<br>{{ run.error_code }}</td>
          <td><t-button size="small" variant="text" @click="select(run.id)">逐题分析</t-button>
            <t-button v-if="run.state==='running' && run.control!=='pause'" size="small" variant="text" @click="control(run.id,'pause')">暂停</t-button>
            <t-button v-if="canResume(run)" size="small" variant="text" @click="control(run.id,'resume')">恢复 / 安全重试</t-button>
            <t-button v-if="['queued','running','paused'].includes(run.state)" size="small" variant="text" @click="control(run.id,'cancel')">取消</t-button></td>
        </tr></tbody></table>
      <div class="pager">
        <t-button variant="outline" :disabled="!historyStack.length || historyLoading || busy" @click="previousHistory">较新任务</t-button>
        <span>历史第 {{ historyStack.length+1 }} 页 · 本页 {{ runs.length }} 项</span>
        <t-button variant="outline" :disabled="!historyNext || historyLoading || busy" @click="nextHistory">更早任务</t-button>
      </div>
      <p v-if="!runs.length">尚无任务。构建、单元测试和生成题目不会计为真实业务评测完成。</p>
    </section>
    <section v-if="selected"><h2>逐题诊断 · {{ selected.id.slice(0,8) }}</h2>
      <div v-if="selected.detail?.metric?.retrieval_negative_metrics" class="negative-summary">
        <h3>无答案检索结果</h3>
        <p>已评估 {{ selected.detail.metric.retrieval_negative_metrics.evaluated_no_answer_count }} 题；
          误召回 {{ selected.detail.metric.retrieval_negative_metrics.false_positive_count }}，
          正确空结果 {{ selected.detail.metric.retrieval_negative_metrics.true_negative_count }}；
          误召回率 {{ negativeRate(selected.detail.metric.retrieval_negative_metrics.false_positive_rate) }}（越低越好）。</p>
        <p v-if="selected.detail.metric.positive_metrics_applicable===false">本任务全部为无答案题，正例 Precision、Recall、MRR 等指标不适用。</p>
      </div>
      <p>{{ selected.state }} · 已启动 {{ selected.pipeline_steps_started }}/{{ selected.pipeline_step_budget }} 个流水线步骤（含一次语料索引）。</p>
      <details v-for="item in items" :key="item.index"><summary>{{ item.index===-1?'语料索引':'问题 '+(item.index+1) }} · {{ item.state }} · {{ item.latency_ms }} ms · {{ item.error_code }}</summary>
        <EvaluationItemAnalysis :item="item" :origin-manifest="originManifest" :run-id="selected.id"
          :tenant-id="auth.effectiveTenantId ?? undefined" :dataset-id="selected.config.dataset_id" />
      </details>
      <div class="pager"><t-button variant="outline" :disabled="offset===0" @click="select(selected.id,Math.max(0,offset-20))">上一页</t-button>
        <span>{{ offset+1 }}–{{ offset+items.length }}</span><t-button variant="outline" :disabled="items.length<20" @click="select(selected.id,offset+20)">下一页</t-button></div>
    </section>
    <section><h2>A/B 对比</h2>
      <label>基线<select v-model="baseline"><option value="">请选择</option><option v-for="r in completed" :key="r.id" :value="r.id">{{ r.id.slice(0,8) }} · {{ r.config.mode }}</option></select></label>
      <label>候选<select v-model="candidate"><option value="">请选择</option><option v-for="r in completed" :key="r.id" :value="r.id">{{ r.id.slice(0,8) }} · {{ r.config.mode }}</option></select></label>
      <t-button variant="outline" :disabled="!comparison?.length || busy" :loading="busy" @click="exportReport">导出 A/B 报告</t-button>
      <p>报告包含已保存的逐题标准证据、召回、排序、引用、答案和延迟，仅供当前授权范围内使用。导出不会重新执行评测或调用模型。</p>
      <p>仅比较同语料版本、模型配置、TopK 和输出上限、且执行严格检索错误校验的成功任务。Rerank 任务还需保留可验证的排序执行诊断；无法验证检索或排序执行的历史任务继续保留，不自动重跑。检索指标为隔离语料结果；答案正确性、引用准确性和业务质量仍需对应专项验收。</p>
      <p class="comparison-caution">共享检索索引的统计环境尚未记录，指标差值不能直接归因于算法版本；单次顺序运行的延迟差异也不代表性能提升。成功任务会尝试清理临时索引，已保存结果是历史观测快照。</p>
      <table v-if="comparison"><thead><tr><th>检索指标快照</th><th>基线</th><th>候选</th><th>观测差值</th></tr></thead><tbody>
        <tr v-for="row in comparison" :key="row.key"><td>{{ row.key }}</td><td>{{ row.baseline.toFixed(4) }}</td><td>{{ row.candidate.toFixed(4) }}</td><td>{{ row.delta.toFixed(4) }}</td></tr>
      </tbody></table><p v-else>请选择配置可比且已完成的两个任务。</p>
    </section>
  </main>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { evaluationAPI, comparisonRows, type DatasetVersion, type EvaluationConfig, type EvaluationRun, type EvaluationItem } from '@/api/evaluation'
import { listKnowledgeBases } from '@/api/knowledge-base'
import { evaluationABReport } from '@/utils/evaluationReport'
import EvaluationItemAnalysis from '@/views/evaluation/EvaluationItemAnalysis.vue'
const auth=useAuthStore()
const allowed=computed(()=>auth.isSystemAdmin || ['owner','admin'].includes(auth.currentTenantRole))
const datasets=ref<DatasetVersion[]>([]), runs=ref<EvaluationRun[]>([]), knowledgeBases=ref<{id:string;name:string}[]>([])
const selected=ref<EvaluationRun>(), items=ref<EvaluationItem[]>([]), offset=ref(0)
const originManifest=ref<unknown>()
const busy=ref(false), error=ref(''), pendingKey=ref(''), pendingFingerprint=ref('')
const baselineRun=ref<EvaluationRun>(), candidateRun=ref<EvaluationRun>()
const historyBefore=ref(''), historyNext=ref(''), historyStack=ref<string[]>([]), historyLoading=ref(false)
const baseline=ref(''), candidate=ref(''), importName=ref(''), questions=ref(''), corpus=ref('')
const modes=['bm25','vector','hybrid','rerank','rag'] as const
const config=reactive<EvaluationConfig>({dataset_id:'',mode:'hybrid',knowledge_base_id:'',max_questions:20,max_output_tokens:256,top_k:5})
const completed=computed(()=>Array.from(new Map([
  ...runs.value, ...[baselineRun.value,candidateRun.value].filter((r):r is EvaluationRun=>!!r),
].filter(r=>r.state==='succeeded').map(r=>[r.id,r] as const)).values()))
const comparisonRun=(id:string)=>runs.value.find(r=>r.id===id) || [baselineRun.value,candidateRun.value].find(r=>r?.id===id)
watch([baseline,candidate,runs],()=>{
  baselineRun.value=comparisonRun(baseline.value)
  candidateRun.value=comparisonRun(candidate.value)
},{flush:'sync'})
const comparison=computed(()=>baseline.value===candidate.value?null:comparisonRows(comparisonRun(baseline.value),comparisonRun(candidate.value)))
const key=(d:DatasetVersion)=>'jsonl:'+d.dataset_id+':'+d.version
const negativeRate=(rate:unknown)=>typeof rate==='number' && Number.isFinite(rate)?(100*rate).toFixed(2)+'%':'未评估'
const canResume=(r:EvaluationRun)=>r.control==='pause' || ['queued','failed','needs_review'].includes(r.state)
function fail(e:unknown){error.value=(e as {message?:string})?.message || '操作失败，请查看任务状态后重试。'}
let scopeEpoch=0, listVersion=0, detailVersion=0, modelVersion=0, writeVersion=0, pendingReads=0
let disposed=false
const fileVersion={questions:0,corpus:0}
const current=(scope:number)=>!disposed && allowed.value && scope===scopeEpoch
type WriteTicket={scope:number;version:number}
function beginWrite():WriteTicket|undefined {
  if(!current(scopeEpoch) || busy.value)return
  busy.value=true
  error.value=''
  return {scope:scopeEpoch,version:++writeVersion}
}
const currentWrite=(ticket:WriteTicket)=>current(ticket.scope) && ticket.version===writeVersion
function finishWrite(ticket:WriteTicket){if(currentWrite(ticket))busy.value=false}
async function refresh(){await loadHistory(historyBefore.value,[...historyStack.value])}
async function nextHistory(){
  if(historyLoading.value || busy.value || !historyNext.value)return
  await loadHistory(historyNext.value,[...historyStack.value,historyBefore.value])
}
async function previousHistory(){
  if(historyLoading.value || busy.value || !historyStack.value.length)return
  const stack=[...historyStack.value], before=stack.pop()!
  await loadHistory(before,stack)
}
async function loadHistory(before:string,stack:string[]){
  const scope=scopeEpoch, version=++listVersion
  if(!current(scope))return
  pendingReads++;historyLoading.value=true
  try{
    const [d,r]=await Promise.all([evaluationAPI.datasets(),evaluationAPI.list(before)])
    if(!current(scope) || version!==listVersion)return
    datasets.value=d.data||[];runs.value=r.data||[]
    historyBefore.value=before;historyStack.value=stack;historyNext.value=r.next_cursor||''
    if(selected.value)await select(selected.value.id,offset.value)
  }catch(e){if(current(scope) && version===listVersion)fail(e)}finally{pendingReads--;if(current(scope) && version===listVersion)historyLoading.value=false}
}
async function loadKnowledgeBases(){
  const scope=scopeEpoch, version=++modelVersion
  if(!current(scope))return
  try{
    const r=await listKnowledgeBases()
    if(current(scope) && version===modelVersion)knowledgeBases.value=r.data||[]
  }catch(e){if(current(scope) && version===modelVersion)fail(e)}
}
async function select(id:string,page=0){
  const scope=scopeEpoch, version=++detailVersion
  if(!current(scope))return
  try{
    const r=await evaluationAPI.detail(id,page)
    if(!current(scope) || version!==detailVersion)return
    if(r.data.id!==id)throw new Error('评测任务标识不匹配')
    if(selected.value?.id!==id)originManifest.value=undefined
    const index=r.items.find(item=>item.index===-1 && item.run_id===id)
    if(index){
      const outcome=index.outcome
      originManifest.value=index.state==='completed' && outcome!==null && typeof outcome==='object'
        ?(outcome as Record<string,unknown>).origin_manifest:undefined
    }
    selected.value=r.data;items.value=r.items;offset.value=page
  }catch(e){if(current(scope) && version===detailVersion)fail(e)}
}
async function start(){
  if(!config.dataset_id)return
  const ticket=beginWrite();if(!ticket)return
  try{
    const fingerprint=JSON.stringify(config)
    if(!pendingKey.value || pendingFingerprint.value!==fingerprint){pendingKey.value=crypto.randomUUID();pendingFingerprint.value=fingerprint}
    const r=await evaluationAPI.start({...config},pendingKey.value)
    if(!currentWrite(ticket))return
    pendingKey.value='';await loadHistory('',[])
    if(currentWrite(ticket))await select(r.data.id)
  }catch(e){if(currentWrite(ticket))fail(e)}finally{finishWrite(ticket)}
}
async function control(id:string,action:string){
  const ticket=beginWrite();if(!ticket)return
  try{
    await evaluationAPI.control(id,action)
    if(currentWrite(ticket))await refresh()
  }catch(e){if(currentWrite(ticket))fail(e)}finally{finishWrite(ticket)}
}
async function readFile(event:Event,target:'questions'|'corpus'){
  const scope=scopeEpoch, version=++fileVersion[target]
  if(!current(scope))return
  const file=(event.target as HTMLInputElement).files?.[0];if(!file)return
  if(file.size>8*1024*1024){error.value='每份 JSONL 文件最大 8 MiB';return}
  try{
    const text=await file.text()
    if(!current(scope) || version!==fileVersion[target])return
    if(target==='questions')questions.value=text;else corpus.value=text
  }catch(e){if(current(scope) && version===fileVersion[target])fail(e)}
}
async function importDataset(){
  const ticket=beginWrite();if(!ticket)return
  try{
    const r=await evaluationAPI.importDataset(importName.value,questions.value,corpus.value)
    if(!currentWrite(ticket))return
    config.dataset_id=r.evaluation_dataset_id;await refresh()
  }catch(e){if(currentWrite(ticket))fail(e)}finally{finishWrite(ticket)}
}
async function exportDataset(){
  const d=datasets.value.find(d=>key(d)===config.dataset_id);if(!d)return
  const ticket=beginWrite();if(!ticket)return
  try{
    const {data}=await evaluationAPI.exportDataset(d)
    if(!currentWrite(ticket))return
    for(const [name,text] of [['questions',data.questions_jsonl],['corpus',data.corpus_jsonl]]){
      const url=URL.createObjectURL(new Blob([text!],{type:'application/x-ndjson'}))
      const a=document.createElement('a');a.href=url;a.download=d.dataset_id+'-'+d.version.slice(0,12)+'-'+name+'.jsonl'
      a.click();URL.revokeObjectURL(url)
    }
  }catch(e){if(currentWrite(ticket))fail(e)}finally{finishWrite(ticket)}
}
async function exportReport(){
  const a=comparisonRun(baseline.value), b=comparisonRun(candidate.value)
  if(!a || !b)return
  const ticket=beginWrite();if(!ticket)return
  try{
    const report=await evaluationABReport(a,b,evaluationAPI.detail,()=>currentWrite(ticket),auth.effectiveTenantId ?? undefined)
    if(!currentWrite(ticket))return
    const url=URL.createObjectURL(new Blob([JSON.stringify(report,null,2)],{type:'application/json'}))
    try{
      const link=document.createElement('a');link.href=url
      link.download='knowhub-ab-'+a.id.slice(0,8)+'-'+b.id.slice(0,8)+'.json';link.click()
    }finally{URL.revokeObjectURL(url)}
  }catch(e){if(currentWrite(ticket))fail(e)}finally{finishWrite(ticket)}
}
watch(()=>[auth.effectiveTenantId,allowed.value],()=>{
  // Increment synchronously, including A -> B -> A, before pending promises
  // can write an old workspace's material or clear a newer mutation's lock.
  scopeEpoch++
  datasets.value=[];runs.value=[];selected.value=undefined;items.value=[];knowledgeBases.value=[]
  originManifest.value=undefined
  baseline.value='';candidate.value='';baselineRun.value=undefined;candidateRun.value=undefined
  historyBefore.value='';historyNext.value='';historyStack.value=[];historyLoading.value=false
  config.dataset_id='';config.knowledge_base_id=''
  pendingKey.value='';pendingFingerprint.value='';questions.value='';corpus.value='';importName.value=''
  offset.value=0;busy.value=false;error.value=''
  if(allowed.value){void refresh();void loadKnowledgeBases()}
},{flush:'sync'})

let timer:ReturnType<typeof setInterval>|undefined
onMounted(()=>{
  if(!allowed.value){error.value='仅知识库空间管理员可以访问评测中心。';return}
  void refresh();void loadKnowledgeBases()
  timer=setInterval(()=>{if(!busy.value && pendingReads===0 && !document.hidden)void refresh()},10000)
})
onUnmounted(()=>{disposed=true;scopeEpoch++;if(timer)clearInterval(timer)})
</script>

<style scoped>
.evaluation-center{padding:28px;max-width:1440px;margin:auto;color:var(--td-text-color-primary)}
header{display:flex;justify-content:space-between;align-items:center}h1{font-size:24px}h2{font-size:18px}
section{margin-top:22px;padding:20px;background:var(--td-bg-color-container);border:1px solid var(--td-component-stroke);border-radius:10px}
p{font-size:13px;color:var(--td-text-color-secondary);line-height:1.7}.fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:14px}
label{display:inline-flex;flex-direction:column;gap:7px;margin:8px 16px 8px 0;font-size:13px}
select,input{max-width:420px;min-width:120px;padding:8px;border:1px solid var(--td-component-stroke);border-radius:6px;background:var(--td-bg-color-container);color:inherit}
table{width:100%;border-collapse:collapse;font-size:13px}th,td{padding:12px 8px;text-align:left;border-bottom:1px solid var(--td-component-stroke);overflow-wrap:anywhere}
details{margin:12px 0}summary{cursor:pointer;line-height:1.8}pre{white-space:pre-wrap;overflow-wrap:anywhere;max-height:500px;overflow:auto;background:var(--td-bg-color-secondarycontainer);padding:12px;font-size:12px}
.pager{display:flex;gap:14px;align-items:center;margin-top:18px}
</style>
