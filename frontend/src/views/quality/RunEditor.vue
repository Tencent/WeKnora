<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { listModels, type ModelConfig } from '@/api/model'
import type { Policy, SuiteDetail } from '@/api/quality'
import { profiles, useWorkspace } from './workspace'
import PolicyEditor from './PolicyEditor.vue'

const props = defineProps<{ suite: SuiteDetail }>()
const emit = defineEmits<{ started: [id: string] }>()
const { seed, features, busy, error, label: l, run, send } = useWorkspace()
const mode = ref('retrieval')
const profile = ref(seed.profile || 'quick')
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
function start() {
  const input = {
    mode: mode.value, profile: profile.value, repeat: repeat.value,
    suite_id: props.suite.suite.id, suite_rev: props.suite.snapshot.rev,
    purpose: compare ? 'compare' : 'verify', repair_id: seed.repair,
    baseline: { source: 'current', ...model(0) },
    candidate: compare ? { source: 'current', ...model(1), overrides: policy.value } : undefined,
  }
  void run(async () => { emit('started', (await send('/runs', input)).id) })
}
</script>
<template>
  <form class="qs-card qs-stack" @submit.prevent="start">
    <h2>{{ compare ? l('对比两个方案', 'Compare two configurations') : l('复测已登记的修复', 'Verify applied repair') }}</h2>
    <p>{{ suite.suite.name }} · v{{ suite.snapshot.rev }} · {{ suite.snapshot.members.length }} {{ l('题', 'tests') }}</p>
    <div class="qs-grid">
      <label>{{ l('评测模式', 'Mode') }}
        <select v-model="mode">
          <option value="retrieval">{{ l('只检索', 'Retrieval') }}</option>
          <option v-if="features.answers" value="quick_answer">{{ l('快问回答与人工评审', 'Quick answer with review') }}</option>
          <option v-if="features.index && compare" value="index">{{ l('隔离索引', 'Isolated index') }}</option>
        </select>
      </label>
      <label>{{ l('执行入口', 'Profile') }}<select v-model="profile" :disabled="mode !== 'retrieval'"><option v-for="v in profiles" :key="v">{{ v }}</option></select></label>
      <label>{{ l('重复次数', 'Repeats') }}<input v-model.number="repeat" required type="number" min="1" max="3" /></label>
    </div>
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
      <PolicyEditor v-model="policy" :agent="profile === 'agent_tool'" :explicit="index" />
    </template>
    <p v-else class="qs-note">{{ l('复测只使用现行检索配置。套件须包含已登记的必测题和对应版本。涉及回答质量时请选择快问回答。', 'Uses live retrieval settings. Include all required revisions. For answer quality, choose quick answer.') }}</p>
    <p class="qs-note" :class="{warn:total > 300}">
      {{ l('预计执行', 'Planned executions') }} {{ total }} / 300 · {{ l('可能调用远程模型并产生费用。相同有效配置将跳过执行。', 'Remote models may incur charges. Identical effective settings skip execution.') }}
    </p>
    <p v-if="error" role="alert">{{ error }}</p>
    <button class="primary" :disabled="busy || !total || total > 300">{{ l('确认并启动', 'Confirm and start') }}</button>
  </form>
</template>
