<template>
  <section class="governance">
    <header>
      <h2>{{ platform ? t('modelGovernance.platform') : t('modelGovernance.title') }}</h2>
      <t-button theme="default" variant="outline" :loading="busy" :disabled="saving" @click="load(!report)">
        <template #icon><t-icon name="refresh" /></template>{{ t('modelGovernance.refresh') }}
      </t-button>
    </header>
    <p>{{ t('modelGovernance.explanation') }}</p>
    <div v-if="failure" role="alert" class="notice">{{ failure }}</div>
    <template v-if="report">
      <div v-if="!platform" class="tabs">
        <button v-for="item in tabs" :key="item" :class="{ active: tab === item }" :disabled="saving" @click="tab = item">
          {{ t(`modelGovernance.${item}`) }}
        </button>
      </div>
      <template v-if="platform || tab === 'overview'">
        <div v-for="c in report.circuits" :key="c.model_id" class="notice">
          {{ name(c.model_id) }} · {{ t('modelGovernance.openUntil') }} {{ stamp(c.until_ms) }}
        </div>
        <div v-for="(b, i) in report.balances" :key="i" class="balance" :class="{ warn: b.alert }">
          <span>{{ label(b.scope) }} {{ b.target }} · {{ label(b.period) }} · {{ label(b.metric) }}</span>
          <strong>{{ fmt(b.used / scale(b.metric)) }} / {{ fmt(b.limit / scale(b.metric)) }}</strong>
          <progress :value="b.used" :max="b.limit" />
          <small v-if="b.alert">{{ b.block && b.used >= b.limit ? t('modelGovernance.blocked') : t('modelGovernance.alert') }}</small>
        </div>
        <div class="filters">
          <select :disabled="saving" v-model="days" :aria-label="t('modelGovernance.days', { n: days })" @change="load(false)">
            <option v-for="n in [7, 30, 90]" :key="n" :value="n">{{ t('modelGovernance.days', { n }) }}</option>
          </select>
          <select v-if="!platform" :disabled="saving" v-model="model" :aria-label="label('model')" @change="load(false)">
            <option value="">{{ t('modelGovernance.allModels') }}</option>
            <option v-for="m in models" :key="m.id" :value="m.id">{{ m.display_name || m.name }}</option>
          </select>
        </div>
        <div class="metrics">
          <div v-for="metric in metrics" :key="metric">
            <span>{{ label(metric) }}</span>
            <strong>{{ fmt(sum(metric)) }}</strong>
          </div>
        </div>
        <div class="costs">
          <span>{{ t('modelGovernance.cost') }}</span>
          <strong v-for="[unit, amount] in costs" :key="unit">{{ money(unit, amount) }}</strong>
          <span v-if="!costs.size">—</span>
          <small>{{ t('modelGovernance.unpriced') }}</small>
        </div>
        <div v-if="peak" class="chart" :aria-label="label('total_tokens')" role="img">
          <div v-for="[date, n] in series" :key="date" :title="date + ' · ' + fmt(n)">
            <i :style="{ height: (100 * n / peak) + '%' }" />
          </div>
        </div>
        <div v-if="peak" class="axis"><span>{{ series[0]?.[0] }}</span><span>Tokens · UTC</span><span>{{ series.at(-1)?.[0] }}</span></div>
        <div class="filters">
          <h3>{{ t('modelGovernance.distribution') }}</h3>
          <select v-if="!platform" :disabled="saving" v-model="group" :aria-label="t('modelGovernance.distribution')" @change="load(false)">
            <option v-for="field in groups" :key="field" :value="field">{{ label(field) }}</option>
          </select>
        </div>
        <div class="scroll">
          <table>
            <thead><tr>
              <th>{{ label(platform ? 'tenant' : group) }}</th>
              <th v-for="col in columns" :key="col">{{ label(col) }}</th>
              <th>{{ label('cost') }}</th>
            </tr></thead>
            <tbody>
              <tr v-for="row in report.groups" :key="JSON.stringify([row.key, row.currency])">
                <td :title="row.key">{{ group === 'model' && !platform ? name(row.key) : row.key || '—' }}</td>
                <td v-for="col in columns" :key="col">{{ fmt(row[col]) }}</td>
                <td>{{ money(row.currency, row.cost_micros) }}</td>
              </tr>
            </tbody>
          </table>
          <p v-if="!report.groups?.length" class="empty">{{ label('empty') }}</p>
        </div>
        <template v-if="!platform">
          <h3>{{ t('modelGovernance.recent') }}</h3>
          <div class="scroll">
            <table>
              <thead><tr>
                <th v-for="field in ['time', 'source', 'model', 'status', 'quality', 'total_tokens', 'cost', 'latency', 'call']" :key="field">
                  {{ label(field) }}
                </th>
              </tr></thead>
              <tbody>
                <tr v-for="e in report.recent" :key="e.id">
                  <td>{{ stamp(e.started_ms) }}</td>
                  <td>{{ e.source }}<small>{{ e.purpose }}</small></td>
                  <td>{{ e.primary_id === e.model_id ? '' : name(e.primary_id) + ' → ' }}{{ e.model_name }}<small>{{ e.trigger_reason }}</small></td>
                  <td>{{ label(e.status) }}<small>{{ e.reason }}</small></td>
                  <td>{{ label(e.quality) }}</td>
                  <td>{{ e.quality === 'unknown' ? '—' : fmt(e.total_tokens) }}</td>
                  <td>{{ money(e.currency, e.cost_micros) }}</td>
                  <td>{{ e.duration_ms }} ms</td><td>{{ e.call_id }} · #{{ e.attempt }}</td>
                </tr>
              </tbody>
            </table>
            <p v-if="!report.recent?.length" class="empty">{{ label('empty') }}</p>
          </div>
        </template>
      </template>
      <ModelPolicyEditor v-else-if="policy" v-model="policy" :tab="tab" :models="models" :saving="saving"
        @save="save" @reset="load(true)" />
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { useAuthStore } from '@/stores/auth'
import { listModels, type ModelConfig } from '@/api/model'
import { readPolicy, updatePolicy, usageReport, type Policy, type UsageReport } from '@/api/model/governance'
import ModelPolicyEditor from './ModelPolicyEditor.vue'

