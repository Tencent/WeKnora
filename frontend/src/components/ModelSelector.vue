<template>
  <div class="model-selector">
    <t-select
      :value="selectedModelId"
      @change="handleModelChange"
      :placeholder="placeholderText"
      :disabled="disabled"
      :loading="loading"
      :status="status"
      :clearable="clearable"
      filterable
      style="width: 100%;"
    >
      <template v-if="selectedModel && showContextWindow" #valueDisplay>
        <span class="selected-model">
          <span class="selected-model__name">{{ modelDisplayName(selectedModel) }}</span>
          <span
            class="model-ctx"
            :class="{ 'model-ctx--default': isDefaultContextWindow(selectedModel.parameters?.context_window) }"
            :title="contextWindowTitle(selectedModel.parameters?.context_window)"
          >{{ formatContextWindow(selectedModel.parameters?.context_window) }}</span>
        </span>
      </template>
      <!-- 已有的模型选项 -->
      <t-option
        v-for="model in models"
        :key="model.id"
        :value="model.id"
        :label="modelDisplayName(model)"
      >
        <div class="model-option">
          <t-icon name="check-circle-filled" class="model-icon" />
          <span class="model-name">{{ modelDisplayName(model) }}</span>
          <span v-if="model.display_name" class="model-raw-name">{{ model.name }}</span>
          <t-tag v-if="model.is_builtin" size="small" theme="primary">{{ $t('model.builtinTag') }}</t-tag>
          <t-tag v-if="isDefaultModelForType(model, modelType)" size="small" theme="success">{{ $t('model.defaultTag') }}</t-tag>
          <span
            v-if="showContextWindow"
            class="model-ctx"
            :class="{ 'model-ctx--default': isDefaultContextWindow(model.parameters?.context_window) }"
            :title="contextWindowTitle(model.parameters?.context_window)"
          >{{ formatContextWindow(model.parameters?.context_window) }}</span>
        </div>
      </t-option>
      
      <!-- 添加模型选项（在底部） -->
      <t-option
        v-if="!disabled"
        value="__add_model__"
        class="add-model-option"
      >
        <div class="model-option add">
          <t-icon name="add" class="add-icon" />
          <span class="model-name">{{ $t('model.addModelInSettings') }}</span>
        </div>
      </t-option>
    </t-select>
    <div v-if="fallback" class="fallback-chain">
      <span v-for="id in fallbackIds" :key="id" class="fallback-chip">
        <span class="fallback-chip__name">{{ modelById(id) ? modelDisplayName(modelById(id)!) : id }}</span>
        <button type="button" class="fallback-chip__remove" :disabled="disabled" @click="removeFallback(id)">×</button>
      </span>
      <t-select
        v-if="chainLength < 10 && fallbackOptions.length"
        class="fallback-add"
        :value="''"
        :disabled="disabled"
        :placeholder="$t('model.fallbackAdd')"
        filterable
        @change="addFallback"
      >
        <t-option v-for="model in fallbackOptions" :key="model.id" :value="model.id" :label="modelDisplayName(model)" />
      </t-select>
      <span class="fallback-hint">{{ $t('model.fallbackHint', { count: chainLength }) }}</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onMounted } from 'vue'
import { type ModelConfig } from '@/api/model'
import { useChatResourcesStore } from '@/stores/chatResources'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { filterModelsByType } from './modelSelectorFilter'
import { isDefaultModelForType } from '@/utils/modelDefaults'
import {
  formatContextWindow,
  isDefaultContextWindow,
  effectiveContextWindow,
  modelHasContextWindow,
} from '@/utils/contextWindow'

interface Props {
  modelType: 'KnowledgeQA' | 'Embedding' | 'Rerank' | 'VLLM' | 'ASR'
  selectedModelId?: string
  disabled?: boolean
  placeholder?: string
  status?: 'default' | 'success' | 'warning' | 'error'
  clearable?: boolean
  // 可选：外部传入的所有模型列表，如果提供则不调用API
  allModels?: ModelConfig[]
  // 备选模型：主模型限流或不可用时按顺序降级。仅对话模型入口开启。
  fallback?: boolean
  fallbackModelIds?: string[]
}

const props = withDefaults(defineProps<Props>(), {
  disabled: false,
  placeholder: '',
  status: 'default',
  clearable: false,
})

const emit = defineEmits<{
  'update:selectedModelId': [value: string]
  'update:fallbackModelIds': [value: string[]]
  'add-model': []
}>()

const models = ref<ModelConfig[]>([])
const loading = ref(false)
const { t } = useI18n()
const chatResources = useChatResourcesStore()

const placeholderText = computed(() => {
  return props.placeholder || t('model.selectModelPlaceholder')
})

const modelDisplayName = (model: ModelConfig) => {
  const displayName = model.display_name?.trim()
  return displayName || model.name || ''
}

