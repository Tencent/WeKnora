<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { listKnowledgeBases } from '@/api/knowledge-base'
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
const tabs = computed(() => [
  ['probe', l('检索调试', 'Retrieval')],
  ['cases', l('案例池', 'Cases')],
  ...(features.value?.evaluation ? [['runs', l('回归评测', 'Evaluations')]] : []),
] as [Tab, string][])
function open(next: Tab, input: Seed = {}) {
  tab.value = next
  seed.value = input
  epoch.value++
}
function invalidate(status: number) {
  failed.value = status
  features.value = undefined
  libraries.value = []
  selected.value = ''
  open('probe')
}
function changeKB(e: Event) {
  const id = (e.target as HTMLSelectElement).value
  void router.replace({ name: 'quality', query: { kb: id } })
}
watch([() => auth.effectiveTenantId, () => auth.user?.id, () => auth.isLoggedIn, () => auth.currentTenantRole, () => route.query.kb, refresh],
  async (_, __, cleanup) => {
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
      const requested = String(route.query.kb || '')
      selected.value = requested || libraries.value[0]?.id || ''
      if (!kb.value && requested) failed.value = 404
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
      <header class="qs-heading">
        <div>
          <router-link :to="kb ? { name: 'knowledgeBaseDetail', params: { kbId: kb.id } } : { name: 'knowledgeBaseList' }">
            ← {{ l('知识库', 'Knowledge bases') }}
          </router-link>
          <h1>{{ l('检索与质量', 'Retrieval quality') }}</h1>
        </div>
        <select v-if="libraries.length" :aria-label="l('知识库', 'Knowledge base')" :value="selected" @change="changeKB">
          <option value="" disabled>{{ l('选择知识库', 'Choose a knowledge base') }}</option>
          <option v-for="v in libraries" :key="v.id" :value="v.id">{{ v.name }}</option>
        </select>
      </header>
      <div v-if="loading" class="qs-empty" role="status">{{ l('正在加载…', 'Loading…') }}</div>
      <section v-else-if="failed || !kb || !features" class="qs-card qs-empty">
        <p v-if="failed === 412">{{ l('记录已变化，请重新打开后再操作。', 'This record changed. Please reopen it.') }}</p>
        <p v-else-if="failed">{{ l('工作台或所选资源不可用，请确认权限和空间设置。', 'Workspace or resource unavailable. Check access and workspace settings.') }}</p>
        <p v-else>{{ l('当前空间暂无可用的自有文档库或 FAQ 库。', 'This workspace has no eligible document or FAQ knowledge bases.') }}</p>
        <button @click="refresh++">{{ l('重新加载', 'Reload') }}</button>
      </section>
      <template v-else>
        <nav class="qs-nav">
          <button v-for="[key, name] in tabs" :key="key" :aria-current="key === tab ? 'page' : undefined"
            @click="key !== tab && open(key)">{{ name }}</button>
        </nav>
        <WorkspacePage :key="epoch" :tab="tab" :workspace="{ kb, features, seed, open, invalidate, user: auth.user?.id || '' }" />
      </template>
    </div>
  </main>
</template>
