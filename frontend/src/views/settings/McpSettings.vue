<template>
  <div class="mcp-settings">
    <div class="section-header">
      <h2>{{ $t('mcpSettings.title') }}</h2>
      <p class="section-description">
        {{ $t('mcpSettings.description') }}
      </p>
    </div>

    <div v-if="loading" class="loading-container">
      <t-loading :text="$t('common.loading')" />
    </div>

    <template v-else>
      <Teleport to="#toolbox-toolbar" defer>
        <t-input v-if="services.length > 0" v-model="query" class="list-search" :placeholder="$t('menu.search')"
          :aria-label="$t('menu.search')" clearable>
          <template #prefix-icon><t-icon name="search" size="16px" /></template>
        </t-input>
      </Teleport>
      <div v-if="services.length === 0 && !authStore.hasRole('admin')" class="empty-state">
        <t-empty :description="$t('mcpSettings.empty')" />
      </div>

      <div v-else-if="services.length > 0 && filteredServices.length === 0" class="empty-state">
        <t-empty :description="$t('common.noResult')" />
        <t-button variant="outline" @click="query = ''">{{ $t('common.clear') }}</t-button>
        <t-button v-if="authStore.hasRole('admin')" variant="text" @click="handleAdd">
          {{ $t('mcpSettings.addService') }}
        </t-button>
      </div>
      <div v-else class="services-grid">
        <article v-for="service in filteredServices" :key="service.id" class="service-card">
          <div class="service-card__main">
            <div class="service-card__body">
              <div class="service-card__header">
                <div class="service-card__badge" aria-hidden="true">
                  <t-icon name="tools" size="14px" />
                </div>
                <h3 class="service-card__title" :title="service.name">{{ service.name }}</h3>
                <span v-if="service.is_builtin" class="service-card__builtin">{{ $t('mcpSettings.builtin') }}</span>
                <div v-if="authStore.hasRole('admin')" class="service-card__actions">
                  <!-- Builtin rows come from config/builtin_mcp.yaml and cannot be edited here. -->
                  <button v-if="!service.is_builtin" type="button" class="service-card__icon-btn" :disabled="togglingIds.has(service.id)"
                    :title="$t('common.edit')"
                    :aria-label="`${service.name} · ${$t('common.edit')}`" @click="handleEdit(service)">
                    <t-icon name="edit" size="14px" />
                  </button>
                  <button v-if="!service.is_builtin" type="button" class="service-card__icon-btn service-card__icon-btn--danger"
                    :disabled="togglingIds.has(service.id)" :title="$t('common.delete')"
                    :aria-label="`${service.name} · ${$t('common.delete')}`" @click="handleDelete(service)">
                    <t-icon name="delete" size="14px" />
                  </button>
                </div>
              </div>
              <p v-if="serviceUsage(service)" class="service-card__desc" :title="serviceUsage(service)">
                {{ serviceUsage(service).replace(/\s+/g, ' ') }}
              </p>
              <div v-else class="service-card__empty-usage">
                <button v-if="authStore.hasRole('admin') && !service.is_builtin" type="button"
                  :disabled="togglingIds.has(service.id)"
                  class="service-card__add-usage" @click="handleEdit(service, 1)">
                  <t-icon name="add" size="14px" />
                  {{ $t('mcpSettings.addUsageInstructions') }}
                </button>
                <span v-else>{{ $t('mcpSettings.noUsageInstructions') }}</span>
              </div>
              <div class="service-card__footer">
                <div class="service-card__metadata">
                  <component v-if="!isOAuthService(service) || oauthState(service) !== 'reauth_required'"
                    :is="authStore.hasRole('admin') ? 'button' : 'span'" class="service-card__tools"
                    :type="authStore.hasRole('admin') ? 'button' : undefined"
                    :disabled="authStore.hasRole('admin') ? togglingIds.has(service.id) : undefined"
                    :class="{ 'is-stale': visibleCatalog(service)?.stale, 'is-missing': !visibleCatalog(service) }"
                    :title="$t('mcpMetadata.toolsAndUsage')"
                    @click="authStore.hasRole('admin') && handleEdit(service, 1)">
                    <t-icon v-if="visibleCatalog(service)?.stale" name="error-circle" size="14px" />
                    <span class="service-card__tools-label">
                      {{ visibleCatalog(service) ? $t('mcpSettings.toolCount', { count: visibleCatalog(service)?.tool_count }) : $t('mcpSettings.toolsNotSynced') }}
                      <template v-if="visibleCatalog(service)?.stale"> · {{ $t('mcpSettings.toolsStale') }}</template>
                    </span>
                    <t-icon v-if="authStore.hasRole('admin')" name="chevron-right" size="14px" />
                  </component>
                  <span class="service-card__type">{{ getTransportTypeLabel(service.transport_type) }}</span>
                </div>
                <component :is="authStore.hasRole('admin') && !service.is_builtin ? 'button' : 'span'"
                  class="service-card__status" :class="{ 'is-enabled': service.enabled || service.is_builtin }"
                  :type="authStore.hasRole('admin') && !service.is_builtin ? 'button' : undefined"
                  :role="authStore.hasRole('admin') && !service.is_builtin ? 'switch' : undefined"
                  :aria-checked="authStore.hasRole('admin') && !service.is_builtin ? service.enabled : undefined"
                  :aria-label="`${service.name} · ${$t('mcpServiceDialog.enableService')}`"
                  :disabled="togglingIds.has(service.id)"
                  :title="!service.is_builtin && authStore.hasRole('admin') ? $t(service.enabled ? 'common.off' : 'common.on') : undefined"
                  @click="handleToggleEnabled(service)">
                  <t-loading v-if="togglingIds.has(service.id)" size="12px" />
                  <span v-else class="service-card__status-dot" aria-hidden="true" />
                  {{ $t(service.enabled || service.is_builtin ? 'common.on' : 'common.off') }}
                </component>
              </div>
              <!-- The current user's own OAuth authorization, for every role. -->
              <div v-if="isOAuthService(service)" class="service-card__oauth">
                <span v-if="oauthState(service) !== 'unknown'" class="service-card__oauth-state"
                  :class="`is-${oauthState(service)}`">
                  {{ $t(oauthStateLabel(service)) }}
                </span>
                <button type="button" class="service-card__oauth-btn service-card__oauth-btn--primary"
                  :disabled="oauthBusy(service)" @click="handleAuthorizeService(service)">
                  <t-loading v-if="oauthBusy(service)" size="12px" />
                  {{ $t(oauthState(service) === 'authorized' || oauthState(service) === 'refreshable' ? 'mcpSettings.reconnect' : 'mcpSettings.connect') }}
                </button>
                <button v-if="oauthState(service) === 'authorized' || oauthState(service) === 'refreshable'" type="button"
                  class="service-card__oauth-btn" :disabled="oauthBusy(service)" @click="handleRevokeService(service)">
                  {{ $t('mcpSettings.revoke') }}
                </button>
              </div>
            </div>
          </div>
        </article>
        <button
          v-if="authStore.hasRole('admin')"
          type="button"
          class="service-card service-card--add"
          @click="handleAdd"
        >
          <span class="service-card--add__icon" aria-hidden="true">
            <add-icon />
          </span>
          <span class="service-card--add__label">{{ $t('mcpSettings.addService') }}</span>
        </button>
      </div>
    </template>

    <!-- Add/Edit Drawer -->
    <McpServiceDialog
      v-model:visible="dialogVisible"
      :service="currentService"
      :mode="dialogMode"
      :initial-step="dialogInitialStep"
      @success="handleDialogSuccess"
      @created="handleDialogCreated"
      @service-updated="handleServiceUpdated"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { MessagePlugin } from 'tdesign-vue-next'
