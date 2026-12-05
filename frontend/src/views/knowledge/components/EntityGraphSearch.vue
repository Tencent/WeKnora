<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { searchEntityGraph, type EntityGraphResult } from '@/api/knowledge-base/graphSearch'

const props = defineProps<{ kbId: string }>()
const { t } = useI18n()
const visible = ref(false)
const query = ref('')
const loading = ref(false)
const error = ref(false)
const result = ref<EntityGraphResult | null>(null)
const selectedId = ref('')
let request = 0
const selected = computed(() => result.value?.entities.find(entity => entity.id === selectedId.value))
const sources = computed(() => result.value?.source_chunks.filter(source => selected.value?.source_chunk_ids.includes(source.id)) || [])
const points = computed(() => {
  const entities = result.value?.entities || []
  return entities.map((entity, index) => {
    const angle = index * Math.PI * 2 / Math.max(entities.length, 1)
    return { ...entity, x: 360 + Math.cos(angle) * 245, y: 210 + Math.sin(angle) * 150 }
  })
})
const edges = computed(() => (result.value?.relationships || []).flatMap(edge => {
  const source = points.value.find(point => point.id === edge.source_id)
  const target = points.value.find(point => point.id === edge.target_id)
  return source && target ? [{ ...edge, source, target }] : []
}))

async function search() {
  const text = query.value.trim()
  if (!text || Array.from(text).length > 512 || loading.value) return
  const current = ++request
  loading.value = true
  error.value = false
  result.value = null
  selectedId.value = ''
  try {
    const response = await searchEntityGraph(props.kbId, text)
    if (current !== request) return
    result.value = response.data
    selectedId.value = response.data.entities[0]?.id || ''
  } catch {
    if (current === request) error.value = true
  } finally {
    if (current === request) loading.value = false
  }
}

function reset() {
  request++
  loading.value = false
  error.value = false
  result.value = null
  selectedId.value = ''
}
watch(() => props.kbId, () => { visible.value = false; reset() })
watch(visible, open => { if (!open) reset() })
onBeforeUnmount(reset)
</script>

<template>
  <t-button variant="outline" size="small" @click="visible = true">
    <template #icon><t-icon name="relation" /></template>
    {{ t('knowledgeBase.entityGraph.title') }}
  </t-button>
  <t-dialog v-model:visible="visible" :header="t('knowledgeBase.entityGraph.title')" width="min(920px, calc(100vw - 32px))" placement="center" :footer="false">
    <form class="entity-graph-query" @submit.prevent="search">
      <t-input v-model="query" :maxlength="512" :placeholder="t('knowledgeBase.entityGraph.query')"
        :aria-label="t('knowledgeBase.entityGraph.query')" />
      <t-button type="submit" :loading="loading" :disabled="!query.trim() || loading">{{ t('menu.search') }}</t-button>
    </form>
    <p class="entity-graph-hint">{{ t('knowledgeBase.entityGraph.hint') }}</p>
    <p v-if="error" role="alert">{{ t('knowledgeBase.entityGraph.failed') }}</p>
    <template v-if="result">
      <p v-if="!result.entities.length">{{ t('knowledgeBase.entityGraph.empty') }}</p>
      <template v-else>
        <p v-if="result.meta.truncated" role="status">{{ t('knowledgeBase.entityGraph.truncated') }}</p>
        <svg class="entity-graph" viewBox="0 0 720 420" role="img" :aria-label="t('knowledgeBase.entityGraph.title')">
          <defs><marker id="entity-graph-arrow" markerWidth="8" markerHeight="8" refX="26" refY="4" orient="auto"><path d="M0,0 L8,4 L0,8" /></marker></defs>
          <g v-for="edge in edges" :key="edge.id" class="entity-graph-edge">
            <line :x1="edge.source.x" :y1="edge.source.y" :x2="edge.target.x" :y2="edge.target.y" marker-end="url(#entity-graph-arrow)" />
            <text :x="(edge.source.x + edge.target.x) / 2" :y="(edge.source.y + edge.target.y) / 2 - 5">{{ edge.type }}</text>
          </g>
          <g v-for="point in points" :key="point.id" role="button" tabindex="0" :aria-label="point.name"
            :aria-pressed="selectedId === point.id" class="entity-graph-node" :class="{ selected: selectedId === point.id }"
            @click="selectedId = point.id" @keydown.enter.prevent="selectedId = point.id" @keydown.space.prevent="selectedId = point.id">
            <title>{{ point.name }}</title><circle :cx="point.x" :cy="point.y" r="23" />
            <text :x="point.x" :y="point.y + 39">{{ Array.from(point.name).slice(0, 22).join('') }}</text>
          </g>
        </svg>
        <section v-if="selected" class="entity-graph-detail">
          <h3>{{ selected.name }}</h3>
          <ul v-if="selected.attributes.length"><li v-for="attribute in selected.attributes" :key="attribute">{{ attribute }}</li></ul>
          <h4>{{ t('knowledgeBase.entityGraph.sources') }}</h4>
          <p v-if="!sources.length">{{ t('knowledgeBase.entityGraph.noSources') }}</p>
          <details v-for="source in sources" :key="source.id"><summary>{{ source.title }}</summary><p>{{ source.content }}</p>
            <small v-if="source.content_truncated">{{ t('knowledgeBase.entityGraph.sourceTruncated') }}</small>
          </details>
        </section>
      </template>
    </template>
  </t-dialog>
</template>

<style scoped>
.entity-graph-query { display: flex; gap: 8px; }
.entity-graph-hint { color: var(--td-text-color-secondary); font-size: var(--app-text-sm); }
.entity-graph { width: 100%; height: min(360px, 42vh); border: 1px solid var(--td-component-stroke); border-radius: 8px; }
.entity-graph-edge line { stroke: var(--td-text-color-placeholder); }
.entity-graph-edge text { fill: var(--td-text-color-secondary); text-anchor: middle; font-size: 12px; }
.entity-graph-edge, marker { fill: var(--td-text-color-placeholder); }
.entity-graph-node { cursor: pointer; outline-offset: 4px; }
.entity-graph-node circle { fill: var(--td-bg-color-secondarycontainer); stroke: var(--td-brand-color); }
.entity-graph-node.selected circle { fill: var(--td-brand-color-light); stroke-width: 3; }
.entity-graph-node text { fill: var(--td-text-color-primary); font-size: 12px; text-anchor: middle; }
.entity-graph-detail { max-height: 180px; overflow: auto; overflow-wrap: anywhere; }
.entity-graph-detail h3, .entity-graph-detail h4, .entity-graph-detail ul { margin: 6px 0; }
.entity-graph-detail p { margin: 6px 0; white-space: pre-wrap; }
</style>
