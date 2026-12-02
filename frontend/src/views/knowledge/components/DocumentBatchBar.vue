<script setup lang="ts">
import { computed, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import FolderPickerMenu, { type FolderOption } from './FolderPickerMenu.vue';
import { MAX_BATCH_CANCEL_PARSE } from '../batchCancelParse';

const props = defineProps<{
  count: number;
  deleteLoading?: boolean;
  reparseLoading?: boolean;
  tagLoading?: boolean;
  downloadLoading?: boolean;
  stopParseLoading?: boolean;
  stopParseCount?: number;
  canStopParses?: boolean;
  canDownload?: boolean;
  canMutate?: boolean;
  // When true the bar stays visible even with 0 selections, so users can exit
  // batch mode from here without selecting anything first.
  visible?: boolean;
  /** Hidden when the knowledge base has no folder structure to file into. */
  showMoveToFolder?: boolean;
  folderOptions?: FolderOption[];
}>();

const emit = defineEmits<{
  (e: 'cancel'): void;
  (e: 'delete'): void;
  (e: 'reparse'): void;
  (e: 'stop-parses'): void;
  (e: 'batchTag'): void;
  (e: 'moveToFolder', folderPath: string): void;
  (e: 'download'): void;
  (e: 'selectLoaded'): void;
}>();

const { t } = useI18n();

const folderPickerVisible = ref(false);
const activeCount = computed(() => props.stopParseCount || 0);
const busy = computed(() => props.deleteLoading || props.reparseLoading || props.tagLoading ||
  props.downloadLoading || props.stopParseLoading);
</script>

<template>
  <transition name="batch-bar-fade">
    <div v-if="visible || count > 0" class="doc-batch-bar" role="region"
      :aria-label="t('knowledgeBase.selectedCount', { count })">
      <div class="batch-bar-inner">
        <div class="batch-bar-left">
          <span class="batch-bar-count">{{ t('knowledgeBase.selectedCount', { count }) }}</span>
          <t-button variant="text" theme="default" size="small" class="batch-bar-clear"
            :disabled="downloadLoading || stopParseLoading" @click="emit('selectLoaded')">
            {{ t('knowledgeBase.selectLoaded') }}
          </t-button>
          <t-button variant="text" theme="default" size="small" class="batch-bar-clear"
            :disabled="downloadLoading || stopParseLoading" @click="emit('cancel')">
            {{ t('knowledgeBase.clearSelection') }}
          </t-button>
        </div>
        <div class="batch-bar-actions">
          <slot name="assistant" />
          <t-tooltip v-if="canDownload" :content="t('knowledgeBase.batchDownloadHint')">
            <span class="batch-download-trigger">
              <t-button theme="primary" size="small" :loading="downloadLoading"
                :disabled="count === 0 || count > 200 || busy"
                @click="emit('download')">
                <template #icon><t-icon name="download" size="14px" /></template>
                {{ t(downloadLoading ? 'knowledgeBase.batchDownloading' : 'knowledgeBase.batchDownload') }}
              </t-button>
            </span>
          </t-tooltip>

          <t-popconfirm v-if="canMutate" theme="warning" :content="t('knowledgeBase.confirmBatchReparseDocument', { count })"
            :confirm-btn="{ content: t('knowledgeBase.confirmBatchReparse'), theme: 'warning' }"
            :cancel-btn="{ content: t('common.cancel') }" placement="top" @confirm="emit('reparse')">
            <t-button theme="default" variant="outline" size="small"
              :disabled="count === 0 || busy" :loading="reparseLoading" @click.stop>
              <template #icon><t-icon name="refresh" size="14px" /></template>
              {{ t('knowledgeBase.rebuildDocument') }}
            </t-button>
          </t-popconfirm>

          <t-popconfirm v-if="canStopParses && activeCount > 0" theme="warning"
            :content="t('knowledgeBase.batchStopParseConfirm', { count: activeCount })"
            :confirm-btn="{ content: t('knowledgeBase.cancelParse'), theme: 'danger' }"
            :cancel-btn="{ content: t('common.cancel') }" placement="top" @confirm="emit('stop-parses')">
            <t-button theme="warning" variant="outline" size="small" :loading="stopParseLoading"
              :disabled="activeCount > MAX_BATCH_CANCEL_PARSE || busy"
              :aria-label="t('knowledgeBase.cancelParse')"
              :title="t('knowledgeBase.batchStopParseLimit', { max: MAX_BATCH_CANCEL_PARSE })" @click.stop>
              <template #icon><t-icon name="close-circle" size="14px" /></template>
              {{ t('knowledgeBase.cancelParse') }}
            </t-button>
          </t-popconfirm>

          <t-button v-if="canMutate" theme="default" variant="outline" size="small"
            :disabled="count === 0 || busy" :loading="tagLoading"
            @click="emit('batchTag')">
            <template #icon><t-icon name="tag" size="14px" /></template>
            {{ t('knowledgeBase.batchTag') }}
          </t-button>

          <t-popup v-if="canMutate && showMoveToFolder" v-model:visible="folderPickerVisible" trigger="click"
            placement="top" overlay-class-name="card-more" destroy-on-close>
            <t-button theme="default" variant="outline" size="small"
              :disabled="count === 0 || busy">
              <template #icon><t-icon name="folder" size="14px" /></template>
              {{ t('knowledgeBase.moveToFolder.action') }}
            </t-button>
            <template #content>
              <div class="card-menu">
                <FolderPickerMenu :options="folderOptions || []"
                  @confirm="(path: string) => { folderPickerVisible = false; emit('moveToFolder', path) }" />
              </div>
            </template>
          </t-popup>

          <t-popconfirm v-if="canMutate" theme="warning" :content="t('knowledgeBase.confirmBatchDeleteDocument', { count })"
            :confirm-btn="{ content: t('knowledgeBase.confirmDelete'), theme: 'danger' }"
            :cancel-btn="{ content: t('common.cancel') }" placement="top" @confirm="emit('delete')">
            <t-button theme="danger" variant="outline" size="small"
              :disabled="count === 0 || busy" :loading="deleteLoading" @click.stop>
              <template #icon><t-icon name="delete" size="14px" /></template>
              {{ t('knowledgeBase.batchDelete') }}
            </t-button>
          </t-popconfirm>
        </div>
      </div>
    </div>
  </transition>
</template>

<style scoped lang="less">
.doc-batch-bar {
  position: relative;
  z-index: 5;
  width: 100%;
  max-width: 920px;
  margin: 0 auto;
  padding: 0 4px;
  box-sizing: border-box;
}

.batch-bar-inner {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 12px;
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  box-shadow: 0 6px 16px rgba(0, 0, 0, 0.08);
}

.batch-bar-left {
  display: flex;
  flex-wrap: nowrap;
  align-items: center;
  gap: 4px;
  min-width: 0;
  flex: 0 0 auto;
}

.batch-bar-count {
  font-size: var(--app-text-md);
  font-weight: 500;
  color: var(--td-text-color-secondary);
  white-space: nowrap;
}

.batch-bar-clear {
  flex-shrink: 0;
  padding: 0 6px !important;
  height: 28px !important;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary) !important;

  &:hover {
    color: var(--td-text-color-primary) !important;
  }
}

.batch-bar-actions {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
}

.batch-bar-actions > * { flex-shrink: 0; }

.batch-download-trigger {
  display: inline-flex;
}

.batch-bar-fade-enter-active,
.batch-bar-fade-leave-active {
  transition: transform var(--app-motion-base) ease, opacity var(--app-motion-base) ease;
}

.batch-bar-fade-enter-from,
.batch-bar-fade-leave-to {
  opacity: 0;
  transform: translateY(6px);
}
</style>
