<template>
  <form @submit.prevent="emit('save')">
    <fieldset :disabled="saving">
      <template v-if="tab === 'budgets'">
        <p>{{ t('modelGovernance.budgetHelp') }}</p>
        <div v-for="(rule, i) in policy.budgets" :key="i" class="rule">
          <label>{{ label('scope') }}
            <select v-model="rule.scope" @change="rule.target = ''">
              <option v-for="scope in scopes" :key="scope" :value="scope">{{ label(scope) }}</option>
            </select>
          </label>
          <label v-if="rule.scope !== 'tenant'" class="wide">{{ label(rule.scope) }} ID
            <select v-if="rule.scope === 'model'" v-model="rule.target" required>
              <option v-for="m in models" :key="m.id" :value="m.id">{{ m.display_name || m.name }}</option>
            </select>
            <input v-else v-model.trim="rule.target" required :list="rule.scope === 'source' ? 'activity-sources' : undefined">
          </label>
          <label>{{ label('period') }}
            <select v-model="rule.period">
              <option value="day">{{ label('day') }}</option>
              <option value="month">{{ label('month') }}</option>
            </select>
          </label>
          <label>{{ label('metric') }}
            <select v-model="rule.metric" @change="rule.limit = scale(rule.metric)">
              <option v-for="metric in ['calls', 'tokens', 'USD', 'CNY']" :key="metric" :value="metric">{{ label(metric) }}</option>
            </select>
          </label>
          <label>{{ label('limit') }}
            <input type="number" required :min="1 / scale(rule.metric)" :step="1 / scale(rule.metric)"
              :value="rule.limit / scale(rule.metric)" @input="updateLimit(rule, $event)">
          </label>
          <label>{{ label('alert') }} %
            <input v-model.number="rule.warn_percent" type="number" required min="1" max="100">
          </label>
          <label class="check">
            <input v-model="rule.block" type="checkbox">{{ label('stop') }}
          </label>
          <button class="remove" type="button" @click="policy.budgets.splice(i, 1)">{{ label('remove') }}</button>
        </div>
        <datalist id="activity-sources">
          <option v-for="source in sources" :key="source" :value="source" />
        </datalist>
        <t-button theme="default" variant="outline" @click="addBudget">{{ label('add') }}</t-button>
      </template>
      <template v-else-if="tab === 'routes'">
        <p>{{ t('modelGovernance.routeHelp') }}</p>
        <div v-for="(route, i) in policy.routes" :key="i" class="rule">
          <label class="wide">{{ label('primary') }}
            <select v-model="route.primary" required>
              <option v-for="m in chats" :key="m.id" :value="m.id">{{ m.display_name || m.name }}</option>
            </select>
          </label>
          <label v-for="(_, j) in route.backups" :key="j" class="wide">{{ label('backup') }} {{ j + 1 }}
            <select v-model="route.backups[j]" required>
              <option v-for="m in chats" :key="m.id" :value="m.id"
                :disabled="m.id === route.primary || (m.id !== route.backups[j] && route.backups.includes(m.id ?? ''))">
                {{ m.display_name || m.name }}
              </option>
            </select>
          </label>
          <div class="wide line">
            <t-button theme="default" variant="outline" size="small" :disabled="route.backups.length >= 5"
              @click="route.backups.push('')">+ {{ label('backup') }}</t-button>
            <t-button theme="default" variant="text" size="small" :disabled="route.backups.length <= 1"
              @click="route.backups.pop()">− {{ label('backup') }}</t-button>
          </div>
          <label>{{ label('threshold') }}<input v-model.number="route.threshold" required type="number" min="1" max="100"></label>
          <label>{{ label('cooldown') }}<input v-model.number="route.cooldown" required type="number" min="1" max="86400"></label>
          <label>{{ label('timeout') }}<input v-model.number="route.timeout" required type="number" min="1" max="600"></label>
          <button class="remove" type="button" @click="policy.routes.splice(i, 1)">{{ label('remove') }}</button>
        </div>
        <p v-if="chats.length < 2">{{ t('modelGovernance.needModels') }}</p>
        <t-button theme="default" variant="outline" :disabled="chats.length < 2" @click="addRoute">{{ label('add') }}</t-button>
      </template>
      <template v-else>
        <p>{{ t('modelGovernance.priceHelp') }}</p>
        <div v-for="(price, id) in policy.prices" :key="id" class="rule">
          <strong class="wide">{{ models.find(m => m.id === id)?.name || id }}</strong>
          <label>{{ label('currency') }}
            <select v-model="price.currency"><option>USD</option><option>CNY</option></select>
          </label>
          <label v-for="key in priceFields" :key="key">
            {{ label(key) }}
            <input v-model.number="price[key]" type="number" required step="0.000001" min="0" max="1000000">
          </label>
          <button type="button" class="remove" @click="delete policy.prices[id]">{{ label('remove') }}</button>
        </div>
        <div class="line">
          <select v-model="priceModel" :aria-label="label('model')">
            <option value="">{{ label('model') }}</option>
            <option v-for="m in models" :key="m.id" :value="m.id" :disabled="!!m.id && !!policy.prices[m.id]">
              {{ m.display_name || m.name }}
            </option>
          </select>
          <t-button theme="default" variant="outline" :disabled="!priceModel" @click="addPrice">{{ label('add') }}</t-button>
        </div>
      </template>
      <footer class="line">
        <t-button theme="default" variant="text" @click="emit('reset')">{{ label('reset') }}</t-button>
        <t-button type="submit" :loading="saving">{{ label('save') }}</t-button>
      </footer>
    </fieldset>
  </form>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelConfig } from '@/api/model'
