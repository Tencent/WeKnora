<template>
  <t-dialog
    :visible="props.visible"
    :header="t('agent.transfer.import')"
    :confirm-btn="{ content: t('agent.transfer.create'), disabled: !canCreate, loading: saving }"
    :aria-label="t('agent.transfer.import')"
    :close-on-overlay-click="false"
    destroy-on-close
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
        <div class="agent-import__field">
          <span>{{ t('agent.transfer.chatModel') }} · {{ draft.model || t('agent.transfer.unknown') }}</span>
          <t-select
            :model-value="mapping.model || undefined"
            :options="resourceOptions(resources.models, 'KnowledgeQA')"
            :placeholder="t('agent.transfer.choose')"
            :disabled="saving"
            filterable
            @update:model-value="setChatModel"
          />
        </div>
        <div v-if="draft.rerankModel !== null" class="agent-import__field">
          <span>{{ t('agent.transfer.rerankModel') }} · {{ draft.rerankModel || t('agent.transfer.unknown') }}</span>
          <t-select
            :model-value="mapping.rerankModel || undefined"
            :options="resourceOptions(resources.models, 'Rerank')"
            :placeholder="t('agent.transfer.optionalSkip')"
            :disabled="saving"
            clearable
            filterable
            @update:model-value="setRerankModel"
          />
        </div>
        <div v-for="(kb, index) in draft.knowledgeBases" :key="index" class="agent-import__field">
          <span>{{ t('agent.transfer.knowledgeBase') }} {{ index + 1 }} · {{ kb.name || t('agent.transfer.unknown') }}</span>
          <t-select
            :model-value="mapping.knowledgeBases[index] || undefined"
            :options="kbResourceOptions(resources.knowledgeBases, kb.kind)"
            :placeholder="t('agent.transfer.optionalSkip')"
            :disabled="saving"
            clearable
            filterable
            @update:model-value="(value: unknown) => setKnowledgeBase(index, value)"
          />
        </div>
        <p v-if="duplicateKnowledgeBases" role="alert" class="agent-import__error">{{ t('agent.transfer.duplicateKnowledgeBases') }}</p>
        <div v-if="draft.usesAllKnowledgeBases" class="agent-import__field">
          <span>{{ t('agent.transfer.knowledgeBase') }}</span>
          <t-radio-group v-model="allKbScopeChoice" :disabled="saving" class="agent-import__radio-group">
            <t-radio value="none">{{ t('agent.transfer.useNone') }}</t-radio>
            <t-radio value="all">{{ t('agent.transfer.useAll') }}</t-radio>
          </t-radio-group>
        </div>
        <div v-if="showAccessLevel" class="agent-import__field">
          <span>{{ t('agent.transfer.accessLevel') }}</span>
          <t-select
            v-model="mapping.accessLevel"
            :options="accessLevelOptions"
            :disabled="saving"
          />
        </div>
        <p v-if="omittedTools.length" role="status" class="agent-import__warning">
          {{ t('agent.transfer.omittedTools', { tools: omittedTools.join(', ') }) }}
        </p>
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
  AGENT_ACCESS_LEVELS, createImportedAgentRequest, effectiveAgentMode, extractErrorMessage,
  matchingKnowledgeBases, matchingResources, maxAgentFileBytes, parseAgentFile,
  pruneUnavailableMapping, resolveImportedAllowedTools, suggestAgentMapping,
  type AgentFile, type AgentResource, type AgentResourceMapping, type AgentResources,
  type KnowledgeReference,
} from './agentPortability'
import { loadAgentResources } from './agentPortabilityResources'

const props = defineProps<{ visible: boolean }>()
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
const allKbScopeChoice = computed<'none' | 'all'>({
  get: () => (mapping.value?.useAllKnowledgeBases ? 'all' : 'none'),
  set: value => {
    if (mapping.value) mapping.value.useAllKnowledgeBases = value === 'all'
  },
})
const showAccessLevel = computed(() =>
  draft.value ? effectiveAgentMode(draft.value.config.agent_mode) === 'smart-reasoning' : false,
)
const accessLevelOptions = computed(() =>
  AGENT_ACCESS_LEVELS.map(level => ({
    value: level,
    label: t(`assistant.access.levels.${level}.label`),
  })),
)
const omittedTools = computed(() => {
  if (!draft.value || !resources.value) return []
  return resolveImportedAllowedTools(
    draft.value.config.allowed_tools,
    resources.value.availableTools,
    resources.value.switchManagedTools,
  ).omittedTools
})
const canCreate = computed(() => {
  const { value: file } = draft
  return file && mapping.value && resources.value && !nameTaken.value && !loading.value && !saving.value
    && !!createImportedAgentRequest(file, name.value, mapping.value, resources.value)
})

function resetState() {
  generation++
  fileName.value = ''
  draft.value = null
  resources.value = null
  mapping.value = null
  names.value = []
  name.value = ''
  error.value = ''
  loading.value = false
  saving.value = false
}

function readSelectedTenantStorage(): string {
  try {
    return localStorage.getItem('weknora_selected_tenant_id') ?? ''
  } catch {
    return ''
  }
}