const showContextWindow = computed(() => modelHasContextWindow(props.modelType))

const contextWindowTitle = (tokens?: number) => {
  if (isDefaultContextWindow(tokens)) {
    return t('model.editor.contextWindowDefaultHint', { value: formatContextWindow(tokens) })
  }
  return t('model.editor.contextWindowTokens', { count: effectiveContextWindow(tokens) })
}

// 外部传入 allModels 时跟着 prop 走；否则用空间级缓存，设置页改完窗口立刻能看见。
watch(
  () => [props.allModels, props.modelType, chatResources.allModels] as const,
  ([newModels]) => {
    const source = Array.isArray(newModels) ? newModels : chatResources.allModels
    models.value = filterModelsByType(source, props.modelType)
  },
  { immediate: true },
)

const selectedModel = computed(() => {
  if (!props.selectedModelId) return null
  return models.value.find(m => m.id === props.selectedModelId)
})

// 加载模型列表（仅在未提供 allModels 时调用）
const loadModels = async () => {
  if (props.allModels) {
    return
  }

  loading.value = true
  try {
    await chatResources.ensureModels()
    models.value = filterModelsByType(chatResources.allModels, props.modelType)
  } catch (error) {
    console.error(t('model.loadFailed'), error)
    MessagePlugin.error(t('model.loadFailed'))
    models.value = []
  } finally {
    loading.value = false
  }
}

// 处理模型选择变化
const MAX_FALLBACK_CHAIN = 10

const fallbackIds = computed(() => (props.fallbackModelIds ?? []).filter(id => id && id !== props.selectedModelId))

const chainLength = computed(() => (props.selectedModelId ? 1 : 0) + fallbackIds.value.length)

const fallbackOptions = computed(() =>
  models.value.filter(m => m.id && m.id !== props.selectedModelId && !fallbackIds.value.includes(m.id)),
)

const modelById = (id: string) => models.value.find(m => m.id === id)

const handleModelChange = (value?: string) => {
  // 如果选择的是添加模型选项，触发添加事件而不更新选中值
  if (value === '__add_model__') {
    emit('add-model')
    return
  }
  const next = value || ''
  emit('update:selectedModelId', next)
  if (props.fallback && fallbackIds.value.includes(next)) {
    emit('update:fallbackModelIds', fallbackIds.value.filter(id => id !== next))
  }
}

const addFallback = (value?: string) => {
  if (!value || value === '__add_model__' || chainLength.value >= MAX_FALLBACK_CHAIN) return
  if (value === props.selectedModelId || fallbackIds.value.includes(value)) return
  emit('update:fallbackModelIds', [...fallbackIds.value, value])
}

const removeFallback = (id: string) => {
  emit('update:fallbackModelIds', fallbackIds.value.filter(item => item !== id))
}

// 暴露刷新方法给父组件
defineExpose({
  refresh: loadModels
})

onMounted(() => {
  // 只有在没有提供 allModels 时才加载
  if (!props.allModels) {
    loadModels()
  }
})
</script>

<style lang="less" scoped>
.model-selector {
  width: 100%;
}

.model-option {
  display: flex;
  align-items: center;
  gap: 8px;
  
  .model-icon {
    font-size: var(--app-text-base);
    color: var(--td-brand-color);
  }
  
  .add-icon {
    font-size: var(--app-text-base);
    color: var(--td-brand-color);
  }
  
  .model-name {
    flex: 0 1 auto;
    min-width: 0;
    font-size: var(--app-text-md);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .model-raw-name {
    flex: 1;
    min-width: 0;
    font-size: var(--app-text-sm);
    color: var(--td-text-color-placeholder);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .model-ctx {
    margin-left: auto;
  }
  
  &.add {
    .model-name {
      color: var(--td-brand-color);
      font-weight: 500;
    }
  }
}

.model-ctx {
  flex-shrink: 0;
  font-size: var(--app-text-xs);
  font-variant-numeric: tabular-nums;
  color: var(--td-text-color-secondary);
  background: var(--td-bg-color-secondarycontainer);
  padding: 0 6px;
  border-radius: var(--app-radius-xs);
  line-height: 18px;

  &--default {
    color: var(--td-text-color-placeholder);
  }
}

.fallback-chain {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 8px;
}

.fallback-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
  padding: 0 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-bg-color-secondarycontainer);
  line-height: 22px;

  &__name {
    font-size: var(--app-text-sm);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  &__remove {
    border: 0;
    background: transparent;
    color: var(--td-text-color-placeholder);
    cursor: pointer;
    padding: 0;
    line-height: 1;
  }
}

.fallback-add {
  width: 140px;
}

.fallback-hint {
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.selected-model {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  max-width: 100%;

  &__name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}
</style>
