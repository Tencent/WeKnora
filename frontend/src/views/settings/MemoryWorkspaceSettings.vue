<template>
  <div class="memory-workspace-settings">
    <div class="section-header">
      <h2>{{ t('memoryWorkspaceSettings.title') }}</h2>
      <p class="section-description">{{ t('memoryWorkspaceSettings.description') }}</p>
    </div>

    <!-- The switch defaults to off because memory retains what users say
         across sessions. That makes the feature easy to miss, so the intro
         states plainly what turning it on does. -->
    <div class="intro">
      <t-icon name="info-circle" class="intro-icon" />
      <div>
        <p class="intro-title">{{ t('memoryWorkspaceSettings.introTitle') }}</p>
        <p class="intro-desc">{{ t('memoryWorkspaceSettings.introDescription') }}</p>
      </div>
    </div>

    <div class="settings-group">
      <div class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.enableLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.enableDescription') }}</p>
        </div>
        <div class="setting-control">
          <t-switch v-model="config.enabled" :disabled="!canEdit" @change="debouncedSave" />
        </div>
      </div>

      <div v-if="config.enabled" class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.writeModeLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.writeModeDescription') }}</p>
          <p class="desc hint">
            {{
              config.write_mode === 'auto'
                ? t('memoryWorkspaceSettings.writeModeAutoHint')
                : t('memoryWorkspaceSettings.writeModeExplicitHint')
            }}
          </p>
        </div>
        <div class="setting-control">
          <t-radio-group v-model="config.write_mode" :disabled="!canEdit" @change="debouncedSave">
            <t-radio-button value="explicit_only">
              {{ t('memoryWorkspaceSettings.writeModeExplicit') }}
            </t-radio-button>
            <t-radio-button value="auto">
              {{ t('memoryWorkspaceSettings.writeModeAuto') }}
            </t-radio-button>
          </t-radio-group>
        </div>
      </div>

      <div v-if="config.enabled && config.write_mode === 'auto'" class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.extractModelLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.extractModelDescription') }}</p>
        </div>
        <div class="setting-control" style="min-width: 280px">
          <ModelSelector
            model-type="KnowledgeQA"
            :selected-model-id="config.extract_model_id"
            :disabled="!canEdit"
            @update:selected-model-id="handleModelChange"
            @add-model="handleAddModel('chat')"
          />
        </div>
      </div>

      <div v-if="config.enabled && config.write_mode === 'auto'" class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.extractDelayLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.extractDelayDescription') }}</p>
        </div>
        <div class="setting-control">
          <t-input-number
            v-model="config.extract_delay_seconds"
            :min="5"
            :max="3600"
            :step="15"
            suffix="s"
            :disabled="!canEdit"
            @change="debouncedSave"
          />
        </div>
      </div>

      <div v-if="config.enabled && config.write_mode === 'auto'" class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.extractMinIntervalLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.extractMinIntervalDescription') }}</p>
        </div>
        <div class="setting-control">
          <t-input-number
            v-model="config.extract_min_interval_seconds"
            :min="0"
            :max="86400"
            :step="60"
            suffix="s"
            :disabled="!canEdit"
            @change="debouncedSave"
          />
        </div>
      </div>

      <div v-if="config.enabled" class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.vectorRecallLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.vectorRecallDescription') }}</p>
        </div>
        <div class="setting-control">
          <t-switch v-model="config.vector_recall" :disabled="!canEdit" @change="debouncedSave" />
        </div>
      </div>

      <div v-if="config.enabled && config.vector_recall" class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.embeddingModelLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.embeddingModelDescription') }}</p>
        </div>
        <div class="setting-control" style="min-width: 280px">
          <ModelSelector
            model-type="Embedding"
            :selected-model-id="config.embedding_model_id"
            :disabled="!canEdit"
            :clearable="true"
            @update:selected-model-id="handleEmbeddingModelChange"
            @add-model="handleAddModel('embedding')"
          />
        </div>
      </div>

      <div v-if="config.enabled" class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.conditioningLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.conditioningDescription') }}</p>
        </div>
        <div class="setting-control">
          <t-switch
            v-model="config.retrieval_conditioning"
            :disabled="!canEdit"
            @change="debouncedSave"
          />
        </div>
      </div>

      <div v-if="config.enabled && config.write_mode === 'auto'" class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.interestThresholdLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.interestThresholdDescription') }}</p>
        </div>
        <div class="setting-control">
          <t-input-number
            v-model="config.interest_threshold"
            :min="1"
            :max="20"
            :step="1"
            :disabled="!canEdit"
            @change="debouncedSave"
          />
        </div>
      </div>

      <div v-if="config.enabled && config.write_mode === 'auto'" class="setting-row instructions-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.instructionsLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.instructionsDescription') }}</p>
        </div>
        <div class="setting-control instructions-control">
          <t-textarea
            v-model="config.extract_instructions"
            :autosize="{ minRows: 3, maxRows: 8 }"
            :maxlength="1000"
            :disabled="!canEdit"
            :placeholder="t('memoryWorkspaceSettings.instructionsPlaceholder')"
            @blur="debouncedSave"
          />
        </div>
      </div>

      <div v-if="config.enabled" class="setting-row">
        <div class="setting-info">
          <label>{{ t('memoryWorkspaceSettings.maxItemsLabel') }}</label>
          <p class="desc">{{ t('memoryWorkspaceSettings.maxItemsDescription') }}</p>
        </div>
        <div class="setting-control">
          <t-input-number
            v-model="config.max_items"
            :min="10"
            :max="2000"
            :step="10"
            :disabled="!canEdit"
            @change="debouncedSave"
          />
        </div>
      </div>
    </div>
  </div>
