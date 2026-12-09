<template>
  <div class="settings-group" style="padding: 16px; margin-bottom: 16px">
    <h3>{{ t('app') }}</h3>
    <label>{{ t('dualIdentity') }} <t-switch v-model="v2" :disabled="!v2Available || savedV2" /></label>
    <template v-if="v2">
      <p><label>{{ t('applicationMode') }} <t-switch v-model="capabilities.application_enabled" /></label></p>
      <p><label>{{ t('personalMode') }} <t-switch v-model="capabilities.personal_enabled" /></label></p>
    </template>
    <t-select v-else v-model="config.auth_mode" :options="[{ label: t('applicationMode'), value: 'application_grant' }, { label: t('personalMode'), value: 'user_oauth' }]" style="margin-bottom: 12px" />
    <p v-if="config.auth_mode === 'application_grant'">{{ t('applicationRestricted') }}</p>
    <div style="margin-bottom: 12px">
      <label style="display: block; margin-bottom: 4px">{{ t('displayName') }}</label>
      <t-input v-model="config.display_name" :placeholder="t('displayNamePlaceholder')" />
    </div>
    <t-input v-model="config.app_id" :placeholder="t('appID')" style="margin-bottom: 12px" />
    <t-input v-model="config.client_secret" type="password" autocomplete="new-password" :placeholder="t('secret')" style="margin-bottom: 12px" />
    <t-input v-if="showCallbackInput" v-model="config.redirect_uri" :placeholder="t('callback')" style="margin-bottom: 12px" />
    <div style="display: flex; flex-direction: column; gap: 8px">
      <label>{{ t('enabled') }} <t-switch v-model="config.enabled" /></label>
      <div>
        <label>{{ t('datasourceEnabled') }} <t-switch v-model="config.datasource_enabled" /></label>
        <p style="margin: 4px 0 0; font-size: var(--app-text-xs); color: var(--td-text-color-secondary)">{{ t('datasourceHint') }}</p>
      </div>
    </div>
    <div style="margin-top: 12px"><t-button :loading="busy" @click="save">{{ t('save') }}</t-button> <t-button :disabled="busy" variant="outline" @click="test">{{ t('test') }}</t-button></div>
    <p v-if="message" role="status">{{ message }}</p>
    <div v-if="testResult" role="region" :aria-label="t('testResultTitle')" style="margin-top: 8px; padding: 10px 12px; border: 1px solid var(--td-component-stroke); border-radius: var(--app-radius-sm); font-size: var(--app-text-xs); line-height: 1.6">
      <div><strong>{{ testResult.credentials_valid ? t('testCredValid') : t('testCredInvalid') }}</strong></div>
      <div>{{ t('testApiScopesUnverified') }}</div>
      <div>{{ t('testResourceAccessUnverified', { name: testResult.display_name || effectiveDisplayName }) }}</div>
    </div>
  </div>
</template>
<script setup lang="ts">
import { computed, reactive, ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { feishuMessages } from '@/i18n/feishuPersonal'
import { getFeishuApp, saveFeishuApp, testFeishuApp, type FeishuAppTestResult } from '@/api/feishuPersonal'

const DEFAULT_DISPLAY_NAME = '文档小助手（CSBU知识库）'
const { t } = useI18n({ useScope: 'local', messages: feishuMessages })
const config = reactive({
  auth_mode: 'application_grant' as 'user_oauth' | 'application_grant',
  app_id: '',
  client_secret: '',
  redirect_uri: '',
  enabled: false,
  datasource_enabled: false,
  display_name: DEFAULT_DISPLAY_NAME,
})
const busy = ref(false), message = ref('')
const testResult = ref<FeishuAppTestResult | null>(null)
const v2 = ref(false), savedV2 = ref(false), v2Available = ref(false)
const capabilities = reactive({ application_enabled: false, personal_enabled: false })
const effectiveDisplayName = computed(() => config.display_name.trim() || DEFAULT_DISPLAY_NAME)
const showCallbackInput = computed(() =>
  v2.value ? capabilities.personal_enabled : (config.auth_mode === 'user_oauth' && (config.enabled || !!config.redirect_uri)),
)
onMounted(async () => {
  try {
    const saved = await getFeishuApp()
    v2Available.value = !!saved.v2_available
    if (saved.configured) {
      Object.assign(config, {
        ...saved,
        display_name: saved.display_name || DEFAULT_DISPLAY_NAME,
        datasource_enabled: !!saved.datasource_enabled,
        redirect_uri: saved.redirect_uri || '',
      })
      if (saved.capabilities) {
        v2.value = true
        savedV2.value = true
        Object.assign(capabilities, saved.capabilities)
      }
    }
  } catch {
    message.value = t('failed')
  }
})
async function save() {
  busy.value = true
  testResult.value = null
  try {
    const { capabilities: _old, ...base } = config as typeof config & { capabilities?: unknown }
    const needsCallback = v2.value
      ? capabilities.personal_enabled
      : (config.auth_mode === 'user_oauth' && config.enabled)
    const redirectUri = needsCallback
      ? (config.redirect_uri || `${location.origin}/feishu/callback`)
      : (v2.value ? config.redirect_uri : (config.auth_mode === 'application_grant' ? '' : config.redirect_uri))
    await saveFeishuApp({
      ...base,
      display_name: effectiveDisplayName.value,
      ...(v2.value ? { capabilities: { ...capabilities } } : {}),
      redirect_uri: redirectUri,
    })
    savedV2.value = v2.value
    config.client_secret = ''
    message.value = t('saved')
  } catch {
    message.value = t('failed')
  } finally {
    busy.value = false
  }
}
async function test() {
  busy.value = true
  testResult.value = null
  try {
    const res = await testFeishuApp()
    testResult.value = res ?? {
      valid: true,
      credentials_valid: true,
      api_permissions_verified: false,
      resource_access_verified: false,
      display_name: effectiveDisplayName.value,
      datasource_enabled: config.datasource_enabled,
    }
    message.value = t('tested')
  } catch {
    message.value = t('failed')
  } finally {
    busy.value = false
  }
}
</script>
