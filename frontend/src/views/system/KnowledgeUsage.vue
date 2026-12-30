<template>
  <section class="system-usage">
    <template v-if="!selected">
      <header class="system-usage__header">
        <div>
          <h2>{{ t('knowledgeUsage.admin.title') }}</h2>
          <p>{{ t('knowledgeUsage.admin.description') }}</p>
        </div>
        <t-button theme="default" variant="outline" :loading="loading" @click="loadOverview(false)">
          <template #icon><t-icon name="refresh" /></template>
          {{ t('knowledgeUsage.refresh') }}
        </t-button>
      </header>

      <div v-if="error" class="usage-notice" role="alert">{{ error }}</div>

      <div class="usage-filters">
        <label>
          <span>{{ t('knowledgeUsage.filters.workspace') }}</span>
          <select v-model="filters.tenantId" :disabled="loading" @change="applyFilters">
            <option value="">{{ t('knowledgeUsage.filters.allWorkspaces') }}</option>
            <option
              v-for="workspace in overview?.workspaces || []"
              :key="workspace.tenant_id"
              :value="String(workspace.tenant_id)"
            >
              {{ workspace.tenant_name || `#${workspace.tenant_id}` }}
            </option>
          </select>
        </label>
        <label>
          <span>{{ t('knowledgeUsage.filters.from') }}</span>
          <input v-model="filters.from" type="date" :max="filters.to || undefined" :disabled="loading" />
        </label>
        <label>
          <span>{{ t('knowledgeUsage.filters.to') }}</span>
          <input v-model="filters.to" type="date" :min="filters.from || undefined" :disabled="loading" />
        </label>
        <label class="usage-filters__search">
          <span>{{ t('knowledgeUsage.filters.search') }}</span>
          <input
            v-model="filters.search"
            type="search"
            :placeholder="t('knowledgeUsage.filters.searchPlaceholder')"
            :disabled="loading"
            @keyup.enter="applyFilters"
          />
        </label>
        <label>
          <span>{{ t('knowledgeUsage.filters.sort') }}</span>
          <select v-model="filters.sort" :disabled="loading" @change="applyFilters">
            <option value="retrieve_requests">{{ t('knowledgeUsage.filters.sortRetrieve') }}</option>
            <option value="cited_answers">{{ t('knowledgeUsage.filters.sortCited') }}</option>
            <option value="zero_usage_total">{{ t('knowledgeUsage.filters.sortZero') }}</option>
            <option value="document_total">{{ t('knowledgeUsage.filters.sortDocuments') }}</option>
          </select>
        </label>
        <t-button theme="primary" :loading="loading" @click="applyFilters">
          {{ t('knowledgeUsage.apply') }}
        </t-button>
      </div>

      <div v-if="loading && !overview" class="usage-empty">{{ t('knowledgeUsage.loading') }}</div>

      <template v-else-if="overview">
        <p class="system-usage__meta">
          {{ t('knowledgeUsage.timezoneNote', { timezone: overview.timezone }) }} ·
          {{ t('knowledgeUsage.rangeNote', { from: overview.from, to: overview.to }) }}
        </p>

        <div class="usage-metrics">
          <div class="usage-metric">
            <span>{{ t('knowledgeUsage.admin.summary.workspaces') }}</span>
            <strong>{{ numberText(overview.summary.workspace_count) }}</strong>
          </div>
          <div class="usage-metric">
            <span>{{ t('knowledgeUsage.admin.summary.knowledgeBases') }}</span>
            <strong>{{ numberText(overview.summary.knowledge_base_count) }}</strong>
          </div>
          <div class="usage-metric">
            <span>{{ t('knowledgeUsage.admin.summary.documents') }}</span>
            <strong>{{ numberText(overview.summary.document_total) }}</strong>
          </div>
          <div class="usage-metric">
            <span>{{ t('knowledgeUsage.admin.summary.activeDocuments') }}</span>
            <strong>{{ numberText(overview.summary.active_document_total) }}</strong>
          </div>
          <div class="usage-metric" :class="{ 'usage-metric--warn': overview.summary.zero_usage_total > 0 }">
            <span>{{ t('knowledgeUsage.admin.summary.zeroUsage') }}</span>
            <strong>{{ numberText(overview.summary.zero_usage_total) }}</strong>
          </div>
          <div class="usage-metric">
            <span>{{ t('knowledgeUsage.admin.summary.retrieveRequests') }}</span>
            <strong>{{ numberText(overview.summary.retrieve_requests) }}</strong>
          </div>
          <div class="usage-metric">
            <span>{{ t('knowledgeUsage.admin.summary.citedAnswers') }}</span>
            <strong>{{ numberText(overview.summary.cited_answers) }}</strong>
          </div>
        </div>

        <div class="usage-table-wrap">
          <table class="usage-table">
            <thead>
              <tr>
                <th>{{ t('knowledgeUsage.admin.workspace') }}</th>
                <th>{{ t('knowledgeUsage.admin.knowledgeBase') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.admin.documents') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.admin.activeDocuments') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.admin.zeroUsage') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.admin.retrieveRequests') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.admin.citedAnswers') }}</th>
                <th>{{ t('knowledgeUsage.admin.lastUsed') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in overview.items" :key="row.knowledge_base_id">
                <td :title="row.tenant_name">{{ row.tenant_name || `#${row.tenant_id}` }}</td>
                <td>
                  <button type="button" class="usage-link" @click="openDetail(row)">
                    {{ row.knowledge_base_name || row.knowledge_base_id }}
                  </button>
                </td>
                <td class="is-number">{{ numberText(row.document_total) }}</td>
                <td class="is-number">{{ numberText(row.active_document_total) }}</td>
                <td class="is-number">{{ numberText(row.zero_usage_total) }}</td>
                <td class="is-number">{{ numberText(row.retrieve_requests) }}</td>
                <td class="is-number">{{ numberText(row.cited_answers) }}</td>
                <td>{{ timestampText(row.last_used_at) }}</td>
              </tr>
            </tbody>
          </table>
          <p v-if="!overview.items.length" class="usage-empty">{{ t('knowledgeUsage.admin.empty') }}</p>
        </div>

        <div class="usage-pager">
          <t-button
            size="small"
            variant="outline"
            :disabled="loading || overview.page <= 1"
            @click="goPage(overview.page - 1)"
          >
            {{ t('knowledgeUsage.admin.prev') }}
          </t-button>
          <span>{{ t('knowledgeUsage.admin.page', { page: overview.page, pages: totalPages }) }}</span>
          <t-button
            size="small"
            variant="outline"
            :disabled="loading || overview.page >= totalPages"
            @click="goPage(overview.page + 1)"
          >
            {{ t('knowledgeUsage.admin.next') }}
          </t-button>
        </div>
      </template>
    </template>

    <template v-else>
      <KnowledgeUsageReport
        :stats="detail"
        :loading="detailLoading"
        :error="detailError"
        :title="selected.knowledge_base_name || selected.knowledge_base_id"
        :subtitle="selected.tenant_name"
        @refresh="loadDetail(false)"
      >
        <template #actions>
          <t-button theme="default" variant="outline" @click="backToList">
            {{ t('knowledgeUsage.admin.back') }}
          </t-button>
        </template>
        <template #toolbar>
          <div class="usage-filters">
            <label>
              <span>{{ t('knowledgeUsage.filters.from') }}</span>
              <input v-model="detailFrom" type="date" :max="detailTo || undefined" :disabled="detailLoading" />
            </label>
            <label>
              <span>{{ t('knowledgeUsage.filters.to') }}</span>
              <input v-model="detailTo" type="date" :min="detailFrom || undefined" :disabled="detailLoading" />
            </label>
            <label>
              <span>{{ t('knowledgeUsage.filters.topLimit') }}</span>
              <select v-model.number="detailTopLimit" :disabled="detailLoading">
                <option v-for="n in topOptions" :key="n" :value="n">{{ n }}</option>
              </select>
            </label>
            <t-button theme="primary" :loading="detailLoading" @click="loadDetail(false)">
              {{ t('knowledgeUsage.apply') }}
            </t-button>
          </div>
        </template>
      </KnowledgeUsageReport>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import KnowledgeUsageReport from '@/components/KnowledgeUsageReport.vue'
import {
  getSystemKnowledgeUsageDetail,
  listSystemKnowledgeUsage,
  type SystemKnowledgeUsageDetailParams,
  type SystemKnowledgeUsageDetailResponse,
  type SystemKnowledgeUsageKBRow,
  type SystemKnowledgeUsageListParams,
  type SystemKnowledgeUsageOverviewResponse,
} from '@/api/system/knowledgeUsage'
import { formatUsageTimestamp } from '@/utils/knowledgeUsageFormat'

const { t, locale } = useI18n()

const loading = ref(false)
const error = ref('')
const overview = ref<SystemKnowledgeUsageOverviewResponse | null>(null)
const filters = reactive({
  tenantId: '',
  from: '',
  to: '',
  search: '',
  sort: 'retrieve_requests',
  page: 1,
  pageSize: 20,
})

const selected = ref<SystemKnowledgeUsageKBRow | null>(null)
const detail = ref<SystemKnowledgeUsageDetailResponse | null>(null)
const detailLoading = ref(false)
const detailError = ref('')
const detailFrom = ref('')
const detailTo = ref('')
const detailTopLimit = ref(50)
const topOptions = [20, 50, 100, 200]

let epoch = 0
let detailEpoch = 0

const totalPages = computed(() => Math.max(
  1,
  Math.ceil((overview.value?.total || 0) / (overview.value?.page_size || filters.pageSize)),
))

function numberText(value: number | undefined): string {
  return (Number(value) || 0).toLocaleString(locale.value)
}

function timestampText(value: string | undefined): string {
  return formatUsageTimestamp(value, overview.value?.timezone, locale.value)
}

async function loadOverview(omitDates: boolean) {
  const token = ++epoch
  loading.value = true
  error.value = ''
  const params: SystemKnowledgeUsageListParams = {
    sort: filters.sort,
    page: filters.page,
    page_size: filters.pageSize,
  }
  if (!omitDates) {
    if (filters.from) params.from = filters.from
    if (filters.to) params.to = filters.to
  }
  if (String(filters.tenantId) !== '') params.tenant_id = Number(filters.tenantId)
  const search = filters.search.trim()
  if (search) params.search = search
  try {
    const res = await listSystemKnowledgeUsage(params)
    if (token !== epoch) return
    const data = res?.data
    overview.value = data
    if (omitDates || !filters.from) filters.from = data.from || filters.from
    if (omitDates || !filters.to) filters.to = data.to || filters.to
    if (data.page) filters.page = data.page
  } catch {
    if (token !== epoch) return
    error.value = t('knowledgeUsage.loadFailed')
  } finally {
    if (token === epoch) loading.value = false
  }
}

function applyFilters() {
  filters.page = 1
  return loadOverview(false)
}

function goPage(page: number) {
  if (page < 1 || page > totalPages.value) return
  filters.page = page
  return loadOverview(false)
}

function openDetail(row: SystemKnowledgeUsageKBRow) {
  detailEpoch++
  selected.value = row
  detail.value = null
  detailError.value = ''
  detailFrom.value = filters.from || overview.value?.from || ''
  detailTo.value = filters.to || overview.value?.to || ''
  detailTopLimit.value = 50
  return loadDetail(false)
}

async function loadDetail(omitDates: boolean) {
  const row = selected.value
  if (!row) return
  const token = ++detailEpoch
  detailLoading.value = true
  detailError.value = ''
  const params: SystemKnowledgeUsageDetailParams = { top_limit: detailTopLimit.value }
  if (!omitDates) {
    if (detailFrom.value) params.from = detailFrom.value
    if (detailTo.value) params.to = detailTo.value
  }
  try {
    const res = await getSystemKnowledgeUsageDetail(row.knowledge_base_id, params)
    if (token !== detailEpoch) return
    const data = res?.data
    detail.value = data
    if (data?.from) detailFrom.value = data.from
    if (data?.to) detailTo.value = data.to
  } catch {
    if (token !== detailEpoch) return
    detailError.value = t('knowledgeUsage.loadFailed')
  } finally {
    if (token === detailEpoch) detailLoading.value = false
  }
}

function backToList() {
  detailEpoch++
  selected.value = null
  detail.value = null
  detailError.value = ''
}

onMounted(() => {
  void loadOverview(true)
})

onBeforeUnmount(() => {
  epoch++
  detailEpoch++
})
</script>

<style scoped lang="less">
.system-usage {
  color: var(--td-text-color-primary);
  font-size: var(--app-text-base);
  font-variant-numeric: tabular-nums;
  min-width: 0;

  &__header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 16px;
    margin-bottom: 16px;

    h2 {
      margin: 0 0 6px;
      font-size: var(--app-text-2xl);
      font-weight: 600;
    }

    p {
      margin: 0;
      color: var(--td-text-color-secondary);
      line-height: 1.6;
    }
  }

  &__meta {
    color: var(--td-text-color-secondary);
    margin: 0 0 14px;
    line-height: 1.6;
  }
}

.usage-notice {
  margin-bottom: 12px;
  padding: 10px 12px;
  border: 1px solid var(--td-error-color-3);
  border-radius: var(--app-radius-sm);
  background: var(--td-error-color-light);
}

.usage-filters {
  display: flex;
  align-items: end;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 14px;

  label {
    display: flex;
    flex-direction: column;
    gap: 4px;
    color: var(--td-text-color-secondary);
    font-size: var(--app-text-sm);
  }

  &__search {
    flex: 1 1 220px;
    min-width: 180px;
  }

  input,
  select {
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    color: var(--td-text-color-primary);
    padding: 6px 10px;
    border-radius: var(--app-radius-sm);
    font: inherit;
    min-height: 32px;
    box-sizing: border-box;
    width: 100%;
  }

  input[type='date'] {
    min-width: 148px;
  }
}

.usage-metrics {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(130px, 1fr));
  gap: 10px;
  margin-bottom: 18px;
}

