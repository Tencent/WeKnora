<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue'
import { useLabels } from './useLabels'

const props = withDefaults(defineProps<{
  open: boolean
  title: string
  subtitle?: string
  wide?: boolean
  modal?: boolean
}>(), { modal: true })
const emit = defineEmits<{ close: [] }>()
const l = useLabels()

function onKey(e: KeyboardEvent) {
  if (props.open && e.key === 'Escape') emit('close')
}
onMounted(() => window.addEventListener('keydown', onKey))
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))
</script>

<template>
  <div v-if="open" class="qs-drawer-backdrop" :class="{ 'qs-drawer-backdrop--floating': !modal }"
    role="dialog" :aria-label="title" @click.self="modal && emit('close')">
    <aside class="qs-drawer" :class="{ 'qs-drawer--wide': wide }">
      <header class="qs-drawer-head">
        <div class="qs-drawer-titles">
          <h3>{{ title }}</h3>
          <small v-if="subtitle" class="qs-muted">{{ subtitle }}</small>
        </div>
        <div class="qs-line">
          <slot name="actions" />
          <button type="button" class="qs-icon-btn" :aria-label="l('关闭抽屉', 'Close drawer')" @click="emit('close')">×</button>
        </div>
      </header>
      <div class="qs-drawer-body qs-stack">
        <slot />
      </div>
    </aside>
  </div>
</template>
