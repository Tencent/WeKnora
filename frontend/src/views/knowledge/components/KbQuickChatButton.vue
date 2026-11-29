<script setup lang="ts">
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  busy: boolean
  blocked: boolean
  reason?: string
}>()
const emit = defineEmits<{ start: [] }>()
const { t } = useI18n()
const reasonId = useId()
const disabled = computed(() => props.blocked || props.busy || Boolean(props.reason))
</script>

<template>
  <t-tooltip :content="reason" :disabled="!reason" trigger="focus" placement="top">
    <t-button
      type="button"
      variant="outline"
      theme="default"
      size="small"
      class="kb-quick-chat"
      :aria-disabled="disabled"
      :aria-busy="busy"
      :aria-describedby="reason ? reasonId : undefined"
      :title="reason"
      @click.stop="!disabled && emit('start')"
    >
      <template #icon>
        <t-icon :name="busy ? 'loading' : 'chat-bubble'" size="14px" aria-hidden="true" />
      </template>
      {{ busy ? t('knowledgeList.quickChat.opening') : t('knowledgeList.quickChat.start') }}
    </t-button>
  </t-tooltip>
  <span v-if="reason" :id="reasonId" hidden>{{ reason }}</span>
</template>

<style scoped lang="less">
.kb-quick-chat {
  flex-shrink: 0;

  &[aria-disabled="true"] {
    opacity: 0.62;
    cursor: default;
  }

  &[aria-busy="true"] .t-icon {
    animation: kb-quick-chat-spin 1s linear infinite;
  }

  &:focus-visible {
    outline: 2px solid var(--td-brand-color);
    outline-offset: 2px;
  }

  @media (pointer: coarse) {
    min-height: 44px;
  }
}

@keyframes kb-quick-chat-spin {
  to { transform: rotate(360deg); }
}
</style>
