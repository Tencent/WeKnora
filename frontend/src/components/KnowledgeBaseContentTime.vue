<template>
  <t-tooltip :content="created ? `创建于 ${created}（北京时间）` : '创建时间未知'">
    <span class="meta-updated"><t-icon name="time" />{{ knowledgeContentTimeLabel(knowledgeBase) }}</span>
  </t-tooltip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { formatKnowledgeTime, knowledgeContentTimeLabel, type KnowledgeContentTime } from '@/utils/knowledgeContentTime'
const props = defineProps<{ knowledgeBase: KnowledgeContentTime }>()
const created = computed(() => formatKnowledgeTime(props.knowledgeBase.created_at))
</script>
