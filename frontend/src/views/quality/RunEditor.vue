<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { listModels, type ModelConfig } from '@/api/model'
import { statusOf, type Policy, type SuiteDetail, type RunPreview } from '@/api/quality'
import { profiles, useWorkspace } from './workspace'
import { useQualityDict } from './useLabels'
import PolicyEditor from './PolicyEditor.vue'

const props = defineProps<{ suite: SuiteDetail }>()
const emit = defineEmits<{ started: [id: string] }>()
const { seed, features, busy, error, label: l, run, send } = useWorkspace()
const d = useQualityDict()

const needsAnswer = Boolean(seed.repair && ['citation', 'answer'].includes(seed.incident?.diagnosis || ''))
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
    <div class="qs-title">
      <h2>{{ compare ? l('配置双方案对照', 'Compare two configurations') : l('复测已登记的修复', 'Verify applied repair') }}</h2>
      <span class="qs-badge" :class="compare ? 'qs-badge--info' : 'qs-badge--brand'">
        {{ suite.suite.name }} · v{{ suite.snapshot.rev }} · {{ suite.snapshot.members.length }} {{ l('题', 'tests') }}
      </span>
    </div>

    <div class="qs-grid">
      <label>{{ l('评测模式', 'Mode') }}
        <select v-model="mode" :disabled="needsAnswer">
          <option value="retrieval">{{ d.runMode('retrieval') }}</option>
          <option v-if="features.answers" value="quick_answer">{{ d.runMode('quick_answer') }}</option>
          <option v-if="features.index && compare" value="index">{{ d.runMode('index') }}</option>
        </select>
      </label>
      <label>{{ l('执行入口', 'Profile') }}
        <select v-model="profile" :disabled="mode !== 'retrieval'">
          <option v-for="v in profiles" :key="v" :value="v">{{ d.profile(v) }}</option>
        </select>
      </label>
      <label>{{ l('每题重复次数', 'Repeats') }}
        <input v-model.number="repeat" required type="number" min="1" max="3" />
      </label>
    </div>

    <p v-if="needsAnswer && !features.answers" class="qs-note qs-note--warn">
      {{ l('本次修复需要启用「快问回答与人工评审」能力后才能验收。', 'Enable quick answers and manual review to verify this fix.') }}
    </p>
    <p v-if="index" class="qs-note qs-note--info">
      {{ l('每题需限定一个可读的文本或 Markdown 文档，断言阶段为最终结果且不加标签；临时内存索引随任务自动释放。', 'Scope each test to one readable text or Markdown document using final stage without tags. Temporary indexes are released after execution.') }}
    </p>
    <p v-if="answer && !compare" class="qs-note qs-note--info">
      {{ l('复测使用该知识库当前默认快问模型，默认模型变更后需重新验证。', 'Verification uses the current default quick-answer model for this library.') }}
    </p>

    <div v-if="index || (answer && compare)" class="qs-split">
      <div v-for="(arm, i) in arms.slice(0, compare ? 2 : 1)" :key="i" class="qs-tile qs-stack-sm">
        <div class="qs-line">
          <span class="qs-badge" :class="i ? 'qs-badge--brand' : 'qs-badge--neutral'">{{ i ? d.arm('candidate') : d.arm('baseline') }}</span>
        </div>
        <label v-if="answer">{{ l('回答模型', 'Answer model') }}
          <select v-model="arm.answer_model_id" required>
            <option value="" disabled>{{ l('选择模型', 'Select') }}</option>
            <option v-for="m in models.filter(m => m.type === 'KnowledgeQA')" :key="m.id" :value="m.id">{{ m.display_name || m.name }}</option>
          </select>
        </label>
        <template v-else>
          <label>Embedding
            <select v-model="arm.index.embedding_model_id" required>
              <option value="" disabled>{{ l('选择模型', 'Select') }}</option>
              <option v-for="m in models.filter(m => m.type === 'Embedding')" :key="m.id" :value="m.id">{{ m.display_name || m.name }}</option>
            </select>
          </label>
          <label>{{ l('分块长度', 'Chunk size') }}<input v-model.number="arm.index.chunk_size" type="number" min="64" max="4096" required /></label>
          <label>{{ l('重叠长度', 'Overlap') }}<input v-model.number="arm.index.chunk_overlap" type="number" min="0" :max="Math.floor(arm.index.chunk_size / 2)" required /></label>
        </template>
      </div>
    </div>

    <template v-if="compare">
      <div class="section qs-stack-sm">
        <h3>{{ l('候选方案覆写参数（仅本次运行生效）', 'Candidate overrides (for this run only)') }}</h3>
        <div v-if="profile === 'agent_tool'" class="qs-grid">
          <label>{{ l('工具检索模式', 'Tool mode') }}
            <select v-model="tool.mode">
              <option value="hybrid">{{ d.toolMode('hybrid') }}</option>
              <option value="semantic">{{ d.toolMode('semantic') }}</option>
              <option value="keyword">{{ d.toolMode('keyword') }}</option>
            </select>
          </label>
          <label>{{ l('工具返回数', 'Tool limit') }}
            <input v-model.number="tool.limit" type="number" required min="1" max="30" />
          </label>
        </div>
        <PolicyEditor v-model="policy" :agent="profile === 'agent_tool'" :explicit="index" :models="models" />
      </div>
    </template>
    <p v-else class="qs-note">
      {{ l('复测使用现行线上检索配置，套件须包含所有已登记必测版本；涉及事实、引用、澄清或拒答时请选择快问回答。', 'Uses live retrieval settings and requires all pinned required revisions.') }}
    </p>

    <div class="qs-note" :class="total > 300 ? 'qs-note--warn' : ''">
      <strong>{{ l('预计执行项：', 'Planned executions: ') }}{{ total }} / 300</strong>
      <small> · {{ l('可能调用远程模型并产生费用；两方案配置完全相同时自动跳过。', 'Remote models may incur charges. Identical effective settings are skipped.') }}</small>
    </div>

    <div v-if="preview" class="qs-note qs-stack-sm" :class="!preview.ready || !preview.executable ? 'qs-note--warn' : 'qs-note--ok'">
      <div class="qs-line">
        <strong>{{ l('预检结果：可执行', 'Preview: executable') }} {{ preview.executable }} / {{ preview.planned }}</strong>
        <span class="qs-badge">{{ l('无差异跳过', 'Skipped') }} {{ preview.unchanged }}</span>
        <span v-if="compare" class="qs-badge qs-badge--info">{{ l('最多可比配对', 'Comparable pairs') }} {{ preview.executable / 2 }}</span>
      </div>
      <p v-if="!preview.ready">{{ l('索引尚未就绪，结果不能用于验收。', 'Index not ready for verification.') }}</p>
      <p v-if="!preview.executable">{{ l('两个方案的实际生效配置无差异，请调整候选参数。', 'No effective configuration difference. Adjust candidate overrides.') }}</p>
      <details v-for="(config, id) in preview.baseline.effective" :key="id">
        <summary>{{ id }} · {{ l('忽略参数：', 'Ignored: ') }}{{ preview.candidate?.ignored?.[id]?.join('、') || '—' }}</summary>
        <div class="qs-split">
          <div class="qs-stack-sm">
            <small>{{ d.arm('baseline') }}</small>
            <pre class="quote">{{ JSON.stringify(config, null, 2) }}</pre>
          </div>
          <div v-if="preview.candidate" class="qs-stack-sm">
            <small>{{ d.arm('candidate') }}</small>
            <pre class="quote">{{ JSON.stringify(preview.candidate.effective[id], null, 2) }}</pre>
          </div>
        </div>
      </details>
    </div>

    <p v-if="error" role="alert">{{ error }}</p>
    <div class="qs-line">
      <button type="button" :disabled="busy || !total || total > 300" @click="start(true)">
        {{ l('预检有效参数与范围', 'Check settings and scope') }}
      </button>
      <button type="submit" class="primary" :disabled="busy || !total || total > 300 || (needsAnswer && !features.answers) || preview?.executable === 0">
        {{ l('确认并启动', 'Confirm and start') }}
      </button>
    </div>
  </form>
</template>
