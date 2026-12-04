<template>
  <t-tooltip :content="knowledgeContentTimeHint(knowledgeBase)">
    <span class="meta-updated"><t-icon name="time" />{{ knowledgeContentTimeLabel(knowledgeBase) }}</span>
  </t-tooltip>
</template>

<script setup lang="ts">
import { knowledgeContentTimeHint, knowledgeContentTimeLabel, type KnowledgeContentTime } from '@/utils/knowledgeContentTime'
defineProps<{ knowledgeBase: KnowledgeContentTime }>()
</script>