const props = defineProps<{ platform: boolean }>()
const { t, te, locale } = useI18n()
const auth = useAuthStore()
const report = ref<UsageReport>()
const policy = ref<Policy>()
const models = ref<ModelConfig[]>([])
const days = ref(30)
const model = ref('')
const group = ref('model')
const tabs = ['overview', 'budgets', 'prices', 'routes'] as const
const tab = ref<typeof tabs[number]>('overview')
const busy = ref(false)
const saving = ref(false)
const failure = ref('')
const groups = ['model', 'kind', 'source', 'purpose', 'agent', 'kb', 'automation', 'task', 'data_source',
  'document', 'session', 'principal', 'api_key', 'channel', 'provider', 'reason']
const metrics = ['total_tokens', 'calls', 'fallbacks', 'blocked'] as const
const columns = ['calls', 'input_tokens', 'output_tokens', 'cache_read', 'cache_write', 'audio_ms',
  'failed', 'pending', 'estimated', 'unknown'] as const
const fmt = (n: number) => n.toLocaleString(locale.value, { maximumFractionDigits: 6 })
const stamp = (ms: number) => new Date(ms).toLocaleString(locale.value)
const money = (unit: string, n: number) => unit ? unit + ' ' + fmt(n / 1e6) : '—'
const scale = (unit: string) => ['USD', 'CNY'].includes(unit) ? 1e6 : 1
const label = (key: string) => te('modelGovernance.' + key) ? t('modelGovernance.' + key) : key
function name(id: string) {
  const m = models.value.find(item => item.id === id)
  return m?.display_name || m?.name || id || '—'
}
const sum = (field: typeof metrics[number]) =>
  (report.value?.daily || []).reduce((total, row) => total + row[field], 0)
const costs = computed(() => {
  const map = new Map<string, number>()
  for (const row of report.value?.daily || []) {
    if (row.currency) map.set(row.currency, (map.get(row.currency) || 0) + row.cost_micros)
  }
  return map
})
const series = computed(() => {
  const map = new Map<string, number>()
  const now = Date.now()
  for (let i = days.value - 1; i >= 0; i--) map.set(new Date(now - i * 86400000).toISOString().slice(0, 10), 0)
  for (const row of report.value?.daily || []) map.set(row.key, (map.get(row.key) || 0) + row.total_tokens)
  return [...map]
})
const peak = computed(() => Math.max(0, ...series.value.map(([, n]) => n)))
let epoch = 0
function clear() {
  report.value = undefined
  models.value = []
  policy.value = undefined
}
async function load(all: boolean) {
  if (saving.value) return
  const token = ++epoch
  const tenant = auth.effectiveTenantId
  busy.value = true
  failure.value = ''
  try {
    const [activity, settings, list] = await Promise.all([
      usageReport(props.platform, days.value, group.value, model.value),
      all && !props.platform ? readPolicy() : undefined,
      all && !props.platform ? listModels() : undefined,
    ])
    if (token !== epoch) return
    if (activity.tenant_id !== (props.platform ? 0 : tenant) || (settings && settings.tenant_id !== tenant)) {
      throw new Error(t('modelGovernance.reload'))
    }
    if (settings) policy.value = settings
    if (list) models.value = list
    report.value = activity
  } catch {
    if (token !== epoch) return
    clear()
    failure.value = t('modelGovernance.reload')
  } finally {
    if (token === epoch) busy.value = false
  }
}
async function save() {
  if (!policy.value || saving.value || busy.value) return
  const token = ++epoch
  saving.value = true
  try {
    const saved = await updatePolicy(policy.value)
    if (token !== epoch) return
    policy.value = saved
    MessagePlugin.success(t('modelGovernance.saved'))
    saving.value = false
    await load(false)
  } catch (error) {
    if (token !== epoch) return
    const status = (error as { $httpStatus?: number })?.$httpStatus
    if (![400, 409].includes(status ?? 0)) clear()
    failure.value = t(status === 400 ? 'modelGovernance.invalid' : 'modelGovernance.reload')
  } finally {
    if (token === epoch) saving.value = false
  }
}

