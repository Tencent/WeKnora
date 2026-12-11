<template>
  <t-dialog
    :visible="true"
    :header="t('agent.transfer.import')"
    :confirm-btn="{ content: t('agent.transfer.create'), disabled: !canCreate, loading: saving }"
    :aria-label="t('agent.transfer.import')"
    :close-on-overlay-click="false"
    placement="center"
    role="dialog"
    aria-modal="true"
    @confirm="submit"
    @update:visible="onVisibilityChange"
  >
    <div class="agent-import">
      <div class="agent-import__file">
        <input ref="fileInput" type="file" accept=".json,application/json" hidden :disabled="saving" @change="selectFile" />
        <t-button variant="outline" :disabled="saving" @click="fileInput?.click()">{{ t('agent.transfer.file') }}</t-button>
        <span v-if="fileName">{{ fileName }}</span>
      </div>
      <p v-if="loading" role="status">{{ t('agent.transfer.loading') }}</p>
      <p v-if="error" role="alert" class="agent-import__error">{{ error }}</p>
      <template v-if="draft && resources && mapping">
        <label class="agent-import__field">
          {{ t('agent.transfer.name') }}
          <t-input v-model="name" :disabled="saving" />
        </label>
        <p v-if="nameTaken" role="alert" class="agent-import__error">{{ t('agent.transfer.nameTaken') }}</p>
        <p v-if="draft.description" class="agent-import__description">{{ draft.description }}</p>
        <details v-if="draft.config.system_prompt || draft.config.context_template">
          <summary>{{ t('agent.transfer.prompts') }}</summary>
          <p v-if="draft.config.system_prompt" class="agent-import__description">{{ draft.config.system_prompt }}</p>
          <p v-if="draft.config.context_template" class="agent-import__description">{{ draft.config.context_template }}</p>
        </details>
        <p>{{ t('agent.transfer.mapping') }}</p>
        <label class="agent-import__field">
          {{ t('agent.transfer.chatModel') }} · {{ draft.model || t('agent.transfer.unknown') }}
          <t-select v-model="mapping.model" :options="resourceOptions(resources.models, 'KnowledgeQA')"
            :placeholder="t('agent.transfer.choose')" :disabled="saving" filterable />
        </label>
        <label v-if="draft.rerankModel !== null" class="agent-import__field">
          {{ t('agent.transfer.rerankModel') }} · {{ draft.rerankModel || t('agent.transfer.unknown') }}
          <t-select v-model="mapping.rerankModel" :options="resourceOptions(resources.models, 'Rerank')"
            :placeholder="t('agent.transfer.choose')" :disabled="saving" filterable />
        </label>
        <label v-for="(kb, index) in draft.knowledgeBases" :key="index" class="agent-import__field">
          {{ t('agent.transfer.knowledgeBase') }} {{ index + 1 }} · {{ kb.name || t('agent.transfer.unknown') }}
          <t-select v-model="mapping.knowledgeBases[index]" :options="resourceOptions(resources.knowledgeBases, kb.kind)"
            :placeholder="t('agent.transfer.choose')" :disabled="saving" filterable />
        </label>
        <p v-if="duplicateKnowledgeBases" role="alert" class="agent-import__error">{{ t('agent.transfer.duplicateKnowledgeBases') }}</p>
        <t-checkbox v-if="draft.usesAllKnowledgeBases" v-model="mapping.useAllKnowledgeBases" :disabled="saving">
          {{ t('agent.transfer.useAll') }}
        </t-checkbox>
        <p>{{ t('agent.transfer.scope') }}</p>
      </template>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { createAgent, listAgents } from '../../api/agent'
import { useAuthStore } from '../../stores/auth'
import {
  createImportedAgentRequest, matchingResources, maxAgentFileBytes, parseAgentFile, suggestAgentMapping,
  type AgentFile, type AgentResource, type AgentResourceMapping, type AgentResources,
} from './agentPortability'
import { loadAgentResources } from './agentPortabilityResources'

