<script setup lang="ts">
import { onMounted, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { listKnowledgeFiles, uploadKnowledgeFile } from '@/api/knowledge-base'
import { generateIterationCases, type IterationDraft } from '@/api/requirement-impact'

const props = defineProps<{ knowledgeBaseId: string; canEdit: boolean }>()
const emit = defineEmits<{ 'open-source-doc': [id: string] }>()
const { t } = useI18n()
const label = (key: string) => t(`knowledgeEditor.wikiBrowser.iteration.${key}`)
const picker = ref<HTMLInputElement>()
const uid = useId()
const selected = ref('')
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const draft = ref<IterationDraft>()
const options = ref<Array<{ value: string; label: string }>>([])
const evidence = ref<NonNullable<IterationDraft['evidence']>[number]>()

function select(id: string) {
  selected.value = id
  draft.value = undefined
  evidence.value = undefined
  error.value = ''
}

async function load() {
  loading.value = true
  try {
    const pageSize = 100
    for (let page = 1; ; page++) {
      const { data, total } = await listKnowledgeFiles(props.knowledgeBaseId, { page, page_size: pageSize })
      const rows = (data || []) as Array<{ id: string; title?: string; file_name?: string }>
      options.value.push(...rows.map(row => ({ value: row.id, label: row.title || row.file_name || row.id })))
      if (rows.length < pageSize || page * pageSize >= total) break
    }
  } catch (e) {
    error.value = message(e)
  } finally {
    loading.value = false
  }
}

function message(e: unknown) {
  return (e as { message?: string })?.message || label('failed')
}

async function upload(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || busy.value) return
  busy.value = true
  error.value = ''
  try {
    const response = await uploadKnowledgeFile(props.knowledgeBaseId, { file }).catch((e: any) => {
      if (e?.code === 'duplicate_file' && e?.data?.id) return e
      throw e
    })
    const doc = response.data
    if (!doc?.id) throw new Error(label('failed'))
    if (!options.value.some(option => option.value === doc.id)) {
      options.value.unshift({ value: doc.id, label: doc.title || doc.file_name || file.name })
    }
    select(doc.id)
  } catch (e) {
    error.value = message(e)
  } finally {
    busy.value = false
  }
}

async function generate() {
  if (!selected.value || busy.value) return
  busy.value = true
  select(selected.value)
  try {
    const result = await generateIterationCases(props.knowledgeBaseId, selected.value)
    draft.value = result.data
  } catch (e) {
    error.value = message(e)
  } finally {
    busy.value = false
  }
}

function showEvidence(target: string) {
  evidence.value = draft.value?.evidence?.find(item => item.id === target)
}

onMounted(load)
</script>

<template>
  <section class="iteration-workbench">
    <h3>{{ label('title') }}</h3>
    <p>{{ label('intro') }}</p>
    <div class="iteration-actions">
      <t-select :model-value="selected" :options="options" :loading="loading" :disabled="busy"
        :placeholder="label('select')" filterable @change="select(String($event ?? ''))" />
      <template v-if="canEdit">
        <input ref="picker" type="file" hidden :disabled="busy" @change="upload" />
        <t-button variant="outline" :disabled="busy" @click="picker?.click()">
          {{ label('upload') }}
        </t-button>
        <t-button :disabled="!selected || busy" :loading="busy" @click="generate">{{ label('generate') }}</t-button>
      </template>
    </div>
    <p v-if="!canEdit">{{ label('writeAccess') }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <template v-if="draft">
      <h4>{{ label('draft') }}<template v-if="draft.iteration"> · {{ draft.iteration }}</template></h4>
      <article v-for="item in draft.cases" :key="item.id" class="iteration-case">
        <h4>{{ item.point }}</h4>
        <dl>
          <dt>{{ label('precondition') }}</dt><dd>{{ item.precondition }}</dd>
          <dt>{{ label('data') }}</dt><dd>{{ item.data }}</dd>
          <dt>{{ label('steps') }}</dt><dd>{{ item.steps }}</dd>
          <dt>{{ label('expected') }}</dt><dd>{{ item.expected }}</dd>
        </dl>
        <details>
          <summary>{{ label('evidence') }}</summary>
          <ul>
            <li v-for="link in item.links" :key="`${link.target}:${link.label}`">
              <a :href="`#${uid}-evidence`" @click.prevent="showEvidence(link.target)">{{ link.label }}</a>
            </li>
          </ul>
        </details>
      </article>
      <p v-if="!draft.cases.length">{{ label('noCases') }}</p>
      <aside v-if="draft.pending.length">
        <h4>{{ label('pending') }}</h4>
        <ul><li v-for="reason in draft.pending" :key="reason">{{ reason }}</li></ul>
      </aside>
      <details v-if="draft.evidence?.length">
        <summary>{{ label('comparison') }}</summary>
        <ul>
          <li v-for="item in draft.evidence" :key="item.id">
            {{ label(item.role) }} · <a :href="`#${uid}-evidence`" @click.prevent="showEvidence(item.id)">{{ item.path }}</a>
          </li>
        </ul>
      </details>
    </template>
    <t-dialog :visible="!!evidence" :header="evidence?.path" :footer="false" @close="evidence = undefined">
      <div v-if="evidence" :id="`${uid}-evidence`">
        <p>{{ label(evidence.role) }} · {{ label(evidence.changed ? 'changed' : 'unchanged') }}</p>
        <p class="revision">{{ evidence.base }} → {{ evidence.head }}</p>
        <p v-if="evidence.truncated">{{ label('excerpt') }}</p>
        <pre>{{ evidence.excerpt }}</pre>
        <t-button v-if="evidence.role === 'prd'" variant="outline" @click="emit('open-source-doc', selected); evidence = undefined">
          {{ label('openPrd') }}
        </t-button>
      </div>
    </t-dialog>
  </section>
</template>

<style scoped>
.iteration-workbench { padding: 1rem 1.5rem; overflow: auto; flex: 1; }
.iteration-actions { display: flex; align-items: center; flex-wrap: wrap; gap: .75rem; }
.iteration-actions :deep(.t-select) { width: min(24rem, 100%); }
.iteration-case { padding: 1rem; margin-block: .75rem; border: 1px solid var(--td-component-stroke); border-radius: var(--app-radius-md); }
.iteration-case h4 { margin-top: 0; }
.iteration-case dl { display: grid; grid-template-columns: auto 1fr; gap: .5rem 1rem; }
.iteration-case dd { margin: 0; }
.revision, pre { overflow-wrap: anywhere; }
pre { white-space: pre-wrap; max-height: 45vh; overflow: auto; }
</style>
