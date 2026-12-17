<template>
  <div class="kb-workspace-store-settings">
    <div class="section-header">
      <h2>{{ $t('system.globalSettings.workspaceStore.title') }}</h2>
      <p class="section-description">{{ $t('system.globalSettings.workspaceStore.description') }}</p>
    </div>
    <div v-if="loading" class="loading-inline">
      <t-loading size="small" /><span>{{ $t('common.loading') }}</span>
    </div>
    <div v-else-if="!tenantId" class="option-hint">{{ $t('system.globalSettings.workspaceStore.noTenant') }}</div>
    <div v-else class="settings-group">
      <div class="setting-row">
        <div class="setting-info">
          <label>{{ $t('system.globalSettings.workspaceStore.statusLabel') }}</label>
          <p class="desc">{{ $t('system.globalSettings.workspaceStore.prerequisites') }}</p>
        </div>
        <div class="setting-control">
          <t-tag :theme="bound ? 'success' : 'default'" variant="light" size="small">
            {{ bound ? $t('system.globalSettings.workspaceStore.bound') : $t('system.globalSettings.workspaceStore.unbound') }}
          </t-tag>
          <p v-if="bound && config?.addr" class="option-hint">{{ config.addr }} / {{ config.database }}</p>
        </div>
      </div>

      <template v-if="canBind">
        <div class="setting-row">
          <div class="setting-info"><label>{{ $t('system.globalSettings.workspaceStore.addr') }}</label></div>
          <div class="setting-control">
            <t-input v-model="form.addr" placeholder="10.0.0.5:5432" />
          </div>
        </div>
        <div class="setting-row">
          <div class="setting-info"><label>{{ $t('system.globalSettings.workspaceStore.database') }}</label></div>
          <div class="setting-control"><t-input v-model="form.database" placeholder="weknora_chunks" /></div>
        </div>
        <div class="setting-row">
          <div class="setting-info"><label>{{ $t('system.globalSettings.workspaceStore.username') }}</label></div>
          <div class="setting-control"><t-input v-model="form.username" /></div>
        </div>
        <div class="setting-row">
          <div class="setting-info"><label>{{ $t('system.globalSettings.workspaceStore.password') }}</label></div>
          <div class="setting-control"><t-input v-model="form.password" type="password" /></div>
        </div>
        <div class="setting-row">
          <div class="setting-info"><label>{{ $t('system.globalSettings.workspaceStore.sslMode') }}</label></div>
          <div class="setting-control">
            <t-select v-model="form.ssl_mode">
              <t-option v-for="mode in sslModes" :key="mode" :value="mode" :label="mode" />
            </t-select>
          </div>
        </div>
      </template>

      <div class="actions">
        <t-button v-if="canBind" theme="primary" :loading="saving" :disabled="!canSubmit" @click="handleBind">
          {{ $t('system.globalSettings.workspaceStore.bind') }}
        </t-button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import {
  bindWorkspaceStore,
  getWorkspaceStore,
  type WorkspaceStoreConfig,
} from '@/api/system'

const { t } = useI18n()
const authStore = useAuthStore()
const tenantId = computed(() => authStore.effectiveTenantId)
const loading = ref(false)
const saving = ref(false)
const bound = ref(false)
const canBind = ref(false)
const config = ref<WorkspaceStoreConfig | null>(null)
const sslModes = ['disable', 'require', 'verify-ca', 'verify-full']
const form = ref<WorkspaceStoreConfig>({ addr: '', username: '', password: '', database: '', ssl_mode: 'disable' })
const canSubmit = computed(() => !!form.value.addr && !!form.value.username && !!form.value.database)

async function load() {
  if (!tenantId.value) return
  loading.value = true
  try {
    const res = await getWorkspaceStore(tenantId.value)
    bound.value = res.data?.bound ?? false
    canBind.value = res.data?.can_bind ?? false
    config.value = res.data?.config ?? null
  } catch (e: any) {
    MessagePlugin.error(e?.message || e?.error || t('system.globalSettings.workspaceStore.loadFailed'))
  } finally {
    loading.value = false
  }
}

async function handleBind() {
  if (!tenantId.value || !canSubmit.value) return
  saving.value = true
  try {
    await bindWorkspaceStore(tenantId.value, form.value)
    // The decision is terminal: hide the form immediately even if reload fails.
    canBind.value = false
    MessagePlugin.success(t('system.globalSettings.workspaceStore.bindSuccess'))
    form.value.password = ''
    await load()
  } catch (e: any) {
    MessagePlugin.error(e?.message || e?.error || t('system.globalSettings.workspaceStore.bindFailed'))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<style scoped lang="less">
.section-header{margin-bottom:20px}
.section-header h2{font-size:var(--app-text-3xl);margin:0 0 6px}
.section-description,.desc,.option-hint{color:var(--td-text-color-secondary)}
.setting-row{display:flex;justify-content:space-between;gap:28px;margin-bottom:16px}
.setting-info{flex:1}
.setting-control{width:45%;min-width:300px}
.option-hint{font-size:var(--app-text-sm);margin:8px 0}
.loading-inline{display:flex;gap:8px}
.actions{display:flex;justify-content:flex-end;gap:12px;margin-top:20px}
</style>