import { AddIcon } from 'tdesign-icons-vue-next'
import { useI18n } from 'vue-i18n'
import {
  listMCPServices,
  refreshMCPMetadata,
  updateMCPService,
  deleteMCPService,
  type MCPService
} from '@/api/mcp-service'
import McpServiceDialog from './components/McpServiceDialog.vue'
import { useConfirmDelete } from '@/components/settings/useConfirmDelete'
import { useAuthStore } from '@/stores/auth'
import { matchesResourceQuery } from '@/utils/resourceListSearch'
import { useAssistantPageContext } from '@/composables/useAssistantPageContext'
import { useAssistantStore, type AssistantMcpServiceDraft } from '@/stores/assistant'
import { useAssistantDataChange } from '@/utils/assistantDataChange'
import { useMcpOAuth } from '@/composables/useMcpOAuth'

const emit = defineEmits<{ count: [value: number] }>()
const { t } = useI18n()
const authStore = useAuthStore()
const confirmDelete = useConfirmDelete()
const route = useRoute()
const router = useRouter()
const assistant = useAssistantStore()

const services = ref<MCPService[]>([])
const loading = ref(false)
const dialogVisible = ref(false)
const dialogMode = ref<'add' | 'edit'>('add')
const currentService = ref<MCPService | null>(null)
const dialogInitialStep = ref<0 | 1>(0)
let dialogSession = 0
const togglingIds = ref(new Set<string>())
const serviceUsage = (service: MCPService) => service.usage_instructions?.trim() || service.description?.trim() || ''
const query = ref('')
const filteredServices = computed(() => services.value.filter((service) =>
  matchesResourceQuery({ name: service.name, description: serviceUsage(service) }, query.value),
))

