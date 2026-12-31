<template>
  <details v-if="conflicts.length" class="reference-conflicts">
    <summary>{{ t('chat.referenceConflicts') }}</summary>
    <div v-for="(pair, index) in conflicts" :key="index" class="comparison">
      <div v-for="{ ref, excerpt } in pair" :key="ref.knowledge_id" class="source">
        <button
          v-if="drawer && !embeddedMode && ref.id"
          type="button"
          @click="drawer.open({ references, highlight: { chunkId: ref.id, anchorText: excerpt, openSource: true } })"
        >{{ title(ref) }}</button>
        <strong v-else>{{ title(ref) }}</strong>
        <div>{{ excerpt }}</div>
      </div>
    </div>
  </details>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useChatReferencesDrawer } from '@/composables/useChatReferencesDrawer'
import { findReferenceConflicts } from '@/utils/referenceConflicts'
import type { KnowledgeReferenceLike } from '@/utils/referenceSources'

const props = defineProps<{ references: KnowledgeReferenceLike[]; embeddedMode?: boolean }>()
const { t } = useI18n()
const drawer = useChatReferencesDrawer()
const conflicts = computed(() => findReferenceConflicts(props.references))
const title = (ref: KnowledgeReferenceLike) =>
  ref.knowledge_title || ref.knowledge_filename || t('chat.referenceUntitled')
</script>

<style scoped>
.reference-conflicts {
  margin: 4px 0 8px;
  padding: 10px 14px;
  border: 1px solid var(--td-warning-color-3);
  border-radius: var(--app-radius-md);
  background: var(--td-warning-color-1);
  color: var(--td-text-color-primary);
  font-size: var(--app-text-sm);
  line-height: 1.6;
  overflow-wrap: anywhere;
}

summary {
  cursor: pointer;
  font-weight: 600;
}

.comparison {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 210px), 1fr));
  gap: 8px 16px;
  margin-top: 8px;
  padding-top: 8px;
  border-top: 1px solid var(--td-warning-color-3);
}

button {
  padding: 0;
  border: 0;
  background: none;
  color: var(--td-brand-color-8);
  cursor: pointer;
  font: inherit;
  text-align: start;
  text-decoration: underline;
}
</style>
