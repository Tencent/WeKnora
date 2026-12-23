<script setup lang="ts">
import { computed, reactive, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { listKnowledgeBases, listKnowledgeFiles } from '@/api/knowledge-base'
import { query, type Features, type Library } from '@/api/quality'
import { useLabels } from './useLabels'
import { rowsOf, type Tab, type Seed } from './workspace'
import WorkspacePage from './WorkspacePage.vue'
import './studio.css'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const l = useLabels()
const features = ref<Features>()
const libraries = ref<Library[]>([])
const selected = ref('')
const kb = computed(() => libraries.value.find(v => v.id === selected.value))
const loading = ref(false)
const failed = ref(0)
const refresh = ref(0)
const tab = ref<Tab>('probe')
const seed = shallowRef<Seed>({})
const epoch = ref(0)
const docNames = reactive<Record<string, string>>({})

const tabs = computed(() => [
  ['probe', l('检索调试', 'Retrieval')],
  ['cases', l('案例池', 'Cases')],
  ...(features.value?.evaluation ? [['runs', l('回归评测', 'Evaluations')]] : []),
] as [Tab, string][])

function rememberDocs(items: { id: string; title?: string; file_name?: string; name?: string }[]) {
  for (const item of items) {
    const label = item.title || item.file_name || item.name
    if (item.id && label) docNames[item.id] = label
  }
}

function docName(id?: string) {
  if (!id) return '—'
  return docNames[id] || (id.length > 12 ? id.slice(0, 12) + '…' : id)
}

function clearDocNames() {
  for (const key of Object.keys(docNames)) delete docNames[key]
}

function syncQuery(patch: Record<string, string | undefined>) {
  const next: Record<string, string> = {}
  for (const [k, v] of Object.entries(route.query)) {
    if (typeof v === 'string' && v) next[k] = v
  }
  for (const [k, v] of Object.entries(patch)) {
    if (v) next[k] = v
    else delete next[k]
  }
  const same = Object.keys(next).length === Object.keys(route.query).length &&
    Object.entries(next).every(([k, v]) => route.query[k] === v)
  if (!same) void router.replace({ name: 'quality', query: next })
}

function open(next: Tab, input: Seed = {}) {
  tab.value = next
  seed.value = input
  epoch.value++
  if (selected.value) {
    syncQuery({
      kb: selected.value,
      tab: next === 'probe' ? undefined : next,
      case: next === 'cases' ? (input.incident?.id || input.caseId) : undefined,
      run: next === 'runs' ? input.run : undefined,
      sub: next === 'runs' ? input.sub : undefined,
    })
  }
}

function invalidate(status: number) {
  failed.value = status
  features.value = undefined
  libraries.value = []
  selected.value = ''
  clearDocNames()
  tab.value = 'probe'
  seed.value = {}
  epoch.value++
  if (status > 0) {
    syncQuery({ tab: undefined, case: undefined, run: undefined, sub: undefined })
  }
}

function changeKB(e: Event) {
  const id = (e.target as HTMLSelectElement).value
  void router.replace({ name: 'quality', query: { kb: id } })
}

function restoreFromQuery(flags: Features) {
  const rawTab = typeof route.query.tab === 'string' ? route.query.tab : ''
  const validTab: Tab = rawTab === 'cases'
    ? 'cases'
    : (rawTab === 'runs' && flags.evaluation ? 'runs' : 'probe')
  const rawSub = typeof route.query.sub === 'string' ? route.query.sub : ''
  const validSub = ['test', 'suite', 'launch', 'report'].includes(rawSub)
    ? rawSub as Seed['sub']
    : undefined
  tab.value = validTab
  seed.value = {
    caseId: validTab === 'cases' && typeof route.query.case === 'string' ? route.query.case : undefined,
    run: validTab === 'runs' && typeof route.query.run === 'string' ? route.query.run : undefined,
    sub: validTab === 'runs' ? validSub : undefined,
  }
  epoch.value++
}

let activeContext = ''

watch([() => auth.effectiveTenantId, () => auth.user?.id, () => auth.isLoggedIn, () => auth.currentTenantRole, () => route.query.kb, refresh],
  async (_, __, cleanup) => {
    const contextKey = JSON.stringify([auth.effectiveTenantId, auth.user?.id, auth.isLoggedIn, auth.currentTenantRole, refresh.value])
    const requested = String(route.query.kb || '')
    // Writing the already-selected default KB ID into the URL on first tab switch
    // must not reload the workspace or discard the pending seed.
    if (contextKey === activeContext && requested && requested === selected.value && features.value && kb.value) {
      return
    }
    activeContext = contextKey
    const controller = new AbortController()
    cleanup(() => controller.abort())
    invalidate(0)
    if (!auth.hasRole('admin') || !auth.isLoggedIn) { failed.value = 403; loading.value = false; return }
    loading.value = true
    try {
      const flags = await query<Features>('/features', controller.signal)
      if (controller.signal.aborted) return
      if (!flags.studio) { failed.value = 403; return }
      const response = await listKnowledgeBases()
      if (controller.signal.aborted) return
      features.value = flags
      libraries.value = rowsOf<Library>(response.data).filter(v =>
        !v.is_temporary && v.type !== 'wiki' && Number(v.tenant_id) === Number(auth.effectiveTenantId))
      selected.value = requested || libraries.value[0]?.id || ''
      if (!kb.value && requested) {
        failed.value = 404
        return
      }
      if (kb.value) {
        restoreFromQuery(flags)
        // Warm document title lookup in the background so IDs resolve to names across tabs.
        void listKnowledgeFiles(kb.value.id, { page: 1, page_size: 100 }, { signal: controller.signal })
          .then(res => { if (!controller.signal.aborted) rememberDocs(rowsOf(res.data)) })
          .catch(() => {})
      }
    } catch {
      if (!controller.signal.aborted) invalidate(500)
    } finally {
      if (!controller.signal.aborted) loading.value = false
    }
  }, { immediate: true, flush: 'sync' })
</script>

<template>
  <main class="qs">
    <div class="qs-shell">
      <header class="qs-header" style="--wails-draggable: drag">
        <div class="qs-header-main">
          <router-link class="qs-back-link" style="--wails-draggable: no-drag"
            :to="kb ? { name: 'knowledgeBaseDetail', params: { kbId: kb.id } } : { name: 'knowledgeBaseList' }">
            ← {{ l('返回知识库', 'Back to knowledge bases') }}
          </router-link>
          <h1>{{ l('检索与质量', 'Retrieval quality') }}</h1>
          <p class="qs-subtitle">{{ l('定位召回流失环节、处理用户反馈并验证检索改动', 'Trace dropped evidence, triage feedback, and verify retrieval changes') }}</p>
        </div>
        <div v-if="libraries.length" class="qs-kb-picker" style="--wails-draggable: no-drag">
          <span v-if="kb" class="qs-badge qs-badge--neutral">{{ kb.type === 'faq' ? 'FAQ' : l('文档库', 'Docs') }}</span>
          <select :aria-label="l('知识库', 'Knowledge base')" :value="selected" @change="changeKB">
            <option value="" disabled>{{ l('选择知识库', 'Choose a knowledge base') }}</option>
            <option v-for="v in libraries" :key="v.id" :value="v.id">{{ v.name }}</option>
          </select>
        </div>
      </header>
      <div v-if="loading" class="qs-card qs-empty" role="status">{{ l('正在加载工作台…', 'Loading workspace…') }}</div>
      <section v-else-if="failed || !kb || !features" class="qs-card qs-empty">
        <h2>{{ failed === 412 ? l('记录已变化', 'Record changed') : failed ? l('工作台暂不可用', 'Workspace unavailable') : l('暂无可用知识库', 'No eligible knowledge bases') }}</h2>
        <p v-if="failed === 412">{{ l('记录已变化，请重新打开后再操作。', 'This record changed. Please reopen it.') }}</p>
        <p v-else-if="failed">{{ l('工作台或所选资源不可用，请确认权限和空间设置。', 'Workspace or resource unavailable. Check access and workspace settings.') }}</p>
        <p v-else>{{ l('当前空间暂无可用的自有文档库或 FAQ 库。', 'This workspace has no eligible document or FAQ knowledge bases.') }}</p>
        <button type="button" class="primary" @click="refresh++">{{ l('重新加载', 'Reload') }}</button>
      </section>
      <template v-else>
        <nav class="qs-nav" :aria-label="l('质量工作台视图', 'Quality studio views')">
          <button v-for="[key, name] in tabs" :key="key" type="button" :aria-current="key === tab ? 'page' : undefined"
            @click="key !== tab && open(key)">{{ name }}</button>
        </nav>
        <WorkspacePage :key="epoch" :tab="tab"
          :workspace="{ kb, features, seed, docNames, rememberDocs, docName, open, syncQuery, invalidate, user: auth.user?.id || '' }" />
      </template>
    </div>
  </main>
</template>