const directoryGenerations = new Map<string, number>()
const directoriesNeedingRefresh = ref(new Set<string>())
const invalidateDirectory = (id: string) => {
  const generation = (directoryGenerations.get(id) ?? 0) + 1
  directoryGenerations.set(id, generation)
  return generation
}
onBeforeUnmount(() => { directoryGenerations.clear() })

const oauth = useMcpOAuth({
  onAuthorized: (id) => {
    MessagePlugin.success(t('mcpSettings.toasts.authorized'))
    const generation = invalidateDirectory(id)
    directoriesNeedingRefresh.value.add(id)
    void refreshMCPMetadata(id).then((snapshot) => {
      if (directoryGenerations.get(id) !== generation || oauthStateForId(id) !== 'authorized') return
      const service = services.value.find(item => item.id === id)
      if (service) {
        service.catalog = { tool_count: snapshot.tools.length, stale: snapshot.stale, synced_at: snapshot.synced_at }
        directoriesNeedingRefresh.value.delete(id)
      }
    }).catch((error) => {
      if (directoryGenerations.get(id) !== generation || oauthStateForId(id) !== 'authorized') return
      console.error('Failed to refresh MCP tools:', error)
      MessagePlugin.error(t('mcpMetadata.failed'))
    })
  },
  onError: (action, error) => {
    console.error(`Failed to ${action} MCP OAuth:`, error)
    MessagePlugin.error(t(action === 'authorize' ? 'mcpSettings.toasts.authorizeFailed' : 'mcpSettings.toasts.revokeFailed'))
  },
})
const isOAuthService = (service: MCPService) =>
  !!service.id && !!service.is_builtin && service.auth_config?.auth_type === 'oauth'
const oauthStateForId = (id: string) => oauth.entries[id]?.state ?? 'unknown'
const oauthState = (service: MCPService) => oauthStateForId(service.id)
const visibleCatalog = (service: MCPService) =>
  isOAuthService(service) && (directoriesNeedingRefresh.value.has(service.id) ||
    !['authorized', 'refreshable'].includes(oauthState(service))) ? undefined : service.catalog
const oauthBusy = (service: MCPService) => !!oauth.entries[service.id]?.busy
const oauthStateLabel = (service: MCPService) => {
  switch (oauthState(service)) {
    case 'authorized': return 'mcpSettings.connected'
    case 'refreshable': return 'mcpSettings.willRefresh'
    default: return 'mcpSettings.notConnected'
  }
}

// Authorizing never saves the service, so it also works on builtin rows,
// which the API does not let anyone change.
const handleAuthorizeService = (service: MCPService) => {
  if (!isOAuthService(service)) return
  invalidateDirectory(service.id)
  void oauth.authorize(service.id)
}

const handleRevokeService = (service: MCPService) => {
  if (!isOAuthService(service)) return
  confirmDelete({
    title: t('mcpSettings.revokeConfirmTitle'),
    body: t('mcpSettings.revokeConfirmBuiltinBody', {
      name: service.name || t('mcpSettings.unnamed'),
    }),
    confirmText: t('mcpSettings.revoke'),
    onConfirm: async () => {
      invalidateDirectory(service.id)
      await oauth.revoke(service.id)
      if (oauthState(service) === 'reauth_required') MessagePlugin.success(t('mcpSettings.toasts.revoked'))
    },
  })
}

useAssistantPageContext(() => {
  const service = dialogVisible.value && dialogMode.value === 'edit' ? currentService.value : null
  return {
    page: 'mcp_services',
    ...(service?.id ? { mcpServiceId: service.id, mcpServiceName: service.name } : {}),
  }
})

