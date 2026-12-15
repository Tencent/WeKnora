<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useLabels } from './useLabels'

export interface DiffBlock {
  label?: string
  before?: string
  after?: string
}

const props = defineProps<{
  open: boolean
  title: string
  message?: string
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
  diffs?: DiffBlock[]
}>()
const emit = defineEmits<{ confirm: []; cancel: [] }>()
const l = useLabels()
const el = ref<HTMLDialogElement>()

watch(() => props.open, (visible) => {
  const node = el.value
  if (!node) return
  if (visible && !node.open) node.showModal()
  else if (!visible && node.open) node.close()
}, { flush: 'post', immediate: true })

onBeforeUnmount(() => {
  if (el.value?.open) el.value.close()
})

function onBackdrop(e: MouseEvent) {
  if (e.target === el.value) emit('cancel')
}
</script>

<template>
  <dialog ref="el" class="qs-dialog" :aria-label="title" @cancel.prevent="emit('cancel')" @click="onBackdrop">
    <div class="qs-dialog-card qs-stack">
      <header class="qs-title">
        <h3>{{ title }}</h3>
        <button type="button" class="qs-icon-btn" :aria-label="l('关闭', 'Close')" @click="emit('cancel')">×</button>
      </header>
      <p v-if="message" class="qs-dialog-msg">{{ message }}</p>
      <div v-if="diffs?.length" class="qs-stack">
        <div v-for="(item, idx) in diffs" :key="idx" class="qs-diff-pair">
          <small v-if="item.label" class="qs-muted">{{ item.label }}</small>
          <div v-if="item.before" class="qs-diff qs-diff--del">
            <span class="qs-diff-tag">{{ l('变更前', 'Before') }}</span>
            <pre>{{ item.before }}</pre>
          </div>
          <div v-if="item.after" class="qs-diff qs-diff--add">
            <span class="qs-diff-tag">{{ l('变更后', 'After') }}</span>
            <pre>{{ item.after }}</pre>
          </div>
        </div>
      </div>
      <footer class="qs-dialog-foot">
        <button type="button" @click="emit('cancel')">{{ cancelLabel || l('取消', 'Cancel') }}</button>
        <button type="button" :class="danger ? 'qs-btn-danger' : 'primary'" @click="emit('confirm')">
          {{ confirmLabel || l('确认', 'Confirm') }}
        </button>
      </footer>
    </div>
  </dialog>
</template>
