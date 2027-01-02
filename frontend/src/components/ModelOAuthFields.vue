<template>
  <div class="oauth-fields">
    <div v-if="state.connected" class="account">
      <strong v-if="state.email">{{ state.email }}</strong>
      <t-tag v-if="state.model_id" variant="light" theme="success" size="small">{{ label('enabled') }}</t-tag>
      <a v-if="state.usage_url" :href="state.usage_url" target="_blank" rel="noopener noreferrer">{{ label('usage') }} ↗</a>
    </div>
    <p>{{ label('description') }}</p>
    <div v-if="state.allowed">
      <label for="oauth-model">{{ t('model.modelName') }}</label>
      <div class="actions">
        <t-select id="oauth-model" v-model="selection" :disabled="busy" :placeholder="label('select')"
          :aria-label="label('select')" :options="options" @change="clearTest" />
        <t-button type="button" variant="text" :disabled="busy" :loading="pending === 'models'" @click="act('models')">
          <template #icon><t-icon name="refresh" /></template>{{ label('refresh') }}
        </t-button>
      </div>
    </div>
    <div v-if="state.connected || state.registered" class="actions">
      <t-button v-if="state.model_id" type="button" variant="outline" theme="default"
        :disabled="busy" @click="act('pause')">{{ label('pause') }}</t-button>
      <t-button v-if="!state.connected" type="button" theme="default" variant="outline"
        :disabled="busy" @click="act('connect', true)">{{ label('other') }}</t-button>
      <t-popconfirm v-if="state.connected" :content="label('confirm')" @confirm="act('logout')">
        <t-button type="button" theme="danger" variant="text" :disabled="busy">{{ label('logout') }}</t-button>
      </t-popconfirm>
    </div>
    <t-alert v-if="notice" :theme="noticeTheme" :message="label(notice)" role="status" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, onBeforeUnmount, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { manageOAuth, oauthChanged, pendingProvider, oauthResult, type OAuthAction, type OAuthProvider } from '@/api/modelOAuth'

const props = defineProps<{ state: OAuthProvider }>()
const emit = defineEmits<{ change: [state: OAuthProvider] }>()
const { t, te } = useI18n()
const pending = ref('')
const selection = ref('')
const tested = ref('')
const notice = ref('')
const busy = computed(() => !!pending.value)
const noticeTheme = computed(() => notice.value === 'tested' ? 'success'
  : ['connected', 'paused', 'signedout'].includes(notice.value) ? 'info' : 'warning')
const options = computed(() => (props.state.models || []).map(m => ({ value: m.slug, label: m.display_name })))
const label = (key: string) => {
  const path = 'modelSettings.plan.' + key
  return te(path) ? t(path, { provider: props.state.name }) : t('modelSettings.plan.failed')
}

function selectModel(data: OAuthProvider) {
  const models = data.models || []
  selection.value = models.find(m => m.slug === data.selected)?.slug || models[0]?.slug || ''
}

function clearTest() {
  tested.value = ''
  notice.value = ''
}

let disposed = false
onBeforeUnmount(() => { disposed = true })

async function act(action: OAuthAction, newAccount = false) {
  if (busy.value) return
  const provider = props.state
  const model = selection.value
  if (action === 'save' && (!model || tested.value !== model)) return
  clearTest()
  pending.value = action
  try {
    const data = await manageOAuth(provider.id, action, { model, new_account: newAccount })
    if (disposed) return
    if (data.redirect) {
      const url = new URL(data.redirect)
      if (action !== 'connect' || url.protocol !== 'https:' || url.origin !== provider.authorization_origin ||
        url.username || url.password) throw new Error('Unexpected authorization origin')
      sessionStorage.setItem(pendingProvider, provider.id)
      window.location.assign(url)
      return
    }
    if (action === 'test' && data.result === 'tested') tested.value = model
    if (action !== 'test' && action !== 'save') selectModel(data)
    notice.value = data.result || ''
    emit('change', data)
    if (action !== 'test') window.dispatchEvent(new Event(oauthChanged))
  } catch {
    if (!disposed) notice.value = 'network'
  } finally {
    pending.value = ''
  }
}

onMounted(() => {
  selectModel(props.state)
  const result = sessionStorage.getItem(oauthResult)
  sessionStorage.removeItem(oauthResult)
  notice.value = result || (props.state.result === 'storage' ? 'storage' : '')
  if (props.state.allowed && !options.value.length && !result) void act('models')
})

defineExpose({
  busy,
  canTest: computed(() => !busy.value && !!selection.value && props.state.allowed),
  disabled: computed(() => busy.value || props.state.result === 'storage' ||
    (props.state.allowed && (!selection.value || selection.value !== tested.value))),
  test: () => act('test'),
  submit: () => act(props.state.allowed ? 'save' : 'connect'),
})
</script>

<style scoped>
.oauth-fields { display: grid; gap: 16px; color: var(--td-text-color-primary); }
.account, .actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
strong { font-size: var(--app-text-base); overflow-wrap: anywhere; }
label { display: block; margin-bottom: 8px; font-size: var(--app-text-base); font-weight: 500; }
p { margin: 0; font-size: var(--app-text-md); line-height: 1.65; color: var(--td-text-color-secondary); }
a { margin-left: auto; color: var(--td-brand-color); font-size: var(--app-text-md); }
.actions :deep(.t-select__wrap) { flex: 1; min-width: 180px; }
</style>