const emit = defineEmits<{ close: []; imported: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const fileInput = ref<HTMLInputElement | null>(null)
const fileName = ref('')
const draft = ref<AgentFile | null>(null)
const resources = ref<AgentResources | null>(null)
const mapping = ref<AgentResourceMapping | null>(null)
const names = ref<string[]>([])
const name = ref('')
const error = ref('')
const loading = ref(false)
const saving = ref(false)
let generation = 0

const normalize = (value: string) => value.trim().toLowerCase()
const nameTaken = computed(() => names.value.some(candidate => normalize(candidate) === normalize(name.value)))
const duplicateKnowledgeBases = computed(() => {
  const ids = mapping.value?.knowledgeBases.filter(Boolean) ?? []
  return ids.length !== new Set(ids).size
})
const canCreate = computed(() => {
  const { value: file } = draft
  return file && mapping.value && resources.value && !nameTaken.value && !loading.value && !saving.value
    && !!createImportedAgentRequest(file, name.value, mapping.value, resources.value)
})

watch([() => auth.currentTenantId, () => auth.user?.id], () => {
  generation++
  emit('close')
}, { flush: 'sync' })
onBeforeUnmount(() => { generation++ })

function onVisibilityChange(visible: boolean) {
  if (!visible && !saving.value) emit('close')
}

function resourceOptions(list: AgentResource[], kind: AgentResource['kind'] | null) {
  const options = matchingResources(list, kind)
  const label = (resource: AgentResource) => resource.label || resource.name
  return options.map(resource => ({
    value: resource.id,
    label: options.some(other => other.id !== resource.id && label(other) === label(resource))
      ? `${label(resource)} · ${resource.id.slice(-8)}` : label(resource),
  }))
}

async function selectFile(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || saving.value) return
  const request = ++generation
  fileName.value = file.name
  draft.value = null
  resources.value = null
  mapping.value = null
  error.value = ''
  loading.value = true
  try {
    if (file.size > maxAgentFileBytes) {
      error.value = t('agent.transfer.fileTooLarge')
      return
    }
    let parsed: AgentFile
    try {
      parsed = parseAgentFile(await file.text())
    } catch (cause) {
      if (request === generation) {
        error.value = t(cause instanceof Error && cause.message === 'version'
          ? 'agent.transfer.unsupportedVersion' : 'agent.transfer.invalidFile')
      }
      return
    }
    if (request !== generation) return
    const [available, agents] = await Promise.all([loadAgentResources(), listAgents()])
    if (request !== generation) return
    names.value = agents.data.map(agent => agent.name)
    resources.value = available
    mapping.value = suggestAgentMapping(parsed, available)
    name.value = parsed.name
    draft.value = parsed
  } catch {
    if (request === generation) error.value = t('agent.transfer.loadFailed')
  } finally {
    if (request === generation) loading.value = false
  }
}

async function submit() {
  if (!canCreate.value || !draft.value || !mapping.value) return
  const request = generation
  saving.value = true
  error.value = ''
  try {
    const [available, agents] = await Promise.all([loadAgentResources(), listAgents()])
    if (request !== generation) return
    resources.value = available
    names.value = agents.data.map(agent => agent.name)
    if (nameTaken.value) return
    const payload = createImportedAgentRequest(draft.value, name.value, mapping.value, available)
    if (!payload) {
      error.value = t('agent.transfer.mappingChanged')
      return
    }
    const result = await createAgent(payload)
    if (request !== generation) return
    if (!result.data) throw new Error('Agent was not created')
    emit('imported')
  } catch {
    if (request === generation) error.value = t('agent.transfer.createFailed')
  } finally {
    if (request === generation) saving.value = false
  }
}
</script>

<style scoped>
.agent-import,
.agent-import__field {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.agent-import {
  gap: 12px;
  max-height: 58vh;
  overflow-y: auto;
  padding-inline-end: 4px;
  overflow-wrap: anywhere;
}
.agent-import__file {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.agent-import p { margin: 0; }
.agent-import__error { color: var(--td-error-color); }
.agent-import__description {
  max-height: 144px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
