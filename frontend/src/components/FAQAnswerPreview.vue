<template>
  <div v-if="content.includes('![')" class="faq-answer-preview" v-html="html" />
  <span v-else>{{ content }}</span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { renderDocumentPreviewMarkdown } from '@/utils/documentPreviewMarkdown'

const props = defineProps<{ content: string }>()
const html = computed(() => renderDocumentPreviewMarkdown(props.content))
</script>

<style scoped>
.faq-answer-preview { overflow-wrap: anywhere; white-space: normal; }
.faq-answer-preview :deep(img) { max-width: 100%; max-height: 240px; object-fit: contain; }
.faq-answer-preview :deep(p) { margin: 6px 0; }
</style>
