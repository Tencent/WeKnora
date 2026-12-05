<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import { createDocumentChunk } from '@/api/knowledge-base/index';

const props = defineProps<{ knowledgeId: string; documentEnabled: boolean }>();
const emit = defineEmits<{ created: [chunk: { id: string; index_status?: string }] }>();
const { t } = useI18n();
const visible = ref(false);
const content = ref('');
const enabled = ref(props.documentEnabled);
const saving = ref(false);
const contentBytes = computed(() => new TextEncoder().encode(content.value.trim()).length);
const canSave = computed(() => contentBytes.value > 0 && contentBytes.value <= 200000 && !saving.value);
let active = true;
onUnmounted(() => { active = false; });
watch(() => props.knowledgeId, () => { visible.value = false; content.value = ''; });

function open() {
  content.value = '';
  enabled.value = props.documentEnabled;
  visible.value = true;
}

async function save() {
  if (!canSave.value) return;
  const knowledgeId = props.knowledgeId;
  saving.value = true;
  try {
    const result: any = await createDocumentChunk(knowledgeId, {
      content: content.value.trim(), is_enabled: props.documentEnabled && enabled.value,
    });
    if (!active || props.knowledgeId !== knowledgeId) return;
    visible.value = false;
    content.value = '';
    if (result.data?.index_status === 'failed') MessagePlugin.warning(t('knowledgeBase.chunkSavedIndexFailed'));
    else MessagePlugin.success(t('common.saveSuccess'));
    emit('created', result.data);
  } catch (error: any) {
    if (active && props.knowledgeId === knowledgeId) MessagePlugin.error(error?.message || t('common.saveFailed'));
  } finally {
    if (active) saving.value = false;
  }
}
</script>

<template>
  <t-button size="small" variant="outline" @click="open">
    <template #icon><t-icon name="add" /></template>
    {{ t('knowledgeBase.addManualChunk') }}
  </t-button>
  <t-dialog v-model:visible="visible" :header="t('knowledgeBase.addManualChunk')" width="680px"
    :confirm-btn="{ content: t('common.save'), loading: saving, disabled: !canSave }"
    :cancel-btn="{ content: t('common.cancel'), disabled: saving }"
    :close-on-overlay-click="!saving" :close-on-esc-keydown="!saving" :close-btn="!saving" @confirm="save">
    <div class="manual-chunk-form">
      <t-alert theme="warning" :message="t('knowledgeBase.manualChunkReparseWarning')" />
      <p>{{ t('knowledgeBase.manualChunkTextHint') }}</p>
      <t-textarea v-model="content" :placeholder="t('knowledgeBase.editChunkContent')"
        :autosize="{ minRows: 8, maxRows: 18 }" :disabled="saving" />
      <div class="manual-chunk-footer">
        <label><t-switch v-model="enabled" :disabled="saving || !documentEnabled" /> {{ t('knowledgeBase.manualChunkEnabled') }}</label>
        <span :class="{ 'manual-chunk-limit': contentBytes > 200000 }">{{ contentBytes }} / 200000 bytes</span>
      </div>
    </div>
  </t-dialog>
</template>

<style scoped>
.manual-chunk-form { display: flex; flex-direction: column; gap: 16px; }
.manual-chunk-form p { margin: 0; color: var(--td-text-color-secondary); }
.manual-chunk-footer, .manual-chunk-footer label { display: flex; align-items: center; gap: 8px; }
.manual-chunk-footer { justify-content: space-between; color: var(--td-text-color-secondary); }
.manual-chunk-limit { color: var(--td-error-color); }
</style>