let openedStorageTenant = readSelectedTenantStorage()

function abortForWorkspaceSwitch() {
  resetState()
  if (props.visible) emit('close')
}

function onStorageChange(event: StorageEvent) {
  if (event.key === null || event.key === 'weknora_selected_tenant_id' || event.key === 'weknora_token') {
    if (readSelectedTenantStorage() !== openedStorageTenant || event.key === 'weknora_token' || event.key === null) {
      abortForWorkspaceSwitch()
    }
  }
}

window.addEventListener('storage', onStorageChange)

watch(() => props.visible, visible => {
  if (visible) {
    openedStorageTenant = readSelectedTenantStorage()
  } else {
    resetState()
  }
}, { flush: 'sync' })
watch([() => auth.effectiveTenantId, () => auth.user?.id], () => {
  openedStorageTenant = readSelectedTenantStorage()
  abortForWorkspaceSwitch()
}, { flush: 'sync' })
onBeforeUnmount(() => {
  generation++
  window.removeEventListener('storage', onStorageChange)
})

function onVisibilityChange(visible: boolean) {
  if (!visible && !saving.value) emit('close')
}

function setChatModel(value: unknown) {
  if (mapping.value) mapping.value.model = typeof value === 'string' ? value : ''
}

function setRerankModel(value: unknown) {
  if (mapping.value) mapping.value.rerankModel = typeof value === 'string' ? value : ''
}

function setKnowledgeBase(index: number, value: unknown) {
  if (mapping.value) mapping.value.knowledgeBases[index] = typeof value === 'string' ? value : ''
}

function formatOptions(options: AgentResource[]) {
  const label = (resource: AgentResource) => resource.label || resource.name
  return options.map(resource => ({
    value: resource.id,
    label: options.some(other => other.id !== resource.id && label(other) === label(resource))
      ? `${label(resource)} · ${resource.id.slice(-8)}` : label(resource),
  }))
}

function resourceOptions(list: AgentResource[], kind: AgentResource['kind'] | null) {
  return formatOptions(matchingResources(list, kind))
}

function kbResourceOptions(list: AgentResource[], kind: KnowledgeReference['kind']) {
  const mode = effectiveAgentMode(draft.value?.config.agent_mode)
  return formatOptions(matchingKnowledgeBases(list, kind, mode))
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
        error.value = t(extractErrorMessage(cause) === 'version'
          ? 'agent.transfer.unsupportedVersion' : 'agent.transfer.invalidFile')
      }
      return
    }
    if (readSelectedTenantStorage() !== openedStorageTenant) {
      abortForWorkspaceSwitch()
      return
    }
    if (request !== generation) return
    const [available, agents] = await Promise.all([loadAgentResources({ includeTools: true }), listAgents()])
    if (request !== generation || readSelectedTenantStorage() !== openedStorageTenant) {
      if (readSelectedTenantStorage() !== openedStorageTenant) abortForWorkspaceSwitch()
      return
    }
    names.value = Array.isArray(agents?.data) ? agents.data.map(agent => agent.name) : []
    resources.value = available
    mapping.value = suggestAgentMapping(parsed, available)
    name.value = parsed.name
    draft.value = parsed
  } catch (cause) {
    if (request === generation) error.value = extractErrorMessage(cause) || t('agent.transfer.loadFailed')
  } finally {
    if (request === generation) loading.value = false
  }
}

async function submit() {
  if (!canCreate.value || !draft.value || !mapping.value) return
  if (readSelectedTenantStorage() !== openedStorageTenant) {
    abortForWorkspaceSwitch()
    return
  }
  const request = generation
  saving.value = true
  error.value = ''
  try {
    const [available, agents] = await Promise.all([loadAgentResources({ includeTools: true }), listAgents()])
    if (request !== generation || readSelectedTenantStorage() !== openedStorageTenant) {
      if (readSelectedTenantStorage() !== openedStorageTenant) abortForWorkspaceSwitch()
      return
    }
    resources.value = available
    names.value = Array.isArray(agents?.data) ? agents.data.map(agent => agent.name) : []
    if (nameTaken.value) return
    const payload = createImportedAgentRequest(draft.value, name.value, mapping.value, available)
    if (!payload) {
      mapping.value = pruneUnavailableMapping(draft.value, mapping.value, available).mapping
      error.value = t('agent.transfer.mappingChanged')
      return
    }
    if (readSelectedTenantStorage() !== openedStorageTenant) {
      abortForWorkspaceSwitch()
      return
    }
    const result = await createAgent(payload)
    if (request !== generation) return
    if (!result?.data) throw new Error('')
    emit('imported')
  } catch (cause) {
    if (request === generation) error.value = extractErrorMessage(cause) || t('agent.transfer.createFailed')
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
.agent-import__radio-group {
  display: grid;
  gap: 6px;
}
.agent-import p { margin: 0; }
.agent-import__error { color: var(--td-error-color); }
.agent-import__warning { color: var(--td-warning-color); }
.agent-import__description {
  max-height: 144px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
