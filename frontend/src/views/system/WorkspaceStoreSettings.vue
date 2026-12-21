<template>
  <div class="di-root">
    <div class="di-page-head">
      <h2>{{ $t('settings.dataIsolation.title') }}</h2>
      <p>{{ $t('settings.dataIsolation.pageDescription') }}</p>
    </div>
    <div v-if="loading" class="di-loading">
      <t-loading size="small" /><span>{{ $t('common.loading') }}</span>
    </div>
    <div v-else-if="!tenantId" class="di-muted">{{ $t('system.globalSettings.workspaceStore.noTenant') }}</div>
    <template v-else>
      <div class="di-hero" :class="{ 'di-hero-on': bound }">
        <div class="di-tile">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true">
            <path d="M12 2.5 20 6v6c0 5-3.4 8.4-8 9.5-4.6-1.1-8-4.5-8-9.5V6z" />
            <path d="m9 12 2 2 4-4" />
          </svg>
        </div>
        <div class="di-hero-main">
          <div class="di-hero-line">
            <h3>{{ $t('settings.dataIsolation.heroTitle') }}</h3>
            <t-tag class="di-tag" :class="bound ? 'di-tag-green' : 'di-tag-gray'" variant="light" size="small">
              {{ bound ? $t('system.globalSettings.workspaceStore.bound') : $t('system.globalSettings.workspaceStore.unbound') }}
            </t-tag>
          </div>
          <p>{{ $t('settings.dataIsolation.heroDescription') }}</p>
        </div>
        <t-button v-if="canBind && !enabling && !bound" class="di-btn di-btn-primary" @click="startEnable">
          {{ $t('settings.dataIsolation.enable') }}
        </t-button>
      </div>

      <!-- Off: show where the data would go once isolation is enabled. -->
      <div v-if="canBind && !enabling && !bound" class="di-card di-flow-card">
        <div class="di-card-head"><h3>{{ $t('settings.dataIsolation.flowTitle') }}</h3></div>
        <div class="di-flow">
          <div class="di-node">
            <div class="di-t">{{ $t('settings.dataIsolation.flowPrimaryTitle') }}</div>
            <div class="di-d">{{ $t('settings.dataIsolation.flowPrimaryDesc') }}</div>
          </div>
          <span class="di-arrow" aria-hidden="true">→</span>
          <div class="di-node di-node-strong">
            <div class="di-t">{{ $t('settings.dataIsolation.flowDedicatedTitle') }}</div>
            <div class="di-d">{{ $t('settings.dataIsolation.flowDedicatedDesc') }}</div>
          </div>
        </div>
      </div>

      <!-- Enabling is an explicit step: the connection form only appears after it. -->
      <template v-if="canBind && enabling">
        <div class="di-notice">
          <div class="di-notice-body">
            <h3>{{ $t('settings.dataIsolation.noticeTitle') }}</h3>
            <ul>
              <li v-for="key in noticeKeys" :key="key">{{ $t(key) }}</li>
            </ul>
            <p class="di-notice-warn">{{ $t('settings.dataIsolation.noticeWarning') }}</p>
          </div>
        </div>
        <div class="di-card di-config">
          <h3 class="di-bar-title">{{ $t('settings.dataIsolation.configTitle') }}</h3>
          <p class="di-config-desc">{{ $t('settings.dataIsolation.configDescription') }}</p>
          <div class="di-form">
            <div class="di-field">
              <label>{{ $t('system.globalSettings.workspaceStore.addr') }}</label>
              <t-input v-model="form.addr" placeholder="10.0.0.5:5432" />
            </div>
            <div class="di-field">
              <label>{{ $t('system.globalSettings.workspaceStore.database') }}</label>
              <t-input v-model="form.database" placeholder="weknora_chunks" />
            </div>
            <div class="di-field">
              <label>{{ $t('system.globalSettings.workspaceStore.username') }}</label>
              <t-input v-model="form.username" />
            </div>
            <div class="di-field">
              <label>{{ $t('system.globalSettings.workspaceStore.password') }}</label>
              <t-input v-model="form.password" type="password" />
            </div>
            <div class="di-field di-field-full">
              <label>{{ $t('system.globalSettings.workspaceStore.sslMode') }}</label>
              <t-select v-model="form.ssl_mode">
                <t-option v-for="mode in sslModes" :key="mode" :value="mode" :label="mode" />
              </t-select>
            </div>
          </div>
          <div class="di-irreversible">
            <span aria-hidden="true">ⓘ</span>
            <span>{{ $t('settings.dataIsolation.irreversible') }}</span>
          </div>
          <div class="di-btn-row">
            <t-button class="di-btn di-btn-ghost" :disabled="saving" @click="cancelEnable">
              {{ $t('settings.dataIsolation.cancel') }}
            </t-button>
            <t-button class="di-btn di-btn-primary" :loading="saving" :disabled="!canSubmit" @click="handleBind">
              {{ $t('settings.dataIsolation.confirm') }}
            </t-button>
          </div>
        </div>
      </template>

      <!-- Terminal decision: show what the workspace is bound to, never a form. -->
      <template v-if="bound">
        <div class="di-card">
          <div class="di-card-head">
            <h3>{{ $t('settings.dataIsolation.connectionTitle') }}</h3>
            <span class="di-muted">{{ $t('settings.dataIsolation.connectionHint') }}</span>
          </div>
          <div class="di-detail-grid">
            <div v-for="row in configRows" :key="row.label" class="di-item">
              <div class="di-k">{{ row.label }}</div>
              <div class="di-v di-mono">{{ row.value }}</div>
            </div>
          </div>
        </div>
        <div class="di-flow">
          <div class="di-node">
            <div class="di-t">{{ $t('settings.dataIsolation.flowPrimaryTitle') }}</div>
            <div class="di-d">{{ $t('settings.dataIsolation.flowPrimaryDesc') }}</div>
          </div>
          <span class="di-arrow" aria-hidden="true">→</span>
          <div class="di-node di-node-strong">
            <div class="di-t">{{ dedicatedNodeTitle }}</div>
            <div class="di-d">{{ $t('settings.dataIsolation.flowDedicatedDesc') }}</div>
          </div>
        </div>
      </template>

      <p v-if="!bound && !canBind" class="di-muted">{{ $t('settings.dataIsolation.closedHint') }}</p>
    </template>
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
const enabling = ref(false)
const bound = ref(false)
const canBind = ref(false)
const config = ref<WorkspaceStoreConfig | null>(null)
const sslModes = ['disable', 'require', 'verify-ca', 'verify-full']
const noticeKeys = [
  'settings.dataIsolation.notice1',
  'settings.dataIsolation.notice2',
  'settings.dataIsolation.notice3',
]
const emptyForm = (): WorkspaceStoreConfig => ({ addr: '', username: '', password: '', database: '', ssl_mode: 'disable' })
const form = ref<WorkspaceStoreConfig>(emptyForm())
const canSubmit = computed(() => !!form.value.addr && !!form.value.username && !!form.value.database)
const dedicatedNodeTitle = computed(() => {
  const base = t('settings.dataIsolation.flowDedicatedTitle')
  return config.value?.database ? `${base} · ${config.value.database}` : base
})

