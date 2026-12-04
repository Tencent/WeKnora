<template>
  <t-tooltip :content="t('knowledgeBase.searchDocumentsHint')">
    <t-button theme="default" variant="text" @click="palette.openPalette('', { scope })">
      <template #icon><t-icon name="search" /></template>
      {{ t('knowledgeBase.searchDocumentsAction') }}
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
