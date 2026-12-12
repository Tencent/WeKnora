<template>
  <span class="acl-control" @click.stop>
    <button v-if="state.can_manage" type="button" class="acl-trigger"
      :title="t('settings')" :aria-label="`${t('settings')} · ${documentTitle} · ${label}`" @click="emit('open')">
      <t-icon :name="icon" size="13px" />{{ label }}<t-icon name="chevron-down" size="12px" />
    </button>
    <span v-else class="acl-label"><t-icon :name="icon" size="13px" />{{ label }}</span>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { aclMessages } from './locales'
import type { ACLListStatus } from './model'

const props = defineProps<{ state: ACLListStatus; documentTitle: string }>()
const emit = defineEmits<{ open: [] }>()
const { t } = useI18n({ useScope: 'local', messages: aclMessages, fallbackLocale: 'en-US' })
const icon = computed(() => ({ inherit: 'folder', restricted: 'lock-on', external: 'link' })[props.state.mode])
const label = computed(() => t(props.state.mode === 'inherit' ? 'inheritShort' : props.state.mode === 'restricted' ? 'restrictedShort' : 'externalShort'))
</script>

<style scoped>
.acl-control { display: inline-flex; flex: none; margin-inline-start: 6px; font-size: var(--app-text-sm); }
.acl-label, .acl-trigger { display: inline-flex; align-items: center; gap: 3px; color: var(--td-text-color-secondary); white-space: nowrap; }
.acl-trigger { color: var(--td-brand-color); font: inherit; background: transparent; border: 0; padding: 2px 4px; border-radius: var(--td-radius-default); cursor: pointer; }
.acl-trigger:hover, .acl-trigger:focus-visible { color: var(--td-brand-color); background: var(--td-brand-color-light); }
</style>