// Load MCP services
const loadServices = async () => {
  loading.value = true
  try {
    services.value = await listMCPServices()
    emit('count', services.value.length)
    for (const service of services.value) {
      if (isOAuthService(service)) void oauth.refresh(service.id)
    }
  } catch (error) {
    MessagePlugin.error(t('mcpSettings.toasts.loadFailed'))
    console.error('Failed to load MCP services:', error)
  } finally {
    loading.value = false
  }
}

// Handle add button click
const handleAdd = () => {
  dialogSession++
  currentService.value = null
  dialogMode.value = 'add'
  dialogInitialStep.value = 0
  dialogVisible.value = true
}

// Explicit buttons keep selecting card text separate from editing a service.
const handleEdit = (service: MCPService, initialStep: 0 | 1 = 0) => {
  if (!authStore.hasRole('admin') || (service.id && togglingIds.value.has(service.id))) return
  dialogSession++
  currentService.value = { ...service }
  dialogMode.value = 'edit'
  dialogInitialStep.value = initialStep
  dialogVisible.value = true
}

// Handle dialog success (edit-mode update): close + refresh.
const handleDialogSuccess = () => {
  dialogSession++
  dialogVisible.value = false
  loadServices()
}

// Handle first create: keep the drawer open and flip it to edit mode bound to
// the newly created service, so OAuth authorization and "test connection"
// (both of which need a saved service id) are usable right away. The list is
// refreshed in the background; we prefer the freshly-fetched record so the
// edit form sees server-side fields (e.g. credential metadata).
const handleDialogCreated = async (created: MCPService) => {
  const session = dialogSession
  await loadServices()
  if (!dialogVisible.value || session !== dialogSession) return
  const full = services.value.find((s) => s.id === created.id) || created
  currentService.value = { ...full }
  dialogMode.value = 'edit'
}

// Keep an existing list row's identity while syncing all fields returned by the server.
const applyServiceSnapshot = (target: MCPService, updated: MCPService) => {
  for (const key of Object.keys(target) as (keyof MCPService)[]) {
    if (!(key in updated)) delete target[key]
  }
  Object.assign(target, updated)
}

// Sync in-place server changes (e.g. credential saves or 409 reloads) into the
// list so closing and reopening the same card does not pass a stale updated_at
// or stale credential metadata.
const handleServiceUpdated = (updated: MCPService) => {
  const existing = services.value.find((s) => s.id === updated.id)
  if (!existing) {
    void loadServices()
    return
  }
  if (existing.updated_at && updated.updated_at &&
    Date.parse(updated.updated_at) < Date.parse(existing.updated_at)) {
    return
  }
  applyServiceSnapshot(existing, updated)
  if (dialogVisible.value && currentService.value?.id === updated.id) {
    currentService.value = { ...updated }
  }
}

// Commit the visible state only after saving; reject duplicate toggles while pending.
const handleToggleEnabled = async (service: MCPService) => {
  if (!authStore.hasRole('admin') || service.is_builtin || !service.id || togglingIds.value.has(service.id)) return
  const enabled = !service.enabled
  togglingIds.value.add(service.id)
  try {
    const updated = await updateMCPService(service.id, { enabled })
    if (updated && typeof updated === 'object') {
      applyServiceSnapshot(service, { ...updated, enabled: updated.enabled ?? enabled })
    } else {
      service.enabled = enabled
    }
    MessagePlugin.success(enabled ? t('mcpSettings.toasts.enabled') : t('mcpSettings.toasts.disabled'))
  } catch (error) {
    MessagePlugin.error(t('mcpSettings.toasts.updateStateFailed'))
    console.error('Failed to update MCP service:', error)
  } finally {
    togglingIds.value.delete(service.id)
  }
}

// Handle delete button click
const handleDelete = (service: MCPService) => {
  if (!authStore.hasRole('admin') || service.is_builtin || !service.id || togglingIds.value.has(service.id)) return

  confirmDelete({
    body: t('mcpSettings.deleteConfirmBody', { name: service.name || t('mcpSettings.unnamed') }),
    onConfirm: async () => {
      try {
        await deleteMCPService(service.id)
        MessagePlugin.success(t('mcpSettings.toasts.deleted'))
        loadServices()
      } catch (error) {
        MessagePlugin.error(t('mcpSettings.toasts.deleteFailed'))
        console.error('Failed to delete MCP service:', error)
      }
    }
  })
}

