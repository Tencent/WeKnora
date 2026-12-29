<template>
  <div ref="body" class="wiki-reader-body" v-html="html" @click="handleClick"></div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { hydrateProtectedFileImages } from '@/utils/security'
import { renderWikiMermaid } from './wikiMermaid'

const props = defineProps<{
  // Produced by WikiBrowser's sanitized Markdown renderer.
  html: string
  knowledgeBaseId: string
}>()

const emit = defineEmits<{
  navigate: [slug: string]
  'preview-image': [url: string]
}>()

const body = ref<HTMLElement | null>(null)

// Watch the element too. Leaving edit mode or reopening the drawer creates
// a new DOM subtree even when the rendered HTML hasn't changed.
watch([body, () => props.html, () => props.knowledgeBaseId], async ([root, , kbId], _, onCleanup) => {
  if (!root) return
  let current = true
  onCleanup(() => { current = false })
  // Shared KBs may reference files owned by a different tenant.
  await hydrateProtectedFileImages(root, { mode: 'knowledgeBase', kbId })
  if (current) await renderWikiMermaid(root)
}, { flush: 'post' })

function handleClick(event: MouseEvent) {
  const target = event.target as HTMLElement
  if (target.classList.contains('wiki-content-link')) {
    event.preventDefault()
    const slug = target.getAttribute('data-slug')
    if (slug) emit('navigate', slug)
  } else if (target.tagName.toLowerCase() === 'img') {
    event.preventDefault()
    const url = target.getAttribute('src')
    if (url) emit('preview-image', url)
  }
}
</script>

<style scoped lang="less">
.wiki-reader-body {
  line-height: 1.6;
  font-size: var(--app-text-base);
  color: var(--td-text-color-primary);

  :deep(pre.mermaid) {
    margin: 12px 0;
    padding: 12px;
    background: transparent;
    text-align: center;
    overflow-x: auto;

    svg {
      max-width: 100%;
      height: auto;
    }
  }

  :deep(h1) {
    font-size: var(--app-text-4xl);
    margin: 28px 0 16px;
    font-weight: 600;
    line-height: 1.4;
  }

  :deep(h2) {
    font-size: var(--app-text-2xl);
    margin: 24px 0 12px;
    font-weight: 600;
    line-height: 1.4;
  }

  :deep(h3) {
    font-size: var(--app-text-xl);
    margin: 20px 0 10px;
    font-weight: 600;
    line-height: 1.5;
  }

  :deep(h4),
  :deep(h5),
  :deep(h6) {
    font-size: var(--app-text-base);
    margin: 16px 0 8px;
    font-weight: 600;
    line-height: 1.5;
  }

  :deep(p) {
    margin: 0 0 14px;
  }

  :deep(ul),
  :deep(ol) {
    margin: 0 0 14px;
    padding-left: 24px;
  }

  :deep(li) {
    margin-bottom: 6px;
    line-height: 1.6;
  }

  :deep(li > p) {
    margin-bottom: 6px;
  }

  :deep(blockquote) {
    margin: 0 0 14px;
    padding: 10px 16px;
    background: var(--td-bg-color-secondarycontainer);
    border-left: 4px solid var(--td-component-border);
    border-radius: 0 4px 4px 0;
    color: var(--td-text-color-secondary);
  }

  :deep(code) {
    font-family: var(--app-font-family-mono);
    font-size: var(--app-text-md);
    padding: 2px 4px;
    background: var(--td-bg-color-secondarycontainer);
    border-radius: var(--app-radius-xs);
    color: var(--td-brand-color);
  }

  :deep(pre) {
    margin: 0 0 14px;
    padding: 12px 16px;
    background: var(--td-bg-color-secondarycontainer);
    border-radius: var(--app-radius-sm);
    overflow-x: auto;

    code {
      padding: 0;
      background: transparent;
      color: inherit;
    }
  }

  :deep(p:has(img)) {
    text-align: center;
    color: var(--td-text-color-secondary);
    font-size: var(--app-text-md);
    margin-top: 16px;
    margin-bottom: 24px;

    img {
      max-width: 100%;
      max-height: 400px;
      object-fit: contain;
      border-radius: var(--app-radius-sm);
      display: block;
      margin: 0 auto 8px;
      cursor: zoom-in;
      transition: opacity var(--app-motion-base);

      &:hover {
        opacity: 0.9;
      }
    }
  }

  :deep(a.wiki-content-link) {
    color: var(--td-brand-color);
    text-decoration: none;
    border-bottom: 1px dashed var(--td-brand-color);
    cursor: pointer;
    font-weight: 500;

    &:hover {
      border-bottom-style: solid;
      text-decoration: none !important;
    }
  }

  // ── Markdown tables (GFM) ──
  // Use `width: fit-content` so tables shrink to their content instead of
  // always stretching to fill the reader column, while still respecting
  // `max-width: 100%` and allowing horizontal scrolling for wide tables.
  :deep(table) {
    display: block;
    width: fit-content;
    max-width: 100%;
    overflow-x: auto;
    margin: 0 0 16px;
    border-collapse: collapse;
    font-size: var(--app-text-md);
    line-height: 1.55;
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    border-radius: var(--app-radius-sm);
    -webkit-overflow-scrolling: touch;
  }

  :deep(table thead) {
    background: var(--td-bg-color-secondarycontainer);
  }

  :deep(table th),
  :deep(table td) {
    padding: 8px 12px;
    border-bottom: 1px solid var(--td-component-stroke);
    border-right: 1px solid var(--td-component-stroke);
    text-align: left;
    vertical-align: top;
    word-break: break-word;
  }

  :deep(table th) {
    font-weight: 600;
    color: var(--td-text-color-primary);
    white-space: nowrap;
  }

  :deep(table th:last-child),
  :deep(table td:last-child) {
    border-right: none;
  }

  :deep(table tbody tr:last-child td) {
    border-bottom: none;
  }

  :deep(table tbody tr:hover) {
    background: var(--td-bg-color-secondarycontainer);
  }

  :deep(table code) {
    font-size: var(--app-text-sm);
  }
}
</style>
