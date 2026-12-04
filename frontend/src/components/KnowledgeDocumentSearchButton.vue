<template>
  <t-tooltip :content="t('knowledgeBase.searchDocumentsHint')">
    <t-button class="knowledge-document-search" theme="default" variant="outline" @click="palette.openPalette('', { scope })">
      <template #icon><t-icon name="search" /></template>
      {{ t('knowledgeBase.searchDocumentsHint') }}
    </t-button>
  </t-tooltip>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useCommandPaletteStore } from '@/stores/commandPalette'
withDefaults(defineProps<{ scope?: 'all' | 'current' }>(), { scope: 'all' })
const { t } = useI18n()
const palette = useCommandPaletteStore()
</script>

<style scoped>
.knowledge-document-search {
  height: 32px;
  color: var(--td-text-color-secondary);
  background: var(--td-bg-color-container);
  border-color: var(--td-component-border);
  border-radius: var(--td-radius-default);
  font-weight: 400;
}
.knowledge-document-search:hover {
  color: var(--td-brand-color);
  border-color: var(--td-brand-color);
}
</style>
