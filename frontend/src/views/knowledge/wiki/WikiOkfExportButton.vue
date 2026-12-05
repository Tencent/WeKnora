<template>
  <t-tooltip :content="t('knowledgeEditor.wikiBrowser.downloadOkf')" placement="top">
    <button type="button" class="wiki-action-btn"
      :aria-label="t('knowledgeEditor.wikiBrowser.downloadOkf')" @click="downloadPage">
      <t-icon name="download" />
    </button>
  </t-tooltip>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { WikiPage } from '@/api/wiki'
import { wikiPageToOkf } from './wikiOkfExport'

const props = defineProps<{ page: WikiPage }>()
const { t } = useI18n()

function downloadPage() {
  const { filename, markdown } = wikiPageToOkf(props.page)
  const url = URL.createObjectURL(new Blob([markdown], { type: 'text/markdown;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  link.click()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}
</script>
