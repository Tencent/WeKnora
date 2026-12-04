<template>
  <t-input :value="modelValue" :placeholder="placeholder" :aria-label="placeholder" clearable
    class="knowledge-name-filter" @change="update" @enter="emit('enter')" @clear="emit('clear')">
    <template #prefix-icon><t-icon name="search" /></template>
  </t-input>
</template>

<script setup lang="ts">
const props = defineProps<{ modelValue: string; placeholder: string; modelModifiers?: { trim?: boolean } }>()
const emit = defineEmits<{ 'update:modelValue': [value: string]; enter: []; clear: [] }>()
const update = (value: unknown) => {
  const text = String(value ?? '')
  emit('update:modelValue', props.modelModifiers?.trim ? text.trim() : text)
}
</script>

<style scoped>
.knowledge-name-filter { width: 220px; min-width: 100px; }
</style>
