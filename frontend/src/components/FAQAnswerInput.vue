<template>
  <div class="faq-answer-input" @paste="handlePaste">
    <div class="faq-answer-input-field">
      <t-textarea :model-value="modelValue" :placeholder="placeholder" :autosize="{ minRows: 3, maxRows: 6 }"
        @update:model-value="emit('update:modelValue', $event)" />
      <slot name="action" />
    </div>
    <p class="paste-hint">{{ $t('knowledgeEditor.faq.linkedImagePasteHint') }}</p>
    <FAQAnswerPreview v-if="modelValue.includes('![')" :content="modelValue" />
  </div>
</template>

<script setup lang="ts">
import { nextTick } from 'vue'
import { faqImagePasteMarkdown } from '@/utils/faqImagePaste'
import FAQAnswerPreview from './FAQAnswerPreview.vue'

const props = defineProps<{ modelValue: string; placeholder: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

function handlePaste(event: ClipboardEvent) {
  const target = event.target
  const html = event.clipboardData?.getData('text/html')
  if (!(target instanceof HTMLTextAreaElement) || !html || html.length > 1_000_000) return
  const markdown = faqImagePasteMarkdown(new DOMParser().parseFromString(html, 'text/html'))
  if (markdown === undefined) return
  event.preventDefault()
  const start = target.selectionStart
  const end = target.selectionEnd
  emit('update:modelValue', props.modelValue.slice(0, start) + markdown + props.modelValue.slice(end))
  void nextTick(() => target.setSelectionRange(start + markdown.length, start + markdown.length))
}
</script>

<style scoped>
.faq-answer-input { width: 100%; min-width: 0; }
.faq-answer-input-field { position: relative; }
.paste-hint { margin: 6px 0; font-size: var(--app-text-xs); color: var(--td-text-color-placeholder); }
</style>
