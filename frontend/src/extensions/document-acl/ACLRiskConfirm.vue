<template>
  <t-dialog attach="body" class="acl-editor-dialog" :visible="visible" placement="center" width="min(420px, 94vw)"
    :z-index="3200" :close-on-overlay-click="false" :close-on-esc-keydown="true" @close="emit('cancel')">
    <template #header>
      <span class="acl-heading"><t-icon name="error-circle" />{{ t('confirmTitle') }}</span>
    </template>
    <div class="acl-risks" role="alert">
      <p v-for="warning in warnings" :key="warning">{{ t(warning) }}</p>
    </div>
    <template #footer>
      <div class="acl-footer">
        <t-button variant="outline" theme="default" @click="emit('cancel')">{{ t('back') }}</t-button>
        <t-button theme="danger" @click="emit('confirm')">{{ t('proceed') }}</t-button>
      </div>
    </template>
  </t-dialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { aclMessages } from './locales'
defineProps<{ visible: boolean; warnings: string[] }>()
const emit = defineEmits<{ confirm: []; cancel: [] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
</script>

<style src="./acl-editor-dialog.css"></style>
<style scoped>
.acl-heading :deep(.t-icon) { color: var(--td-warning-color); }
.acl-risks p { margin: 0; line-height: 1.6; }
.acl-risks p + p { margin-top: 8px; }
</style>
