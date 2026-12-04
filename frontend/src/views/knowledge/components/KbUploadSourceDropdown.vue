<template>
  <div class="kb-upload-source-dropdown">
    <input
      ref="fileInputRef"
      type="file"
      class="hidden-file-input"
      multiple
      :accept="acceptFileTypes || undefined"
      @change="(e) => handleFilesChange(e, false)"
    />
    <input
      ref="folderInputRef"
      type="file"
      class="hidden-file-input"
      webkitdirectory
      multiple
      @change="(e) => handleFilesChange(e, true)"
    />

    <t-tooltip :content="tooltipText" placement="top">
      <t-dropdown
        :options="dropdownOptions"
        trigger="click"
        :placement="placement"
        @click="handleActionSelect"
      >
        <t-button
          variant="text"
          theme="default"
          :class="['kb-upload-source-trigger', triggerClass]"
          :data-guide="dataGuide || undefined"
          :aria-label="tooltipText"
          size="small"
        >
          <template #icon>
            <component v-if="triggerIconComponent" :is="triggerIconComponent" size="18px" :stroke-width="1.7" class="kb-source-icon" />
            <t-icon v-else :name="triggerIcon" size="18px" />
          </template>
          <span v-if="triggerLabel">{{ triggerLabel }}</span>
        </t-button>
      </t-dropdown>
    </t-tooltip>

    <t-dialog
      v-model:visible="urlDialogVisible"
      :header="t('knowledgeBase.importURLTitle')"
      :confirm-btn="{ content: t('common.confirm'), theme: 'primary' }"
      :cancel-btn="{ content: t('common.cancel') }"
      width="500px"
      @confirm="handleUrlDialogConfirm"
      @cancel="handleUrlDialogCancel"
    >
      <div class="url-import-form">
        <div class="url-input-label">{{ t('knowledgeBase.urlLabel') }}</div>
        <t-input
          v-model="urlInputValue"
          :placeholder="t('knowledgeBase.urlPlaceholder')"
          clearable
          autofocus
          @enter="handleUrlDialogConfirm"
        />
        <div class="url-input-tip">{{ t('knowledgeBase.urlTip') }}</div>
      </div>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, h } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin, Icon as TIcon } from 'tdesign-vue-next'
import { AddIcon, FileAddIcon, UploadIcon, FolderAddIcon, LinkIcon, EditIcon } from 'tdesign-icons-vue-next'
import { nextTick } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useEditorResourcesStore } from '@/stores/editorResources'
import { preflightOfficeFiles } from '@/utils/officeEncryption'
import { isFeishuDocumentURL } from '@/api/feishuPersonal'
import { feishuMessages } from '@/i18n/feishuPersonal'
import {
  filterUploadFiles,
  type UploadPreflight,
} from '../utils/uploadSources'

const props = withDefaults(defineProps<{
  acceptFileTypes?: string
  supportedFileTypes?: string[]
  includeManual?: boolean
  includeFeishu?: boolean
  triggerIcon?: string
  triggerLabel?: string
  triggerClass?: string
  dataGuide?: string
  tooltip?: string
  placement?: 'top' | 'bottom' | 'bottom-right' | 'bottom-left'
}>(), {
  acceptFileTypes: '',
  supportedFileTypes: () => [],
  includeManual: false,
  triggerIcon: 'file-add',
  triggerClass: '',
  dataGuide: '',
  tooltip: '',
  placement: 'bottom-right',
})

const emit = defineEmits<{
  files: [files: File[], preflight: UploadPreflight]
  url: [url: string]
  manual: []
  feishu: [url: string]
}>()

const { t } = useI18n()
const { t: ft } = useI18n({ useScope: 'local', messages: feishuMessages })

const fileInputRef = ref<HTMLInputElement | null>(null)
const folderInputRef = ref<HTMLInputElement | null>(null)
const urlDialogVisible = ref(false)
const urlInputValue = ref('')

const tooltipText = computed(() => props.tooltip || t('knowledgeBase.addDocument'))

const triggerIconComponent = computed(() => ({
  add: AddIcon,
  'file-add': FileAddIcon,
  upload: UploadIcon,
}[props.triggerIcon]));

const sourceIconProps = { size: '18px', strokeWidth: 1.7, class: 'kb-source-icon' };

