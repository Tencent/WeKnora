<template>
  <section v-if="page.contributions?.length" class="wiki-source-notes">
    <h3>{{ $t('knowledgeEditor.wikiBrowser.sources') }}</h3>
    <details v-for="note in page.contributions" :key="note.knowledge_id">
      <summary>{{ note.title || titles.get(note.knowledge_id) || note.knowledge_id }}</summary>
      <p>{{ note.content }}</p>
    </details>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { WikiPage } from '@/api/wiki'

const props = defineProps<{ page: WikiPage; resolvedTitles?: Map<string, string> }>()
const titles = computed(() => {
  if (props.resolvedTitles) return props.resolvedTitles
  const byId = new Map<string, string>()
  for (const ref of props.page.source_refs || []) {
    const split = ref.indexOf('|')
    if (split > 0) byId.set(ref.slice(0, split), ref.slice(split + 1))
  }
  return byId
})
</script>

<style scoped>
.wiki-source-notes {
  margin-top: 24px;
  border-top: 1px solid var(--td-component-stroke);
  overflow-wrap: anywhere;
}

.wiki-source-notes summary {
  cursor: pointer;
  padding: 8px 0;
}

.wiki-source-notes p {
  margin: 4px 0 12px;
  white-space: pre-wrap;
}
</style>
