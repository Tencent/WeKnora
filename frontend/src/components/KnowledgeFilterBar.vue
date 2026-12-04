<template>
  <div class="knowledge-filter-bar">
    <KnowledgeDocumentSearchButton />
    <t-popup trigger="click" placement="bottom-right" :overlay-inner-style="{ padding: '16px' }">
      <t-button variant="text" :theme="activeCount ? 'primary' : 'default'" :aria-pressed="!!activeCount">
        <template #icon><t-icon name="filter" /></template>
        筛选{{ activeCount ? ` (${activeCount})` : '' }}
      </t-button>
      <template #content>
        <div class="knowledge-filter-panel">
          <div class="knowledge-filter-panel__field">
            <span>知识库名称或描述</span>
            <KnowledgeNameFilter :model-value="query"
              placeholder="筛选知识库名称或描述" @update:model-value="value => emit('update:query', value)" />
          </div>
          <div class="knowledge-filter-panel__field">
            <span>访问权限</span>
            <t-select :value="access" :options="accessOptions" aria-label="访问权限"
              @change="(value: unknown) => emit('update:access', String(value) as KnowledgeBaseAccessFilter)" />
          </div>
          <div class="knowledge-filter-panel__field">
            <span>处理状态</span>
            <t-select :value="status" :options="statusOptions" aria-label="处理状态"
              @change="(value: unknown) => emit('update:status', String(value) as KnowledgeBaseStatusFilter)" />
          </div>
          <t-button variant="text" size="small" @click="clear">重置筛选</t-button>
        </div>
      </template>
    </t-popup>
    <ResourceSortControl :model-value="sort" compact @update:model-value="value => emit('update:sort', value)" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import ResourceSortControl from './ResourceSortControl.vue'
import KnowledgeNameFilter from './KnowledgeNameFilter.vue'
import KnowledgeDocumentSearchButton from './KnowledgeDocumentSearchButton.vue'
import type { ResourceSortValue } from '@/utils/resourceSorting'
import type { KnowledgeBaseAccessFilter, KnowledgeBaseStatusFilter } from '@/views/knowledge/kbExperience'
const props = defineProps<{
  query: string
  access: KnowledgeBaseAccessFilter
  status: KnowledgeBaseStatusFilter
  sort: ResourceSortValue
  accessOptions: Array<{ label: string; value: string }>
  statusOptions: Array<{ label: string; value: string }>
}>()
const emit = defineEmits<{
  'update:query': [value: string]
  'update:access': [value: KnowledgeBaseAccessFilter]
  'update:status': [value: KnowledgeBaseStatusFilter]
  'update:sort': [value: ResourceSortValue]
}>()
const activeCount = computed(() => Number(Boolean(props.query.trim())) + Number(props.access !== 'all') + Number(props.status !== 'all'))
const clear = () => {
  emit('update:query', '')
  emit('update:access', 'all')
  emit('update:status', 'all')
}
</script>

<style scoped>
.knowledge-filter-bar { display: flex; align-items: center; gap: var(--app-space-2); margin-left: auto; }
.knowledge-filter-panel :deep(.knowledge-name-filter) { width: 100%; }
.knowledge-filter-panel { display: flex; flex-direction: column; gap: var(--app-space-4); width: 240px; }
.knowledge-filter-panel__field { display: flex; flex-direction: column; gap: var(--app-space-2); color: var(--td-text-color-primary); }
@media (max-width: 760px) {
  .knowledge-filter-bar { width: 100%; flex-wrap: wrap; }
}
</style>