const dropdownOptions = computed(() => {
  const options = [
    {
      content: t('upload.uploadDocument'),
      value: 'upload',
      prefixIcon: () => h(FileAddIcon, sourceIconProps),
    },
    {
      content: t('upload.uploadFolder'),
      value: 'uploadFolder',
      prefixIcon: () => h(FolderAddIcon, sourceIconProps),
    },
    {
      content: t('knowledgeBase.importURL'),
      value: 'importURL',
      prefixIcon: () => h(LinkIcon, sourceIconProps),
    },
  ]
  if (props.includeManual) {
    options.push({
      content: t('upload.onlineEdit'),
      value: 'manualCreate',
      prefixIcon: () => h(EditIcon, sourceIconProps),
    })
  }
  return options
    .concat(props.includeFeishu ? [{ content: ft('title'), value: 'feishu', prefixIcon: () => h(LinkIcon, sourceIconProps) }] : [])
})

const handleActionSelect = (data: { value: string }) => {
  switch (data.value) {
    case 'feishu':
      emit('feishu', '')
      break
    case 'upload':
      fileInputRef.value?.click()
      break
    case 'uploadFolder':
      folderInputRef.value?.click()
      break
    case 'importURL':
      urlInputValue.value = ''
      urlDialogVisible.value = true
      break
    case 'manualCreate':
      emit('manual')
      break
    default:
      break
  }
}

const handleFilesChange = async (event: Event, fromFolder: boolean) => {
  const auth = useAuthStore()
  const owner = `${auth.user?.id}:${auth.effectiveTenantId}`
  const stillOwner = () => owner === `${auth.user?.id}:${auth.effectiveTenantId}`
  const input = event.target as HTMLInputElement
  const originalFiles = Array.from(input.files || [])
  input.value = ''
  if (!originalFiles.length) return
  // Await the actual engine request before reading the parent's computed types.
  try {
    await useEditorResourcesStore().ensureParserEngines()
    await nextTick()
  } catch {
    if (!stillOwner()) return
    emit('files', [], { originalFiles, rejectedFiles: originalFiles.map(file => ({ file, reason: 'engine_unavailable' })) })
    return
  }
  if (!stillOwner()) return
  const result = filterUploadFiles(originalFiles, { supportedFileTypes: props.supportedFileTypes, fromFolder })
  const checked = await preflightOfficeFiles(result.validFiles)
  if (!stillOwner()) return
  emit('files', checked.accepted, { originalFiles, rejectedFiles: [...result.rejectedFiles, ...checked.rejectedDetails] })
}

const handleUrlDialogConfirm = () => {
  const url = urlInputValue.value.trim()
  if (!url) {
    MessagePlugin.warning(t('knowledgeBase.urlRequired'))
    return
  }
  try {
    new URL(url)
  } catch {
    MessagePlugin.warning(t('knowledgeBase.invalidURL'))
    return
  }
  urlDialogVisible.value = false
  urlInputValue.value = ''
  if (props.includeFeishu && isFeishuDocumentURL(url)) emit('feishu', url)
  else emit('url', url)
}

const handleUrlDialogCancel = () => {
  urlDialogVisible.value = false
  urlInputValue.value = ''
}

const openUrlDialog = () => {
  urlInputValue.value = ''
  urlDialogVisible.value = true
}

const openFilePicker = () => fileInputRef.value?.click()

defineExpose({ openUrlDialog, openFilePicker })
</script>

<style lang="less" scoped>
.hidden-file-input {
  position: absolute;
  width: 0;
  height: 0;
  opacity: 0;
  pointer-events: none;
}

.kb-upload-source-trigger {
  color: var(--td-text-color-secondary);

  &:hover {
    color: var(--td-brand-color);
  }
}

.url-import-form {
  .url-input-label {
    margin-bottom: 8px;
    font-size: var(--app-text-base);
    font-weight: 500;
    color: var(--td-text-color-primary);
  }

  .url-input-tip {
    margin-top: 8px;
    font-size: var(--app-text-sm);
    line-height: 1.5;
    color: var(--td-text-color-placeholder);
  }
}
</style>

<style lang="less">
// Use consistent rounded strokes for this small family of document-source actions.
.kb-source-icon path {
  stroke-linecap: round;
  stroke-linejoin: round;
}
</style>
