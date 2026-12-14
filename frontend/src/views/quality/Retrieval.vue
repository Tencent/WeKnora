<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { getChunkByIdOnly, listKnowledgeFiles, listKnowledgeTags } from '@/api/knowledge-base'
import type { Anchor, Node, Policy, Probe, Scope } from '@/api/quality'
import { profiles, rowsOf, useWorkspace } from './workspace'
import PolicyEditor from './PolicyEditor.vue'
import TraceView from './TraceView.vue'

const { kb, label: l, run, send, open, seed, busy, error, signal, features } = useWorkspace()
type File = { id: string; file_name?: string; title?: string; name?: string }
const files = ref<File[]>([])
const tags = ref<File[]>([])
const selected = ref(seed.scope?.knowledge_ids ?? [])
const labels = ref(seed.scope?.tag_scopes?.[0]?.tag_ids ?? [])
const text = ref(seed.question ?? '')
const profile = ref(seed.profile || 'search_api')
const limit = ref(10)
const mode = ref('hybrid')
const policy = ref<Policy>(seed.overrides ?? {})
const doc = ref(seed.anchor?.knowledge_id ?? '')
const chunk = ref(seed.anchor?.chunk_id ?? '')
const filter = ref('')
const result = ref<Probe>()
const passage = ref('')
const scope = computed<Scope>(() => ({
  knowledge_base_ids: [kb.id], knowledge_ids: selected.value,
  tag_scopes: labels.value.length ? [{ knowledge_base_id: kb.id, tag_ids: labels.value }] : [],
}))
const anchor = computed<Anchor | undefined>(() => doc.value ? { knowledge_id: doc.value.trim(), chunk_id: chunk.value.trim() || undefined } : undefined)
const settings = computed(() => ({
  profile: profile.value, scope: scope.value, query: text.value.trim(), overrides: policy.value,
  mode: profile.value === 'agent_tool' ? mode.value : undefined,
  limit: profile.value === 'agent_tool' ? limit.value : undefined,
  expected: anchor.value ? [anchor.value] : [],
}))
watch(settings, () => { result.value = undefined; passage.value = '' }, { deep: true })
watch(profile, value => { if (value === 'agent_tool') delete policy.value.rerank_top_k })