const configRows = computed(() => {
  const current = config.value
  if (!current) return []
  return [
    { label: t('system.globalSettings.workspaceStore.addr'), value: current.addr || '' },
    { label: t('system.globalSettings.workspaceStore.database'), value: current.database || '' },
    { label: t('system.globalSettings.workspaceStore.username'), value: current.username || '' },
    { label: t('system.globalSettings.workspaceStore.sslMode'), value: current.ssl_mode || '' },
  ].filter((row) => row.value !== '')
})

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

function startEnable() {
  form.value = emptyForm()
  enabling.value = true
}

function cancelEnable() {
  form.value = emptyForm()
  enabling.value = false
}

async function handleBind() {
  if (!tenantId.value || !canSubmit.value) return
  saving.value = true
  try {
    await bindWorkspaceStore(tenantId.value, form.value)
    // The decision is terminal: hide the form immediately even if reload fails.
    canBind.value = false
    enabling.value = false
    form.value = emptyForm()
    MessagePlugin.success(t('system.globalSettings.workspaceStore.bindSuccess'))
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
.di-root{color:var(--td-text-color-primary)}
.di-page-head h2{font-size:var(--app-text-3xl);font-weight:700;margin:0 0 8px}
.di-page-head p{margin:0 0 26px;font-size:14px;line-height:1.6;color:var(--td-text-color-secondary)}
.di-muted{color:var(--td-text-color-placeholder);font-size:13px}
.di-card{border:1px solid #e7e7e7;border-radius:10px;background:#fff}
.di-tile{width:44px;height:44px;flex:none;border-radius:9px;background:#f4f6f5;display:grid;place-items:center;color:#5b6b64}
.di-tile svg{width:22px;height:22px}
.di-tag{border:0;font-size:12px;font-weight:500}
.di-tag-green{background:#e8f8ef;color:var(--td-success-color)}
.di-tag-gray{background:#f2f3f3;color:var(--td-text-color-secondary)}
.di-btn{height:36px;padding:0 18px;border-radius:7px;font-size:14px;font-weight:500}
.di-btn-primary{background:var(--td-brand-color);border-color:var(--td-brand-color);color:#fff}
.di-btn-primary:disabled{background:#e9ecea;border-color:#e9ecea;color:#a0a7a3}
.di-btn-ghost{background:#fff;border-color:#e7e7e7;color:var(--td-text-color-primary)}
.di-btn-row{display:flex;justify-content:flex-end;gap:10px;margin-top:22px}

.di-hero{display:flex;align-items:center;gap:18px;padding:22px;border:1px solid #e7e7e7;border-radius:10px;background:#fff}
.di-hero-on{border-color:#cdeedb;background:linear-gradient(90deg,#f5fcf8 0%,#fff 62%)}
.di-hero .di-tile{width:52px;height:52px;border-radius:11px}
.di-hero .di-tile svg{width:26px;height:26px}
.di-hero-on .di-tile{background:#e3f7ec;color:var(--td-success-color)}
.di-hero-main{flex:1;min-width:0}
.di-hero-line{display:flex;align-items:center;gap:10px;margin-bottom:6px}
.di-hero-line h3{font-size:16px;font-weight:600;margin:0}
.di-hero-main p{margin:0;font-size:13px;line-height:1.6;color:var(--td-text-color-secondary)}

.di-notice{display:flex;gap:14px;background:#f6faf7;border:1px solid #e3f0e7;border-radius:9px;padding:16px 18px;margin:18px 0 24px}
.di-notice::before{content:"";width:3px;flex:none;border-radius:2px;background:var(--td-brand-color)}
.di-notice-body{min-width:0}
.di-notice-body h3{font-size:14px;font-weight:600;margin:0 0 8px}
.di-notice-body ul{margin:0;padding-left:18px;color:var(--td-text-color-secondary);font-size:13px;line-height:1.9}
.di-notice-warn{margin:10px 0 0;color:#a06b16;font-size:12px}

.di-config{padding:22px}
.di-bar-title{display:flex;align-items:center;gap:9px;font-size:15px;font-weight:600;margin:0 0 4px}
.di-bar-title::before{content:"";width:3px;height:15px;border-radius:2px;background:var(--td-brand-color)}
.di-config-desc{font-size:13px;color:var(--td-text-color-secondary);margin:0 0 20px}
.di-form{display:grid;grid-template-columns:1fr 1fr;gap:18px 22px}
.di-field{min-width:0}
.di-field-full{grid-column:1/-1}
.di-field label{display:block;font-size:13px;font-weight:500;margin-bottom:8px}
.di-field > *{width:100%}
.di-irreversible{display:flex;gap:8px;align-items:center;background:#fdf8ec;border:1px solid #f0d9a4;border-radius:7px;padding:11px 14px;margin-top:20px;font-size:12px;color:#96661a}

.di-card-head{display:flex;align-items:baseline;justify-content:space-between;padding:20px 22px 10px}
.di-card-head h3{font-size:15px;font-weight:600;margin:0}
.di-detail-grid{display:grid;grid-template-columns:1fr 1fr;gap:0 28px;padding:6px 22px 20px}
.di-item{padding:14px 0;border-bottom:1px solid #eef0ef}
.di-item:nth-last-child(-n+2){border-bottom:0}
.di-k{font-size:12px;color:var(--td-text-color-placeholder);margin-bottom:6px}
.di-v{font-size:14px;font-weight:500;word-break:break-all}
.di-mono{font-family:"SFMono-Regular",Consolas,monospace;font-size:13px}

.di-flow-card{margin-top:18px;padding-bottom:20px}
.di-flow{display:flex;align-items:center;gap:16px;margin-top:18px}
.di-flow-card .di-flow{padding:0 22px;margin-top:4px}
.di-node{flex:1;border:1px solid #e7e7e7;border-radius:9px;padding:14px 16px;background:#fff}
.di-node-strong{border-color:#cdeedb;background:#f7fcf9}
.di-t{font-size:13px;font-weight:600;margin-bottom:4px;word-break:break-all}
.di-d{font-size:12px;color:var(--td-text-color-secondary);line-height:1.5}
.di-arrow{color:var(--td-brand-color);font-size:20px;flex:none}
.di-loading{display:flex;gap:8px;align-items:center}

@media (max-width:720px){
  .di-form,.di-detail-grid{grid-template-columns:1fr}
  .di-item:nth-last-child(2){border-bottom:1px solid #eef0ef}
  .di-flow{flex-direction:column;align-items:stretch}
  .di-arrow{transform:rotate(90deg);text-align:center}
}
</style>