import type { Budget, Policy } from '@/api/model/governance'

const policy = defineModel<Policy>({ required: true })
const props = defineProps<{ models: ModelConfig[]; tab: string; saving: boolean }>()
const emit = defineEmits<{ save: []; reset: [] }>()
const { t, te } = useI18n()
const label = (key: string) => te('modelGovernance.' + key) ? t('modelGovernance.' + key) : key
const chats = computed(() => props.models.filter(m => m.type === 'KnowledgeQA' && m.status === 'active'))
const priceFields = ['input', 'output', 'cache_read', 'cache_write', 'per_call'] as const
const sources = ['chat', 'wiki', 'ingestion', 'automation', 'memory', 'api', 'im', 'embed', 'debug', 'shared', 'other']
const scopes = ['tenant', 'source', 'model', 'principal', 'api_key', 'agent', 'kb', 'channel',
  'automation', 'data_source', 'task', 'purpose', 'kind']
const priceModel = ref('')
const scale = (unit: string) => ['USD', 'CNY'].includes(unit) ? 1e6 : 1
function updateLimit(rule: Budget, event: Event) {
  const input = event.target as HTMLInputElement
  if (input.validity.valid) rule.limit = Math.round(input.valueAsNumber * scale(rule.metric))
}
function addBudget() {
  policy.value.budgets.push({ scope: 'tenant', target: '', period: 'month', metric: 'tokens',
    limit: 1000000, warn_percent: 80, block: false })
}
function addRoute() {
  policy.value.routes.push({ primary: '', backups: [''], threshold: 3, cooldown: 60, timeout: 30 })
}
function addPrice() {
  if (!priceModel.value || policy.value.prices[priceModel.value]) return
  policy.value.prices[priceModel.value] = { currency: 'USD', input: 0, output: 0, cache_read: 0, cache_write: 0, per_call: 0 }
  priceModel.value = ''
}
</script>

<style scoped lang="less">
fieldset { border: 0; padding: 0; margin: 0; min-width: 0; }
p { line-height: 1.7; color: var(--td-text-color-secondary); margin: 10px 0 18px; }
.rule {
  display: grid; grid-template-columns: repeat(auto-fit, minmax(min(140px, 100%), 1fr));
  padding: 16px; gap: 14px; align-items: end; margin-bottom: 14px;
  border: 1px solid var(--td-component-stroke); border-radius: var(--app-radius-md);
}
label { display: grid; gap: 5px; color: var(--td-text-color-secondary); font-size: var(--app-text-md); }
input:not([type=checkbox]), select {
  width: 100%; min-width: 0; padding: 6px 8px; box-sizing: border-box; height: 34px;
  background: var(--td-bg-color-container); color: var(--td-text-color-primary);
  border-radius: var(--app-radius-sm); border: 1px solid var(--td-component-stroke);
  &:focus { outline: 1px solid var(--td-brand-color); }
}
.wide { grid-column: 1 / -1; overflow-wrap: anywhere; }
.line, .check { display: flex; gap: 8px; align-items: center; min-height: 34px; }
.check input { accent-color: var(--td-brand-color); }
.remove { justify-self: end; height: 34px; background: transparent; border: 0; color: var(--td-error-color); cursor: pointer; }
footer { justify-content: flex-end; border-top: 1px solid var(--td-component-stroke); padding-top: 16px; margin-top: 20px; }
</style>
