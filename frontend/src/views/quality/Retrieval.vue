<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { getChunkByIdOnly, listKnowledgeFiles, listKnowledgeTags } from '@/api/knowledge-base'
import { expired, statusOf, type Anchor, type Node, type Policy, type Probe, type Scope } from '@/api/quality'
import { profiles, rowsOf, shortID, useWorkspace } from './workspace'
import { useQualityDict } from './useLabels'
import EvidencePicker from './EvidencePicker.vue'
import PassageDrawer from './PassageDrawer.vue'
import PolicyEditor from './PolicyEditor.vue'
import TraceView from './TraceView.vue'

const { kb, label: l, run, send, open, seed, busy, error, signal, features, invalidate, rememberDocs, docName } = useWorkspace()
const d = useQualityDict()

type File = { id: string; file_name?: string; title?: string; name?: string }
const files = ref<File[]>([])
const tags = ref<File[]>([])
const selected = ref([...(seed.scope?.knowledge_ids ?? [])])
const labels = ref([...(seed.scope?.tag_scopes?.[0]?.tag_ids ?? [])])
const text = ref(seed.question ?? '')
const profile = ref(seed.profile || 'search_api')
const limit = ref(seed.limit ?? 10)
const mode = ref(seed.mode || 'hybrid')
const policy = ref<Policy>({ ...seed.overrides })
const doc = ref(seed.anchor?.knowledge_id ?? '')
const chunk = ref(seed.anchor?.chunk_id ?? '')
const pin = ref<Anchor | undefined>(seed.anchor)
const filter = ref('')
const result = ref<Probe>()
const lastSettings = ref('')
const inspectedNode = ref<Node>()
const passage = ref('')
const passageRevision = ref<number>()
const passageLoading = ref(false)
const drawerOpen = ref(false)

const scope = computed<Scope>(() => ({
  knowledge_base_ids: [kb.id], knowledge_ids: selected.value,
  tag_scopes: labels.value.length ? [{ knowledge_base_id: kb.id, tag_ids: labels.value }] : [],
}))
const anchor = computed<Anchor | undefined>(() => {
  if (!doc.value.trim()) return
  return {
    knowledge_id: doc.value.trim(), chunk_id: chunk.value.trim() || undefined,
    revision: pin.value?.revision, quote_hash: pin.value?.quote_hash,
  }
})
const settings = computed(() => ({
  profile: profile.value, scope: scope.value, query: text.value.trim(), overrides: policy.value,
  mode: profile.value === 'agent_tool' ? mode.value : undefined,
  limit: profile.value === 'agent_tool' ? limit.value : undefined,
}))
const settingsStale = computed(() => Boolean(result.value && lastSettings.value && JSON.stringify(settings.value) !== lastSettings.value))
const diagnosed = ref('')
const targetUnchanged = computed(() => diagnosed.value === JSON.stringify(anchor.value))

// Mark evidence against the captured trace locally. Editing a label must never
// issue a second model request or leave a diagnosis of the old target visible.
const path = computed(() => {
  if (targetUnchanged.value) return result.value?.diagnoses?.[0]?.path
  const target = anchor.value
  if (!target) return []
  const rows = result.value?.trace.invocations?.flatMap(v => v.stages?.flatMap(s => s.nodes || []) || []) || []
  const nodes = new Map(rows.map(n => [n.id, n]))
  const ids = new Set<number>()
  const stack = rows.filter(n => n.knowledge_id === target.knowledge_id && (!target.chunk_id || n.chunk_id === target.chunk_id)).map(n => n.id)
  while (stack.length) {
    const id = stack.pop()!
    if (ids.has(id)) continue
    ids.add(id)
    stack.push(...(nodes.get(id)?.parent_ids || []))
  }
  return [...ids]
})

watch(profile, value => { if (value === 'agent_tool') delete policy.value.rerank_top_k })