// Get transport type label
const getTransportTypeLabel = (transportType: string) => {
  switch (transportType) {
    case 'sse':
      return 'SSE'
    case 'http-streamable':
      return 'HTTP Streamable'
    case 'stdio':
      return 'Stdio'
    default:
      return transportType
  }
}

// The assistant links here to edit a service (?service_id=) or to add one it
// filled in; the user enters any key or signs in, and saves.
const openRequestedService = () => {
  const id = typeof route.query.service_id === 'string' ? route.query.service_id : ''
  if (!id || loading.value) return
  const service = services.value.find((s) => s.id === id)
  const { service_id: _id, ...rest } = route.query
  void router.replace({ path: route.path, query: rest })
  if (service) handleEdit(service)
  else MessagePlugin.warning(t('mcpSettings.toasts.linkedServiceMissing'))
}

const openServiceDraft = (draft: AssistantMcpServiceDraft) => {
  if (!authStore.hasRole('admin')) return
  dialogSession++
  currentService.value = {
    id: '',
    name: draft.name,
    description: '',
    usage_instructions: draft.usage_instructions || '',
    enabled: true,
    transport_type: draft.transport_type,
    url: draft.url,
    auth_config: {
      auth_type: draft.auth_type || '',
      ...(draft.api_key_header ? { api_key_header: draft.api_key_header } : {}),
    },
  }
  dialogMode.value = 'add'
  dialogInitialStep.value = 0
  dialogVisible.value = true
}

watch(() => assistant.pageDraft, () => {
  const draft = assistant.takePageDraft('mcp_service')
  if (draft) openServiceDraft(draft)
}, { immediate: true })
watch(() => route.query.service_id, openRequestedService)

onMounted(async () => {
  await loadServices()
  openRequestedService()
  // The server syncs builtin tool lists in the background on first list;
  // read them back once so the cards don't stay on "Tools not synced".
  if (services.value.some(s => s.is_builtin && s.enabled && !s.catalog)) {
    setTimeout(() => { void listMCPServices().then(list => { services.value = list }).catch(() => {}) }, 3000)
  }
})
useAssistantDataChange(() => { void loadServices() }, { areas: ['mcp_service'] })

defineExpose({ openAdd: handleAdd })
</script>

<style scoped lang="less">
@import (reference) '@/components/css/provider-card.less';

@import (reference) '@/components/css/settings-section.less';

.mcp-settings {
  width: 100%;
}

.section-header {
  .settings-section-header();
}

.loading-container {
  padding: 40px 0;
  text-align: center;
}

.empty-state {
  padding: 80px 0;
  text-align: center;

  :deep(.t-empty__description) {
    font-size: var(--app-text-base);
    color: var(--td-text-color-placeholder);
    margin-bottom: 16px;
  }
}

.services-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr));
  gap: 10px;
  align-items: stretch;
}

.service-card {
  display: flex;
  flex-direction: column;
  min-width: 0;
  height: 100%;
  padding: 0;
  overflow: hidden;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  transition: border-color 0.18s ease, box-shadow 0.18s ease;

  &:hover:not(.service-card--add) {
    border-color: color-mix(in srgb, var(--td-brand-color) 40%, var(--td-component-stroke));
    box-shadow: 0 3px 12px color-mix(in srgb, var(--td-text-color-primary) 6%, transparent);
  }

  &--add {
    align-items: center;
    justify-content: center;
    gap: 6px;
    min-height: 88px;
    padding: 12px;
    border-style: dashed;
    background: transparent;
    color: var(--td-text-color-placeholder);
    cursor: pointer;
    font: inherit;
    text-align: center;
    transition: border-color 0.18s ease, background 0.18s ease;

    &:hover,
    &:focus-visible {
      color: var(--td-brand-color);
      border-color: var(--td-brand-color);
      background: color-mix(in srgb, var(--td-brand-color) 6%, transparent);

      .service-card--add__icon {
        background: color-mix(in srgb, var(--td-brand-color) 10%, transparent);
        color: var(--td-brand-color);
      }
    }

    &__icon {
      display: flex;
      align-items: center;
      justify-content: center;
      width: 32px;
      height: 32px;
      border-radius: var(--app-radius-md);
      background: var(--td-bg-color-secondarycontainer);
      color: var(--td-text-color-secondary);
      font-size: var(--app-text-2xl);
    }

    &__label {
      font-size: var(--app-text-md);
      font-weight: 500;
      line-height: 1.4;
    }
  }
}