let stamp = 0
async function searchFiles() {
  const seq = ++stamp
  const response = await listKnowledgeFiles(kb.id, { page: 1, page_size: 100, keyword: filter.value }, { signal })
  if (seq !== stamp || signal.aborted) return
  const rows = rowsOf<File>(response.data)
  files.value = [...files.value.filter(v => selected.value.includes(v.id) && !rows.some(d => d.id === v.id)), ...rows]
}
onMounted(() => run(async () => {
  const [, response] = await Promise.all([searchFiles(), listKnowledgeTags(kb.id, { page: 1, page_size: 100 })])
  tags.value = rowsOf<File>(response.data)
}))
function probe() {
  void run(async () => {
    result.value = undefined
    const request = JSON.stringify(settings.value)
    const response = await send<Probe>('/probes', settings.value)
    if (request === JSON.stringify(settings.value)) result.value = response
  })
}
function inspect(n: Node) {
  passage.value = ''
  if (!n.chunk_id || !n.knowledge_id) return
  const id = n.chunk_id
  void run(async () => {
    const res = await getChunkByIdOnly(encodeURIComponent(id))
    if (res.data?.knowledge_base_id === kb.id && res.data?.knowledge_id === n.knowledge_id) passage.value = res.data.content
  })
}
</script>
<template>
  <div class="qs-layout">
    <form class="qs-stack qs-card" @submit.prevent="probe">
      <div class="qs-title"><h2>{{ l('单题检索', 'Try a query') }}</h2><span class="qs-badge">{{ l('只读', 'Read only') }}</span></div>
      <label>{{ l('检索问题', 'Query') }}
        <textarea v-model="text" required maxlength="2048" rows="4" :placeholder="l('例如，主办方统一订房，差额由谁承担？', 'Who pays the difference for a room booked by the organizer?')" />
      </label>
      <div class="qs-grid">
        <label>{{ l('执行入口', 'Profile') }}
          <select v-model="profile"><option v-for="key in profiles" :key="key">{{ key }}</option></select>
        </label>
        <template v-if="profile === 'agent_tool'">
          <label>{{ l('模式', 'Mode') }}<select v-model="mode"><option>hybrid</option><option>semantic</option><option>keyword</option></select></label>
          <label>{{ l('返回数', 'Limit') }}<input v-model.number="limit" type="number" min="1" max="30" required /></label>
        </template>
      </div>
      <small>{{ l('使用你输入的有效查询，不读取个人记忆，不生成回答。每次调试可能调用向量和重排模型。', 'Uses the query as entered. No personal memory or answer generation. Embedding and reranking calls may apply.') }}</small>
      <details>
        <summary>{{ l('文档和标签', 'Files and tags') }} · {{ selected.length + labels.length || l('全库', 'All') }}</summary>
        <div class="qs-stack">
          <div class="qs-line"><input class="grow" v-model="filter" :placeholder="l('搜索文件', 'Find files')" @keydown.enter.prevent="run(searchFiles)" /><button type="button" @click="run(searchFiles)">{{ l('查找', 'Find') }}</button></div>
          <div class="qs-list" style="max-height:200px">
            <label v-for="file in files" :key="file.id" class="check"><input type="checkbox" :value="file.id" v-model="selected" />{{ file.file_name || file.title || file.id }}</label>
          </div>
          <div class="qs-line">
            <label v-for="tag in tags" :key="tag.id" class="check"><input v-model="labels" type="checkbox" :value="tag.id" />{{ tag.name }}</label>
          </div>
          <button type="button" @click="selected = []; labels = []">{{ l('清除范围限制', 'Clear scope') }}</button>
        </div>
      </details>
      <details :open="Boolean(seed.anchor)">
        <summary>{{ l('期望证据', 'Expected evidence') }} {{ doc ? '✓' : '' }}</summary>
        <div class="qs-stack">
          <label>{{ l('文档 ID', 'Document ID') }}<input v-model="doc" list="q-files" :required="!!chunk" /></label>
          <datalist id="q-files"><option v-for="file in files" :key="file.id" :value="file.id">{{ file.file_name || file.title }}</option></datalist>
          <label>{{ l('片段 ID（可选）', 'Chunk ID (optional)') }}<input v-model="chunk" /></label>
        </div>
      </details>
      <details>
        <summary>{{ l('试验参数', 'Overrides') }} · {{ Object.keys(policy).length }}</summary>
        <PolicyEditor v-model="policy" :agent="profile === 'agent_tool'" :explicit="Boolean(selected.length || labels.length)" />
      </details>
      <button class="primary" :disabled="busy || !text.trim()">{{ busy ? l('处理中…', 'Working…') : l('运行检索', 'Run retrieval') }}</button>
      <span v-if="error" role="alert">{{ error }}</span>
      <button v-if="features.evaluation && result" type="button"
        @click="open('runs', { ...seed, question: text, scope, anchor, overrides: policy, profile })">
        {{ l('保存为回归题', 'Create a regression test') }}
      </button>
    </form>
    <div v-if="!result" class="qs-card qs-empty">
      <h2>{{ l('追踪目标证据的去向', 'Follow a piece of evidence') }}</h2>
      <p>{{ l('运行后，选择一个阶段查看每条候选的名次、得分和淘汰原因。填写期望证据后可高亮相关路径。', 'Run a query and select a stage to inspect ranks, scores and drop reasons. Add an expected source to highlight its path.') }}</p>
    </div>
    <div v-else class="qs-stack">
      <section class="qs-card qs-stack">
        <div class="qs-title">
          <h2>{{ l('当前检索', 'Current retrieval') }} · {{ result.results?.length || 0 }}</h2>
          <small>{{ result.executed_profile }} · {{ result.config_hash.slice(0, 10) }}</small>
        </div>
        <div v-for="d in result.diagnoses" :key="d.status" class="qs-note">
          {{ l('目标证据', 'Target') }} · {{ d.status }} {{ d.reason }} {{ d.path?.map(id => '#' + id).join(' → ') }}
        </div>
        <small v-if="result.ignored?.length">{{ result.ignored.join(' · ') }}</small>
        <details>
          <summary>{{ l('实际生效参数', 'Effective settings') }}</summary>
          <div v-for="(value, key) in result.effective" :key="key" class="qs-title"><code>{{ key }}</code><strong>{{ value }}</strong></div>
        </details>
        <div v-if="!result.results?.length" class="qs-note">{{ l('本次检索无结果。', 'No results for this query.') }}</div>
        <div class="qs-list">
          <article v-for="(row, index) in result.results" :key="index" class="qs-tile">
            <div class="qs-title"><code>#{{ index + 1 }} · {{ row.chunk_id }}</code>
              <button class="link" @click="doc = row.knowledge_id; chunk = row.chunk_id || ''">{{ l('设为期望证据', 'Use as expected') }}</button>
            </div>
            <p>{{ row.excerpt }}</p>
          </article>
        </div>
      </section>
      <section class="qs-card qs-stack">
        <TraceView :trace="result.trace" :path="result.diagnoses?.[0]?.path" @select="inspect" />
        <div v-if="passage" class="quote">{{ passage }}</div>
      </section>
    </div>
  </div>
</template>
