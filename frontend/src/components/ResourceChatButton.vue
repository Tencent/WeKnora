<script setup lang="ts">
import { computed, useId } from 'vue'

const props = defineProps<{
  busy: boolean
  blocked?: boolean
  label: string
  busyLabel: string
  buttonClass?: string
  primary?: boolean
  reason?: string
}>()
const emit = defineEmits<{ start: [] }>()
const reasonId = useId()
const disabled = computed(() => props.blocked || props.busy || Boolean(props.reason))
</script>

<template>
  <t-tooltip :content="reason" :disabled="!reason" trigger="focus" placement="top">
    <t-button
      type="button"
      :variant="primary ? 'base' : 'outline'"
      :theme="primary ? 'primary' : 'default'"
      :block="primary"
      size="small"
      class="resource-chat-button" :class="buttonClass"
      :aria-disabled="disabled"
      :aria-busy="busy"
      :aria-describedby="reason ? reasonId : undefined"
      :title="reason"
      @click.stop="!disabled && emit('start')"
    >
      <template #icon>
        <t-icon :name="busy ? 'loading' : 'chat-bubble'" size="14px" aria-hidden="true" />
      </template>
      {{ busy ? busyLabel : label }}
    </t-button>
  </t-tooltip>
  <span v-if="reason" :id="reasonId" hidden>{{ reason }}</span>
</template>

<style scoped lang="less">
.resource-chat-button {
  flex-shrink: 0;

  &[aria-disabled="true"] {
    opacity: 0.62;
    cursor: default;
  }

  &[aria-busy="true"] .t-icon {
    animation: resource-chat-button-spin 1s linear infinite;
  }

  &:focus-visible {
    outline: 2px solid var(--td-brand-color);
    outline-offset: 2px;
  }

  @media (pointer: coarse) {
    min-height: 44px;
  }
}

@keyframes resource-chat-button-spin {
  to { transform: rotate(360deg); }
}
</style>