let stamp = 0
async function searchFiles() {
  const seq = ++stamp
  const response = await listKnowledgeFiles(kb.id, { page: 1, page_size: 100, keyword: filter.value }, { signal })
  if (seq !== stamp || signal.aborted) return
  const rows = rowsOf<File>(response.data)
  rememberDocs(rows)
  files.value = [...files.value.filter(v => selected.value.includes(v.id) && !rows.some(d => d.id === v.id)), ...rows]
}

onMounted(() => run(async () => {
  const [, response] = await Promise.all([searchFiles(), listKnowledgeTags(kb.id, { page: 1, page_size: 100 })])
  tags.value = rowsOf<File>(response.data)
}))

function probe() {
  void run(async () => {
    result.value = undefined
    lastSettings.value = ''
    const request = JSON.stringify(settings.value)
    closeDrawer()
    diagnosed.value = JSON.stringify(anchor.value)
    // A historical anchor guides diagnosis against current data. Saving the
    // test still requires its pinned revision or an explicit new selection.
    const expected = anchor.value ? [{ knowledge_id: anchor.value.knowledge_id, chunk_id: anchor.value.chunk_id }] : []
    const response = await send<Probe>('/probes', { ...settings.value, expected })
    if (request === JSON.stringify(settings.value)) {
      result.value = response
      lastSettings.value = request
    }
  })
}

let inspection = 0
function closeDrawer() {
  inspection++
  drawerOpen.value = false
  inspectedNode.value = undefined
  passage.value = ''
  passageRevision.value = undefined
  passageLoading.value = false
}

async function inspect(n?: Node) {
  const seq = ++inspection
  passage.value = ''
  passageRevision.value = undefined
  inspectedNode.value = n
  if (!n?.chunk_id || !n.knowledge_id) {
    drawerOpen.value = false
    passageLoading.value = false
    return
  }
  drawerOpen.value = true
  passageLoading.value = true
  try {
    const { data } = await getChunkByIdOnly(encodeURIComponent(n.chunk_id))
    if (seq !== inspection || signal.aborted) return
    if (data?.id === n.chunk_id && data.knowledge_base_id === kb.id && data.knowledge_id === n.knowledge_id) {
      passage.value = data.content
      if (typeof data.content_revision === 'number') passageRevision.value = data.content_revision
    }
  } catch (e) {
    if (signal.aborted || (seq !== inspection && ![401, 403].includes(statusOf(e)))) return
    if (expired(e)) invalidate(statusOf(e))
    else if (seq === inspection) error.value = l('暂时无法查看该片段。', 'Could not load this passage.')
  } finally {
    if (seq === inspection) passageLoading.value = false
  }
}

function mark(a: Anchor) {
  pin.value = a
  doc.value = a.knowledge_id
  chunk.value = a.chunk_id || ''
}

function isExpectedRow(row: Anchor) {
  return doc.value === row.knowledge_id && (!row.chunk_id || chunk.value === row.chunk_id)
}
</script>