</template>

<script lang="ts">
// Reopening the same workspace waits for its previous write before reading.
const pendingMemorySaves = new Map<number | null, Promise<unknown>>()
</script>

<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import ModelSelector from '@/components/ModelSelector.vue'
import { useAuthStore } from '@/stores/auth'
import { useUIStore } from '@/stores/ui'
import { getTenantMemoryConfig, updateTenantMemoryConfig, type MemoryConfig } from '@/api/memory'

const { t } = useI18n()
const authStore = useAuthStore()
const uiStore = useUIStore()

const config = reactive<MemoryConfig>({
  enabled: false,
  write_mode: 'explicit_only',
  extract_model_id: '',
  max_items: 200,
  extract_delay_seconds: 90,
  extract_min_interval_seconds: 300,
  extract_instructions: '',
  interest_threshold: 3,
  retrieval_conditioning: true,
  embedding_model_id: '',
  vector_recall: true,
})
const isInitializing = ref(true)
const configTenantId = authStore.effectiveTenantId
const viewInvalidated = ref(false)
const isCurrentView = () => !viewInvalidated.value && authStore.effectiveTenantId === configTenantId
const canEdit = computed(() => authStore.hasRole('admin') && !isInitializing.value && isCurrentView())

let savedConfig: MemoryConfig = { ...config }
let saveUncertain = false
let isSaving = false
let saveRequested = false
let initializationTimer: number | null = null
let saveTimer: number | null = null

const invalidateView = () => {
  viewInvalidated.value = true
  if (initializationTimer !== null) clearTimeout(initializationTimer)
  if (saveTimer !== null) clearTimeout(saveTimer)
  initializationTimer = null
  saveTimer = null
  saveRequested = false
}

const loadConfig = async () => {
  try {
    while (pendingMemorySaves.has(configTenantId)) {
      await pendingMemorySaves.get(configTenantId)?.catch(() => {})
      if (!isCurrentView()) return
    }
    const response = await getTenantMemoryConfig()
    if (!isCurrentView()) return
    if (!response.data) throw new Error('Missing memory configuration in load response')
    config.enabled = response.data.enabled ?? false
    config.write_mode = response.data.write_mode === 'auto' ? 'auto' : 'explicit_only'
    config.extract_model_id = response.data.extract_model_id || ''
    config.max_items = response.data.max_items || 200
    config.extract_delay_seconds = response.data.extract_delay_seconds || 90
    config.extract_min_interval_seconds = response.data.extract_min_interval_seconds || 300
    config.extract_instructions = response.data.extract_instructions || ''
    config.interest_threshold = response.data.interest_threshold || 3
    config.retrieval_conditioning = response.data.retrieval_conditioning !== false
    config.embedding_model_id = response.data.embedding_model_id || ''
    config.vector_recall = response.data.vector_recall !== false
    savedConfig = { ...config }
    await nextTick()
    await nextTick()
    if (!isCurrentView()) return
    // Give the switches a tick to settle so binding the loaded values does not
    // immediately fire a save.
    initializationTimer = window.setTimeout(() => {
      initializationTimer = null
      if (isCurrentView()) isInitializing.value = false
    }, 100)
  } catch (error: any) {
    if (isCurrentView()) console.error('Failed to load memory config:', error)
  }
}

