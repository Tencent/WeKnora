<template>
  <span class="acl-control" @click.stop>
    <button v-if="state.can_manage" type="button" class="acl-trigger"
      :title="t('settings')" :aria-label="`${t('settings')} · ${documentTitle} · ${label}`" @click="visible = true">
      <t-icon :name="icon" size="13px" />{{ label }}
    </button>
    <span v-else class="acl-label"><t-icon :name="icon" size="13px" />{{ label }}</span>
    <DocumentACLDialog v-if="visible && state.can_manage" v-model:visible="visible" :document-id="documentId"
      :document-title="documentTitle" :tenant-id="state.tenant_id" @saved="emit('saved')" />
  </span>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import DocumentACLDialog from './DocumentACLDialog.vue'
import { aclMessages } from './locales'
import type { ACLListStatus } from './model'

const props = defineProps<{ state: ACLListStatus; documentId: string; documentTitle: string }>()
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
const visible = ref(false)
const icon = computed(() => ({ inherit: 'folder', restricted: 'lock-on', external: 'link' })[props.state.mode])
const label = computed(() => t(props.state.mode === 'inherit' ? 'inheritShort' : props.state.mode === 'restricted' ? 'restrictedShort' : 'externalShort'))
</script>

<style scoped>
.acl-control { display: inline-flex; flex: none; margin-inline-start: 6px; font-size: var(--app-text-sm); }
.acl-label, .acl-trigger { display: inline-flex; align-items: center; gap: 3px; color: var(--td-text-color-secondary); white-space: nowrap; }
.acl-trigger { font: inherit; background: transparent; border: 0; padding: 2px 4px; border-radius: var(--td-radius-default); cursor: pointer; }
.acl-trigger:hover, .acl-trigger:focus-visible { color: var(--td-brand-color); background: var(--td-brand-color-light); }
</style>