.service-card__main {
  display: flex;
  align-items: stretch;
  padding: 12px;
  min-width: 0;
  flex: 1;
}

.service-card__badge {
  .provider-card-badge(28px, 8px);
  font-size: var(--app-text-md);

  :deep(.t-icon) {
    display: block;
    line-height: 1;
  }
}

.service-card__body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.service-card__header {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  min-height: 28px;
}

.service-card__title {
  flex: 1;
  min-width: 0;
  margin: 0;
  font-size: var(--app-text-base);
  font-weight: 600;
  line-height: 20px;
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.service-card__builtin {
  flex-shrink: 0;
  font-size: var(--app-text-sm);
  line-height: 1.35;
  color: var(--td-text-color-placeholder);
}

.service-card__type {
  flex-shrink: 0;
  font-size: var(--app-text-xs);
  line-height: 18px;
  color: var(--td-text-color-placeholder);
}

.service-card__actions {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 2px;
}

.service-card__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: none;
  color: var(--td-text-color-placeholder);
  cursor: pointer;

  :deep(.t-icon) {
    display: block;
    line-height: 1;
  }

  &:hover:not(:disabled) {
    color: var(--td-text-color-primary);
    background: var(--td-bg-color-container-hover);
  }

  &--danger:hover:not(:disabled) {
    color: var(--td-error-color);
    background: color-mix(in srgb, var(--td-error-color) 8%, transparent);
  }

  &:disabled {
    cursor: not-allowed;
    opacity: 0.4;
  }
}

.service-card__desc {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  margin: 0;
  overflow: hidden;
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
  overflow-wrap: anywhere;
}

.service-card__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-top: auto;
  padding-top: 0;
}

.service-card__empty-usage {
  display: flex;
  align-items: center;
  min-height: calc(2 * 12px * 1.5);
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
  line-height: 1.5;
}

.service-card__add-usage {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 0;
  border: 0;
  border-radius: var(--app-radius-xs);
  background: none;
  color: inherit;
  font: inherit;
  cursor: pointer;

  &:hover { color: var(--td-brand-color); }
}

.service-card__metadata {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  min-width: 0;
}

.service-card__tools {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  max-width: 100%;
  padding: 2px 6px;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-secondarycontainer);
  color: var(--td-text-color-secondary);
  font: inherit;
  font-size: var(--app-text-sm);
  line-height: 18px;
  text-align: left;

  :deep(.t-icon) { flex-shrink: 0; }

  &.is-stale {
    color: var(--td-warning-color);
    background: color-mix(in srgb, var(--td-warning-color) 10%, transparent);
  }

  &.is-missing {
    color: var(--td-text-color-placeholder);
  }
}

button.service-card__tools {
  cursor: pointer;

  &:hover {
    background: var(--td-bg-color-container-hover);
    color: var(--td-text-color-primary);
  }
}

.service-card__tools-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.service-card__status {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 4px;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: none;
  font: inherit;
  font-size: var(--app-text-sm);
  line-height: 18px;
  color: var(--td-text-color-placeholder);

  &.is-enabled { color: var(--td-success-color); }
}

button.service-card__status {
  cursor: pointer;

  &:hover:not(:disabled) { background: var(--td-bg-color-container-hover); }
  &:disabled { cursor: wait; }
}

.service-card__oauth {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  font-size: var(--app-text-sm);
  line-height: 18px;
}

.service-card__oauth-state {
  margin-right: auto;
  color: var(--td-text-color-placeholder);

  &.is-authorized { color: var(--td-success-color); }
  &.is-refreshable { color: var(--td-warning-color); }
}

.service-card__oauth-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  background: none;
  color: var(--td-text-color-secondary);
  font: inherit;
  cursor: pointer;

  &:hover:not(:disabled) { background: var(--td-bg-color-container-hover); color: var(--td-text-color-primary); }
  &:disabled { cursor: wait; opacity: 0.6; }

  &--primary {
    border-color: var(--td-brand-color);
    color: var(--td-brand-color);
  }
}

.service-card__status-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
}

.service-card button:focus-visible,
.service-card--add:focus-visible {
  outline: 2px solid var(--td-brand-color);
  outline-offset: -2px;
}
</style>
