<script setup lang="ts">
import { ref } from 'vue'
import { getKnowledgeDetailsCon, KNOWLEDGE_CHUNK_PAGE_SIZE, listKnowledgeFiles } from '@/api/knowledge-base'
import type { Anchor } from '@/api/quality'
import { pathID, rowsOf, useWorkspace } from './workspace'

type Document = { id: string; title?: string; file_name?: string }
type Chunk = { id: string; knowledge_id: string; knowledge_base_id: string; chunk_index: number
  content_revision: number; content: string; index_status?: string; is_enabled?: boolean }

defineProps<{ allowGroup?: boolean }>()
const emit = defineEmits<{ pick: [Anchor]; group: [Anchor] }>()
const { kb, run, signal, label: l, busy, error } = useWorkspace()
const visible = ref(false)
const term = ref('')
const docs = ref<Document[]>([])
const selected = ref<Document>()
const chunks = ref<Chunk[]>([])
const page = ref(0)
const more = ref(false)
function search() {
  void run(async () => {
    selected.value = undefined
    chunks.value = []
    const res = await listKnowledgeFiles(kb.id, { page: 1, page_size: 100, keyword: term.value.trim() }, { signal })
    docs.value = rowsOf<Document>(res.data)
  })
}
function browse(file: Document, next = 1) {
  void run(async () => {
    if (next === 1) chunks.value = []
    selected.value = file
    const res = await getKnowledgeDetailsCon(pathID(file.id), next, kb.type === 'faq' ? 'faq' : undefined)
    if (signal.aborted) return
    const rows = rowsOf<Chunk>(res.data).filter(c => c.knowledge_base_id === kb.id && c.knowledge_id === file.id)
    chunks.value.push(...rows)
    page.value = next
    more.value = next * KNOWLEDGE_CHUNK_PAGE_SIZE < Number(res.total)
  })
}
function pick(doc: Document, row?: Chunk, newGroup = false) {
  const a = { knowledge_id: doc.id, chunk_id: row?.id, revision: row?.content_revision }
  if (newGroup) emit('group', a)
  else emit('pick', a)
  visible.value = false
  selected.value = undefined
  chunks.value = []
}
</script>
<template>
  <div class="qs-stack">
    <button type="button" class="link" :disabled="busy" @click="visible = !visible; if (visible) search()">
      {{ visible ? l('收起文档', 'Close files') : l('从知识库选择证据', 'Browse evidence') }}
    </button>
    <template v-if="visible">
      <div class="qs-line">
        <input v-model="term" class="grow" :placeholder="l('搜索文档标题', 'Search titles')" @keydown.enter.prevent="search" />
        <button type="button" :disabled="busy" @click="search">{{ l('搜索', 'Search') }}</button>
      </div>
      <p v-if="error" role="alert">{{ error }}</p>
      <div v-if="!selected" class="qs-list">
        <button v-for="doc in docs" :key="doc.id" class="qs-tile" type="button" :disabled="busy" @click="browse(doc)">
          {{ doc.title || doc.file_name || doc.id }}
        </button>
        <small v-if="!busy && !docs.length">{{ l('没有匹配的文档', 'No matching files') }}</small>
      </div>
      <template v-else>
        <div class="qs-line">
          <strong>{{ selected.title || selected.file_name || selected.id }}</strong>
          <button type="button" @click="pick(selected)">{{ l('选整篇文档', 'Use document') }}</button>
        </div>
        <div class="qs-list">
          <div v-for="row in chunks" :key="row.id" class="qs-tile">
            <small>#{{ row.chunk_index + 1 }} · v{{ row.content_revision }} · {{ row.index_status }}</small>
            <p>{{ row.content.slice(0, 240) }}</p>
            <div v-if="row.is_enabled !== false && (!row.index_status || row.index_status === 'ready')" class="qs-line">
              <button type="button" @click="pick(selected,row)">{{ l('选用此片段', 'Use passage') }}</button>
              <button v-if="allowGroup" type="button" @click="pick(selected,row,true)">{{ l('新增必需组', 'New required group') }}</button>
            </div>
            <small v-else>{{ l('片段未启用或尚未就绪', 'Disabled or not yet indexed') }}</small>
          </div>
          <button v-if="more" type="button" :disabled="busy" @click="browse(selected,page+1)">{{ l('更多片段', 'More passages') }}</button>
        </div>
      </template>
    </template>
  </div>
</template>
