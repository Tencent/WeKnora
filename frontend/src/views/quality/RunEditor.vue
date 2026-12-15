<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { listModels, type ModelConfig } from '@/api/model'
import { statusOf, type Policy, type SuiteDetail, type RunPreview } from '@/api/quality'
import { profiles, useWorkspace } from './workspace'
import PolicyEditor from './PolicyEditor.vue'

const props = defineProps<{ suite: SuiteDetail }>()
const emit = defineEmits<{ started: [id: string] }>()
const { seed, features, busy, error, label: l, run, send } = useWorkspace()
const needsAnswer = Boolean(seed.repair && ['citation','answer'].includes(seed.incident?.diagnosis || ''))
const mode = ref(needsAnswer && features.answers ? 'quick_answer' : 'retrieval')
const profile = ref(seed.profile || 'quick')
const tool = ref({ mode: seed.mode || 'hybrid', limit: seed.limit ?? 10 })
const repeat = ref(1)
const policy = ref<Policy>({ ...seed.overrides })
const models = ref<ModelConfig[]>([])
const arms = ref([512, 768].map(chunk_size => ({
  answer_model_id: '', index: { chunk_size, chunk_overlap: 64, embedding_model_id: '' },
})))
const compare = !seed.repair
const total = computed(() => (compare ? 2 : 1) * repeat.value * props.suite.snapshot.members.length)
const answer = computed(() => mode.value === 'quick_answer')
const index = computed(() => mode.value === 'index')
watch(mode, () => { if (answer.value) profile.value = 'quick'; if (index.value) profile.value = 'search_api' })
watch(profile, v => { if (v === 'agent_tool') delete policy.value.rerank_top_k })
onMounted(() => {
  if (features.index || features.answers) void run(async () => { models.value = await listModels() })
})
function model(i: number) {
  if (answer.value && compare) return { answer_model_id: arms.value[i].answer_model_id }
  return index.value ? { index: arms.value[i].index } : {}
}
const preview = ref<RunPreview>()
const input = computed(() => ({
    mode: mode.value, profile: profile.value, repeat: repeat.value,
    suite_id: props.suite.suite.id, suite_rev: props.suite.snapshot.rev,
    purpose: compare ? 'compare' : 'verify', repair_id: seed.repair,
    baseline: { source: 'current', ...model(0) },
    candidate: compare ? { source: 'current', ...model(1), ...(profile.value === 'agent_tool' ? tool.value : {}), overrides: policy.value } : undefined,
}))
watch(input, () => { preview.value = undefined }, { deep: true })
function start(dryRun = false) {
  void run(async () => {
    const snapshot = JSON.stringify(input.value)
    try {
      if (dryRun) {
        const res = await send<RunPreview>('/runs?preview=true', input.value)
        if (snapshot === JSON.stringify(input.value)) preview.value = res
      } else emit('started', (await send('/runs', input.value)).id)
    } catch (e) {
      if (statusOf(e) === 409 && !compare && !answer.value) {
        error.value = l('请核对必测版本。涉及事实、禁止说法、澄清或拒答时须选择快问回答。', 'Check required revisions. Use quick answers for facts, forbidden claims, clarification or abstention.')
        return
      }
      if (statusOf(e) !== 412) throw e
      preview.value = undefined
      error.value = l('证据或修复目标已更新。请检查索引状态，重新标注并审批对应版本。', 'Evidence or the repair has changed. Check indexing and reapprove updated labels.')
    }
  })
}
</script>
<template>
  <form class="qs-card qs-stack" @submit.prevent="start()">
    <h2>{{ compare ? l('对比两个方案', 'Compare two configurations') : l('复测已登记的修复', 'Verify applied repair') }}</h2>
    <p>{{ suite.suite.name }} · v{{ suite.snapshot.rev }} · {{ suite.snapshot.members.length }} {{ l('题', 'tests') }}</p>
    <div class="qs-grid">
      <label>{{ l('评测模式', 'Mode') }}
        <select v-model="mode" :disabled="needsAnswer">
          <option value="retrieval">{{ l('只检索', 'Retrieval') }}</option>
          <option v-if="features.answers" value="quick_answer">{{ l('快问回答与人工评审', 'Quick answer with review') }}</option>
          <option v-if="features.index && compare" value="index">{{ l('隔离索引', 'Isolated index') }}</option>
        </select>
      </label>
      <label>{{ l('执行入口', 'Profile') }}<select v-model="profile" :disabled="mode !== 'retrieval'"><option v-for="v in profiles" :key="v">{{ v }}</option></select></label>
      <label>{{ l('重复次数', 'Repeats') }}<input v-model.number="repeat" required type="number" min="1" max="3" /></label>
    </div>
    <p v-if="needsAnswer && !features.answers" class="qs-note warn">{{ l('本次修复需要启用快问回答和人工复核。', 'Enable quick answers and manual review to verify this fix.') }}</p>
    <p v-if="index" class="qs-note">{{ l('每题需限定一个可读取的文本或 Markdown 文档，使用 final 阶段，不加标签。临时索引随任务释放。', 'Scope each test to one readable text or Markdown document, use final and no tags. Temporary indexes are released after execution.') }}</p>
    <p v-if="answer && !compare" class="qs-note">
      {{ l('复测使用该知识库当前默认的快问模型。模型变化后必须重新验证。', 'Verification uses the current default quick-answer model for this library. A model change requires another run.') }}
    </p>
    <div v-if="index || (answer && compare)" class="qs-grid">
      <div v-for="(arm,i) in arms.slice(0,compare ? 2 : 1)" :key="i" class="qs-stack">
        <strong>{{ i ? l('候选', 'Candidate') : l('基线', 'Baseline') }}</strong>
        <label v-if="answer">{{ l('回答模型', 'Answer model') }}
          <select v-model="arm.answer_model_id" required><option value="" disabled>{{ l('选择模型', 'Select') }}</option>
            <option v-for="m in models.filter(m => m.type === 'KnowledgeQA')" :key="m.id" :value="m.id">{{ m.display_name || m.name }}</option>
          </select>
        </label>
        <template v-else>
          <label>Embedding<select v-model="arm.index.embedding_model_id" required><option value="" disabled>{{ l('选择模型', 'Select') }}</option>
            <option v-for="m in models.filter(m => m.type === 'Embedding')" :key="m.id" :value="m.id">{{ m.display_name || m.name }}</option>
          </select></label>
          <label>{{ l('分块长度', 'Chunk size') }}<input v-model.number="arm.index.chunk_size" type="number" min="64" max="4096" required /></label>
          <label>{{ l('重叠长度', 'Overlap') }}<input v-model.number="arm.index.chunk_overlap" type="number" min="0" :max="Math.floor(arm.index.chunk_size / 2)" required /></label>
        </template>
      </div>
    </div>
    <template v-if="compare">
      <h3>{{ l('候选方案 · 仅修改本次运行参数', 'Candidate overrides for this run only') }}</h3>
      <div v-if="profile === 'agent_tool'" class="qs-grid">
        <label>{{ l('工具检索模式', 'Tool mode') }}<select v-model="tool.mode"><option>hybrid</option><option>semantic</option><option>keyword</option></select></label>
        <label>{{ l('工具返回数', 'Tool limit') }}<input v-model.number="tool.limit" type="number" required min="1" max="30" /></label>
      </div>
      <PolicyEditor v-model="policy" :agent="profile === 'agent_tool'" :explicit="index" />
    </template>
    <p v-else class="qs-note">{{ l('复测只使用现行检索配置。套件须包含已登记的必测题和对应版本。涉及回答质量时请选择快问回答。', 'Uses live retrieval settings. Include all required revisions. For answer quality, choose quick answer.') }}</p>
    <p class="qs-note" :class="{warn:total > 300}">
      {{ l('预计执行', 'Planned executions') }} {{ total }} / 300 · {{ l('可能调用远程模型并产生费用。相同有效配置将跳过执行。', 'Remote models may incur charges. Identical effective settings skip execution.') }}
    </p>
    <button type="button" :disabled="busy || !total || total > 300" @click="start(true)">{{ l('预检有效参数与范围', 'Check settings and scope') }}</button>
    <div v-if="preview" class="qs-note qs-stack" :class="{ warn: !preview.ready || !preview.executable }">
      <strong>{{ l('预计执行', 'Planned executions') }} {{ preview.executable }} / {{ preview.planned }}
        · {{ l('相同配置跳过', 'Unchanged pairs skipped') }} {{ preview.unchanged }}</strong>
      <small v-if="compare">{{ l('最多可比', 'Maximum comparable pairs') }} {{ preview.executable / 2 }}</small>
      <p v-if="!preview.ready">{{ l('索引未就绪，不能用于验收。', 'Index not ready for verification.') }}</p>
      <p v-if="!preview.executable">{{ l('没有生效的差异，请调整候选配置。', 'No effective changes. Adjust the candidate.') }}</p>
      <details v-for="(config,id) in preview.baseline.effective" :key="id">
        <summary>{{ id }} · {{ l('忽略参数', 'Ignored') }} {{ preview.candidate?.ignored?.[id]?.join(', ') || '—' }}</summary>
        <div class="qs-split">
          <pre class="quote">{{ JSON.stringify(config,null,2) }}</pre>
          <pre v-if="preview.candidate" class="quote">{{ JSON.stringify(preview.candidate.effective[id],null,2) }}</pre>
        </div>
      </details>
    </div>
    <p v-if="error" role="alert">{{ error }}</p>
    <button class="primary" :disabled="busy || !total || total > 300 || (needsAnswer && !features.answers) || preview?.executable === 0">{{ l('确认并启动', 'Confirm and start') }}</button>
  </form>
</template>