const hasConfigChanged = () => saveUncertain || JSON.stringify(config) !== JSON.stringify(savedConfig)

const saveConfig = async () => {
  if (isSaving || !saveRequested || !canEdit.value) return
  saveRequested = false
  if (!hasConfigChanged()) return

  const submittedConfig = { ...config }
  isSaving = true
  let request: ReturnType<typeof updateTenantMemoryConfig> | undefined
  try {
    request = updateTenantMemoryConfig(submittedConfig)
    pendingMemorySaves.set(configTenantId, request)
    const response = await request
    if (!isCurrentView()) return
    if (!response.data) throw new Error('Missing memory configuration in save response')
    savedConfig = submittedConfig
    saveUncertain = false
    if (!hasConfigChanged()) MessagePlugin.success(t('memoryWorkspaceSettings.toasts.saveSuccess'))
  } catch (error: any) {
    if (!isCurrentView()) return
    // A failed acknowledgement may follow a committed write. The next user
    // edit must be sent even when it returns to the previously saved value.
    saveUncertain = true
    MessagePlugin.error(
      t('memoryWorkspaceSettings.toasts.saveFailed', { message: error?.message || '' }),
    )
  } finally {
    if (request && pendingMemorySaves.get(configTenantId) === request) pendingMemorySaves.delete(configTenantId)
    isSaving = false
    // Only a newer edit whose debounce expired may continue; failure alone
    // never creates a retry, and an unexpired debounce must keep its delay.
    if (saveRequested && saveTimer === null) void saveConfig()
  }
}

const debouncedSave = () => {
  if (!canEdit.value) return
  if (saveTimer !== null) clearTimeout(saveTimer)
  saveRequested = false
  saveTimer = window.setTimeout(() => {
    saveTimer = null
    saveRequested = true
    void saveConfig()
  }, 500)
}

const handleModelChange = (modelId: string) => {
  if (!canEdit.value) return
  config.extract_model_id = modelId
  debouncedSave()
}

const handleEmbeddingModelChange = (modelId: string) => {
  if (!canEdit.value) return
  config.embedding_model_id = modelId || ''
  debouncedSave()
}

const handleAddModel = (subSection: 'chat' | 'embedding') => {
  if (!canEdit.value) return
  uiStore.openSettings('models', subSection)
  window.dispatchEvent(
    new CustomEvent('settings-nav', { detail: { section: 'models', subsection: subSection } }),
  )
}

watch(() => authStore.effectiveTenantId, invalidateView, { flush: 'sync' })
onUnmounted(invalidateView)
onMounted(loadConfig)
</script>

<style lang="less" scoped>
@import (reference) '@/components/css/settings-section.less';

.memory-workspace-settings {
  width: 100%;
}

.section-header {
  .settings-section-header();
}

.intro {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 14px 16px;
  margin-bottom: 8px;
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-secondarycontainer);
}

.intro-icon {
  color: var(--td-brand-color);
  margin-top: 2px;
  flex-shrink: 0;
}

.intro-title {
  margin: 0 0 4px 0;
  font-size: var(--app-text-base);
  font-weight: 500;
  color: var(--td-text-color-primary);
}

.intro-desc {
  margin: 0;
  font-size: var(--app-text-md);
  line-height: 1.6;
  color: var(--td-text-color-secondary);
}

.settings-group {
  display: flex;
  flex-direction: column;
}

.setting-row {
  .setting-row();
}

.setting-info {
  .setting-info();

  .hint {
    margin-top: 4px !important;
    color: var(--td-text-color-placeholder);
  }
}

.setting-control {
  .setting-control();
}

// The custom prompt needs room to read, so this row stacks instead of putting a
// paragraph of rules into a narrow right-hand column.
.instructions-row {
  flex-direction: column;
  align-items: stretch;

  .setting-info {
    max-width: 100%;
    padding-right: 0;
    margin-bottom: 10px;
  }
}

.instructions-control {
  width: 100%;
  justify-content: stretch;
}
</style>