.usage-metric {
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-md);
  padding: 12px;

  span {
    color: var(--td-text-color-secondary);
    line-height: 1.5;
  }

  strong {
    display: block;
    font-size: var(--app-text-3xl);
    margin-top: 6px;
    overflow-wrap: anywhere;
  }

  &--warn strong {
    color: var(--td-warning-color);
  }
}

.usage-table-wrap {
  overflow: auto;
  max-height: 520px;
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-md);
}

.usage-table {
  width: 100%;
  border-spacing: 0;
  font-size: var(--app-text-md);
  white-space: nowrap;

  th,
  td {
    text-align: left;
    padding: 10px 12px;
    border-bottom: 1px solid var(--td-component-stroke);
  }

  th {
    position: sticky;
    top: 0;
    background: var(--td-bg-color-secondarycontainer);
    font-weight: 500;
  }

  td {
    max-width: 320px;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .is-number {
    text-align: right;
  }

  tbody tr:last-child td {
    border-bottom: 0;
  }
}

.usage-link {
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--td-brand-color);
  font: inherit;
  cursor: pointer;
  text-align: left;
  white-space: normal;
  overflow-wrap: anywhere;

  &:hover {
    text-decoration: underline;
  }
}

.usage-pager {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 12px;
  margin-top: 14px;
  color: var(--td-text-color-secondary);
}

.usage-empty {
  padding: 18px;
  text-align: center;
  color: var(--td-text-color-secondary);
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-md);
}
</style>