watch(() => [props.platform, auth.currentUserId, auth.effectiveTenantId, auth.currentTenantRole, auth.isSystemAdmin] as const,
  () => {
    ++epoch
    clear()
    saving.value = busy.value = false
    model.value = failure.value = ''
    tab.value = 'overview'
    group.value = 'model'
    if (auth.currentUserId && (props.platform ? auth.isSystemAdmin : auth.hasRole('admin'))) void load(true)
  }, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => { ++epoch })
</script>

<style scoped lang="less">
.governance {
  color: var(--td-text-color-primary);
  font-size: var(--app-text-base);
  font-variant-numeric: tabular-nums;
  min-width: 0;
  header, .filters, .axis, .tabs, .costs { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; }
  header, .axis { justify-content: space-between; }
  h2, h3 { font-weight: 600; margin: 0; }
  h2 { font-size: var(--app-text-2xl); }
  h3 { font-size: var(--app-text-lg); margin: 24px 0 12px; }
  p, small, .axis, .metrics span { color: var(--td-text-color-secondary); line-height: 1.6; }
  small { display: block; }
  .tabs { border-bottom: 1px solid var(--td-component-stroke); margin-bottom: 18px; }
  .tabs button {
    padding: 10px 2px; border: 0; background: transparent; cursor: pointer; color: var(--td-text-color-secondary);
    border-bottom: 2px solid transparent;
    &.active { color: var(--td-brand-color); border-color: currentColor; font-weight: 600; }
  }
  .filters { margin: 18px 0 12px; justify-content: space-between; h3 { margin: 0; } }
  select { background: var(--td-bg-color-container); border: 1px solid var(--td-component-stroke);
    color: inherit; padding: 7px 10px; border-radius: var(--app-radius-sm); max-width: 100%; }
  .metrics { display: grid; grid-template-columns: repeat(auto-fit, minmax(120px, 1fr)); gap: 10px; }
  .metrics div { background: var(--td-bg-color-secondarycontainer); padding: 12px; border-radius: var(--app-radius-md); }
  .metrics strong { display: block; font-size: var(--app-text-3xl); margin-top: 6px; overflow-wrap: anywhere; }
  .chart { display: flex; height: 108px; align-items: end; gap: 3px; border-bottom: 1px solid var(--td-component-stroke); }
  .chart div { display: flex; flex: 1; align-items: end; height: 100%; }
  .chart i { width: 100%; border-radius: var(--app-radius-xs) var(--app-radius-xs) 0 0; background: var(--td-brand-color); }
  .chart div:hover i { opacity: 0.7; }
  .axis { font-size: var(--app-text-xs); margin-top: 6px; }
  .costs { margin: 16px 0; }
  .balance, .notice { padding: 10px 12px; border: 1px solid var(--td-component-stroke); border-radius: var(--app-radius-sm); margin: 8px 0; }
  .balance { display: grid; grid-template-columns: 1fr auto; gap: 6px; overflow-wrap: anywhere; }
  progress { width: 100%; height: 8px; grid-column: 1 / -1; accent-color: var(--td-brand-color); }
  .notice, .warn { background: var(--td-warning-color-light); }
  .warn progress { accent-color: var(--td-warning-color); }
  .scroll { overflow: auto; max-height: 400px; border: 1px solid var(--td-component-stroke); border-radius: var(--app-radius-md); }
  table { width: 100%; border-spacing: 0; font-size: var(--app-text-md); white-space: nowrap; }
  th, td { text-align: right; padding: 10px 12px; border-bottom: 1px solid var(--td-component-stroke); }
  th { position: sticky; top: 0; background: var(--td-bg-color-secondarycontainer); font-weight: 500; }
  td:first-child, th:first-child { text-align: left; }
  td { max-width: 300px; text-overflow: ellipsis; overflow: hidden; }
  .empty { text-align: center; padding: 18px; }
}
</style>