<template>
  <div class="qs-layout">
    <form class="qs-stack qs-card" @submit.prevent="probe">
      <div class="qs-title">
        <h2>{{ l('单题检索调试', 'Retrieval probe') }}</h2>
        <span class="qs-badge qs-badge--ok">{{ l('只读探针', 'Read only') }}</span>
      </div>
      <label>{{ l('检索问题', 'Query') }}
        <textarea v-model="text" required maxlength="2048" rows="4"
          :placeholder="l('例如：主办方统一订房，超出报销标准由谁承担？', 'e.g. Who pays the difference for a room booked by the organizer?')" />
      </label>
      <div class="qs-grid">
        <label>{{ l('执行入口', 'Profile') }}
          <select v-model="profile">
            <option v-for="key in profiles" :key="key" :value="key">{{ d.profile(key) }}</option>
          </select>
        </label>
        <template v-if="profile === 'agent_tool'">
          <label>{{ l('模式', 'Mode') }}
            <select v-model="mode">
              <option value="hybrid">{{ d.toolMode('hybrid') }}</option>
              <option value="semantic">{{ d.toolMode('semantic') }}</option>
              <option value="keyword">{{ d.toolMode('keyword') }}</option>
            </select>
          </label>
          <label>{{ l('返回数', 'Limit') }}
            <input v-model.number="limit" type="number" min="1" max="30" required />
          </label>
        </template>
      </div>
      <p v-if="seed.source || seed.derived" class="qs-note qs-note--info">
        {{ l('按当前资料和配置重跑输入文本，不还原原会话历史、图片、个人记忆或 Agent 规划。', 'Runs against current data and settings. Original history, images, memory and agent planning are unavailable.') }}
      </p>
      <small>{{ l('仅执行只读检索，不修改空间默认值、不生成回答；可能调用向量与重排模型。', 'Read-only retrieval without changing workspace defaults or generating an answer; embedding/rerank calls may apply.') }}</small>

      <details>
        <summary>
          <span>{{ l('限定文档和标签', 'Files and tags') }}</span>
          <span class="qs-badge" :class="(selected.length + labels.length) ? 'qs-badge--brand' : ''">
            {{ selected.length + labels.length ? l(`已选 ${selected.length + labels.length} 项`, `${selected.length + labels.length} selected`) : l('全库', 'All') }}
          </span>
        </summary>
        <div class="qs-stack-sm">
          <div class="qs-line">
            <input class="qs-grow" v-model="filter" :placeholder="l('按文件名搜索', 'Find files')" @keydown.enter.prevent="run(searchFiles)" />
            <button type="button" class="qs-btn-sm" @click="run(searchFiles)">{{ l('查找', 'Find') }}</button>
          </div>
          <div class="qs-list" style="max-height:200px">
            <label v-for="file in files" :key="file.id" class="check">
              <input type="checkbox" :value="file.id" v-model="selected" />
              {{ file.file_name || file.title || file.id }}
            </label>
          </div>
          <div v-if="tags.length" class="qs-line">
            <label v-for="tag in tags" :key="tag.id" class="check">
              <input v-model="labels" type="checkbox" :value="tag.id" />{{ tag.name }}
            </label>
          </div>
          <button v-if="selected.length || labels.length" type="button" class="qs-btn-sm" @click="selected = []; labels = []">
            {{ l('清除范围限制', 'Clear scope') }}
          </button>
        </div>
      </details>

      <details :open="Boolean(seed.anchor || doc)">
        <summary>
          <span>{{ l('期望证据', 'Expected evidence') }}</span>
          <span v-if="doc" class="qs-badge qs-badge--brand">{{ docName(doc) }}</span>
        </summary>
        <div class="qs-stack-sm">
          <EvidencePicker @pick="mark" />
          <label>{{ l('文档 ID', 'Document ID') }}
            <input v-model="doc" @input="pin = undefined" list="q-files" :required="!!chunk" :placeholder="l('选择或输入文档 ID', 'Pick or enter document ID')" />
          </label>
          <datalist id="q-files">
            <option v-for="file in files" :key="file.id" :value="file.id">{{ file.file_name || file.title }}</option>
          </datalist>
          <label>{{ l('片段 ID（可选）', 'Chunk ID (optional)') }}
            <input v-model="chunk" @input="pin = undefined" :placeholder="l('留空则匹配整篇文档', 'Optional — leave empty to match whole doc')" />
          </label>
          <button v-if="doc" type="button" class="qs-btn-sm" @click="doc = ''; chunk = ''; pin = undefined">{{ l('清除期望证据', 'Clear target') }}</button>
        </div>
      </details>

      <details>
        <summary>
          <span>{{ l('试验参数（临时覆写）', 'Parameter overrides') }}</span>
          <span v-if="Object.keys(policy).length" class="qs-badge qs-badge--brand">{{ Object.keys(policy).length }}</span>
        </summary>
        <PolicyEditor v-model="policy" :agent="profile === 'agent_tool'" :explicit="Boolean(selected.length || labels.length)" />
      </details>

      <button class="primary" :disabled="busy || !text.trim()">{{ busy ? l('检索中…', 'Running…') : l('运行检索', 'Run retrieval') }}</button>
      <span v-if="error" role="alert">{{ error }}</span>
      <button v-if="features.evaluation && result && !settingsStale" type="button"
        @click="open('runs', { ...seed, question: text, scope, anchor, overrides: policy, profile, mode: settings.mode, limit: settings.limit })">
        {{ l('保存为回归题', 'Create a regression test') }}
      </button>
    </form>

    <div v-if="!result" class="qs-card qs-empty">
      <h2>{{ l('追踪目标证据在每一步的去向', 'Follow a piece of evidence') }}</h2>
      <p>{{ l('在左侧输入问题并运行检索，即可查看每个阶段的候选漏斗、名次、得分与淘汰原因；指定期望证据后会自动高亮其完整血缘路径。', 'Run a query to inspect the retrieval funnel, ranks, scores, and drop reasons. Set an expected source to highlight its lineage.') }}</p>
    </div>

    <div v-else class="qs-stack">
      <div v-if="settingsStale" class="qs-note qs-note--warn qs-title">
        <span>{{ l('左侧检索条件已变更，下方仍为上一次结果。', 'Settings changed. Showing results from the previous run.') }}</span>
        <button type="button" class="qs-btn-sm primary" :disabled="busy || !text.trim()" @click="probe">{{ l('重新运行', 'Run again') }}</button>
      </div>

      <!-- Target evidence diagnosis summary -->
      <div v-for="diag in targetUnchanged ? result.diagnoses : []" :key="diag.status" class="qs-note qs-title"
        :class="'qs-note--' + d.diagStatusTone(diag.status)">
        <div class="qs-stack-sm">
          <div class="qs-line">
            <strong>{{ l('目标证据诊断：', 'Target diagnosis:') }}</strong>
            <span class="qs-badge" :class="'qs-badge--' + d.diagStatusTone(diag.status)">{{ d.diagStatus(diag.status) }}</span>
            <span v-if="diag.reason" class="qs-badge" :class="'qs-badge--' + d.dropReasonTone(diag.reason)" :title="d.dropReasonTip(diag.reason)">
              {{ d.dropReason(diag.reason) }}
            </span>
          </div>
          <small v-if="diag.path?.length">
            {{ l('血缘节点路径：', 'Lineage path:') }} {{ diag.path.map(id => '#' + id).join(' → ') }}
          </small>
        </div>
      </div>

      <p v-if="anchor && !targetUnchanged" class="qs-note" :class="path?.length ? 'qs-note--info' : 'qs-note--warn'">
        {{ path?.length ? l('已在本次检索轨迹中标出所选证据路径（未重新发起模型调用）。', 'Highlighted in the current trace without re-running models.') : l('当前轨迹中未出现该期望证据，无法确认其淘汰阶段。', 'Selected evidence did not appear in this trace.') }}
      </p>

      <!-- Pipeline funnel & candidate trace -->
      <section class="qs-card qs-stack">
        <TraceView :trace="result.trace" :path="path" @select="inspect" />
      </section>

      <!-- Final results card -->
      <section class="qs-card qs-stack">
        <div class="qs-title">
          <div class="qs-line">
            <h2>{{ l('最终命中结果', 'Final results') }}</h2>
            <span class="qs-badge qs-badge--brand">{{ result.results?.length || 0 }}</span>
          </div>
          <div class="qs-line">
            <span class="qs-badge">{{ d.profile(result.executed_profile) }}</span>
            <span class="qs-mono-pill" :title="result.config_hash">{{ result.config_hash.slice(0, 10) }}</span>
          </div>
        </div>
        <p v-if="result.tool" class="qs-note qs-note--info">
          {{ l('工具实际执行：', 'Tool execution:') }}
          {{ d.toolMode(result.tool.requested_mode) }} → {{ d.toolMode(result.tool.mode) }} · Top {{ result.tool.limit }}
          <span v-if="result.tool.fallback" class="qs-badge qs-badge--warn">{{ result.tool.fallback }}</span>
        </p>
        <p v-if="result.ignored?.length" class="qs-note qs-note--warn">
          {{ l('已忽略的覆写参数：', 'Ignored overrides:') }} {{ result.ignored.join('、') }}
        </p>
        <details>
          <summary>{{ l('查看实际生效参数', 'Effective parameters') }}</summary>
          <div class="qs-grid">
            <div v-for="(value, key) in result.effective" :key="key" class="qs-metric">
              <small>{{ key }}</small>
              <strong>{{ value }}</strong>
            </div>
          </div>
        </details>
        <div v-if="!result.results?.length" class="qs-note">{{ l('本次检索未返回任何结果。', 'No results returned for this query.') }}</div>
        <div v-else class="qs-list">
          <article v-for="(row, index) in result.results" :key="index" class="qs-tile" :class="{ active: isExpectedRow(row) }">
            <div class="qs-title">
              <div class="qs-line">
                <span class="qs-badge qs-badge--brand">#{{ index + 1 }}</span>
                <strong>{{ docName(row.knowledge_id) }}</strong>
                <code v-if="row.chunk_id">{{ shortID(row.chunk_id, 12) }}</code>
              </div>
              <button type="button" class="link" @click="mark(row)">
                {{ isExpectedRow(row) ? l('✓ 已设为期望证据', '✓ Expected evidence') : l('设为期望证据', 'Use as expected') }}
              </button>
            </div>
            <p>{{ row.excerpt }}</p>
          </article>
        </div>
      </section>
    </div>

    <PassageDrawer :open="drawerOpen" :modal="false"
      :title="inspectedNode ? docName(inspectedNode.knowledge_id) : ''"
      :subtitle="inspectedNode ? `#${inspectedNode.id}` : ''"
      @close="closeDrawer">
      <template #actions>
        <button v-if="inspectedNode?.knowledge_id" type="button" class="qs-btn-sm"
          :disabled="passageLoading || !passage"
          @click="mark({ knowledge_id: inspectedNode.knowledge_id!, chunk_id: inspectedNode.chunk_id, revision: passageRevision })">
          {{ l('设为期望证据', 'Use as expected') }}
        </button>
      </template>
      <template v-if="inspectedNode">
        <div class="qs-line">
          <span v-if="inspectedNode.rank_in != null || inspectedNode.rank_out != null" class="qs-badge">
            {{ l('名次', 'Rank') }} {{ inspectedNode.rank_in || '—' }} → {{ inspectedNode.rank_out || l('淘汰', 'Dropped') }}
          </span>
          <span v-if="inspectedNode.score != null" class="qs-badge">{{ l('得分', 'Score') }} {{ inspectedNode.score.toFixed(4) }}</span>
          <span v-if="inspectedNode.model_score != null" class="qs-badge">{{ l('模型分', 'Model') }} {{ inspectedNode.model_score.toFixed(4) }}</span>
          <span v-if="inspectedNode.reason" class="qs-badge" :class="'qs-badge--' + d.dropReasonTone(inspectedNode.reason)">
            {{ d.dropReason(inspectedNode.reason) }}
          </span>
        </div>
        <code>{{ inspectedNode.knowledge_id }} / {{ inspectedNode.chunk_id }}</code>
        <p v-if="passageLoading" class="qs-muted" role="status">{{ l('正在加载原文…', 'Loading passage…') }}</p>
        <div v-else-if="passage" class="quote">{{ passage }}</div>
        <p v-else class="qs-muted">{{ l('未能读取该分块的当前正文（可能已删除或不可访问）。', 'Passage unavailable.') }}</p>
      </template>
    </PassageDrawer>
  </div>
</template>
