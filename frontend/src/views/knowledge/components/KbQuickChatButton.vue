<script setup lang="ts">
import ResourceChatButton from '@/components/ResourceChatButton.vue'

defineProps<{ busy: boolean; blocked: boolean; reason?: string }>()
defineEmits<{ start: [] }>()
</script>

<template>
  <ResourceChatButton button-class="kb-quick-chat" :busy="busy" :blocked="blocked" :reason="reason"
    :label="$t('knowledgeList.quickChat.start')" :busy-label="$t('knowledgeList.quickChat.opening')" @start="$emit('start')" />
</template>
