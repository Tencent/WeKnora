<template>
  <section class="usage-report">
    <header class="usage-report__header">
      <div class="usage-report__heading">
        <h2 v-if="title">{{ title }}</h2>
        <p v-if="subtitle" class="usage-report__subtitle">{{ subtitle }}</p>
      </div>
      <div class="usage-report__actions">
        <slot name="actions" />
        <t-button theme="default" variant="outline" :loading="loading" @click="emit('refresh')">
          <template #icon><t-icon name="refresh" /></template>
          {{ t('knowledgeUsage.refresh') }}
        </t-button>
      </div>
    </header>

    <slot name="toolbar" />

    <div v-if="error" class="usage-notice" role="alert">{{ error }}</div>

    <div v-if="loading && !stats" class="usage-empty">{{ t('knowledgeUsage.loading') }}</div>

    <template v-else-if="stats">
      <p class="usage-report__meta">
        {{ t('knowledgeUsage.timezoneNote', { timezone: stats.timezone }) }} ·
        {{ t('knowledgeUsage.rangeNote', { from: stats.from, to: stats.to }) }}
      </p>
      <p v-if="stats.tracking_complete === false" class="usage-notice usage-notice--info" role="status">
        {{ t('knowledgeUsage.trackingIncomplete', { since: stats.tracking_since || '—' }) }}
      </p>

      <div class="usage-metrics">
        <div class="usage-metric">
          <span>{{ t('knowledgeUsage.metrics.documentTotal') }}</span>
          <strong>{{ numberText(stats.document_total) }}</strong>
        </div>
        <div class="usage-metric">
          <span>{{ t('knowledgeUsage.metrics.activeDocuments') }}</span>
          <strong>{{ numberText(stats.active_document_total) }}</strong>
        </div>
        <div class="usage-metric" :class="{ 'usage-metric--warn': stats.zero_usage_total > 0 }">
          <span>{{ t('knowledgeUsage.metrics.zeroUsage') }}</span>
          <strong>{{ numberText(stats.zero_usage_total) }}</strong>
        </div>
        <div class="usage-metric">
          <span>{{ t('knowledgeUsage.metrics.retrieveRequests') }}</span>
          <strong>{{ numberText(totals.retrieveRequests) }}</strong>
        </div>
        <div class="usage-metric">
          <span>{{ t('knowledgeUsage.metrics.citedAnswers') }}</span>
          <strong>{{ numberText(totals.citedAnswers) }}</strong>
        </div>
      </div>

      <section class="usage-section">
        <div class="usage-section__head">
          <h3>{{ t('knowledgeUsage.trend.title') }}</h3>
          <div class="usage-legend" aria-hidden="true">
            <span><i class="is-retrieve" />{{ t('knowledgeUsage.trend.retrieveLegend') }}</span>
            <span><i class="is-cited" />{{ t('knowledgeUsage.trend.citedLegend') }}</span>
          </div>
        </div>
        <template v-if="hasTrend">
          <div class="usage-chart" role="img" :aria-label="t('knowledgeUsage.trend.title')">
            <div
              v-for="point in rows"
              :key="point.date"
              class="usage-chart__day"
              :title="t('knowledgeUsage.trend.tooltip', {
                date: point.date,
                retrieve: point.retrieve_requests,
                cite: point.cited_answers,
              })"
            >
              <div class="usage-chart__bars">
                <i class="is-retrieve" :style="{ height: barHeight(point.retrieve_requests) }" />
                <i class="is-cited" :style="{ height: barHeight(point.cited_answers) }" />
              </div>
            </div>
          </div>
          <div class="usage-chart__axis">
            <span>{{ rows[0]?.date }}</span>
            <span>{{ t('knowledgeUsage.trend.timezone', { timezone: stats.timezone }) }}</span>
            <span>{{ rows[rows.length - 1]?.date }}</span>
          </div>
        </template>
        <p v-else class="usage-empty">{{ t('knowledgeUsage.trend.empty') }}</p>
      </section>

      <section class="usage-section">
        <h3>{{ t('knowledgeUsage.top.title') }}</h3>
        <div v-if="stats.top?.length" class="usage-table-wrap">
          <table class="usage-table">
            <thead>
              <tr>
                <th>{{ t('knowledgeUsage.top.rank') }}</th>
                <th>{{ t('knowledgeUsage.top.document') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.top.retrieveRequests') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.top.retrieveChunkHits') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.top.citedAnswers') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.top.citedChunks') }}</th>
                <th class="is-number">{{ t('knowledgeUsage.top.avgScore') }}</th>
                <th>{{ t('knowledgeUsage.top.lastUsed') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="(item, index) in stats.top" :key="item.knowledge_id">
                <td>{{ index + 1 }}</td>
                <td class="usage-table__title" :title="item.knowledge_id">{{ item.knowledge_title || item.knowledge_id }}</td>
                <td class="is-number">{{ numberText(item.retrieve_requests) }}</td>
                <td class="is-number">{{ numberText(item.retrieve_chunk_hits) }}</td>
                <td class="is-number">{{ numberText(item.cited_answers) }}</td>
                <td class="is-number">{{ numberText(item.cited_chunks) }}</td>
                <td class="is-number">{{ scoreText(item.avg_score) }}</td>
                <td>{{ timestampText(item.last_used_at) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="usage-empty">{{ t('knowledgeUsage.top.empty') }}</p>
      </section>

      <section class="usage-section">
        <h3>
          {{ t('knowledgeUsage.zero.title') }}
          <span class="usage-count">{{ numberText(stats.zero_usage_total) }}</span>
        </h3>
        <div v-if="stats.zero_usage?.length" class="usage-table-wrap">
          <table class="usage-table">
            <thead>
              <tr>
                <th>{{ t('knowledgeUsage.zero.document') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in stats.zero_usage" :key="item.knowledge_id">
                <td class="usage-table__title" :title="item.knowledge_id">{{ item.knowledge_title || item.knowledge_id }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else-if="stats.zero_usage_total === 0" class="usage-empty">{{ t('knowledgeUsage.zero.empty') }}</p>
        <p v-if="stats.zero_usage_total > (stats.zero_usage?.length || 0)" class="usage-report__meta">
          {{ t('knowledgeUsage.zero.capped', {
            shown: stats.zero_usage?.length || 0,
            total: stats.zero_usage_total,
          }) }}
        </p>
      </section>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { KnowledgeUsageStatsResponse } from '@/api/knowledge-base/knowledgeUsage'
import { fillUsageTrend, formatUsageTimestamp } from '@/utils/knowledgeUsageFormat'

const props = defineProps<{
  stats: KnowledgeUsageStatsResponse | null
  loading?: boolean
  error?: string
  title?: string
  subtitle?: string
}>()

const emit = defineEmits<{ (event: 'refresh'): void }>()
const { t, locale } = useI18n()

const rows = computed(() => fillUsageTrend(
  props.stats?.from || '',
  props.stats?.to || '',
  props.stats?.trend || [],
))

const totals = computed(() => (props.stats?.trend || []).reduce(
  (sum, point) => ({
    retrieveRequests: sum.retrieveRequests + (Number(point.retrieve_requests) || 0),
    citedAnswers: sum.citedAnswers + (Number(point.cited_answers) || 0),
  }),
  { retrieveRequests: 0, citedAnswers: 0 },
))

const peak = computed(() => Math.max(
  0,
  ...rows.value.map(point => Math.max(point.retrieve_requests, point.cited_answers)),
))
const hasTrend = computed(() => peak.value > 0)

function barHeight(value: number): string {
  if (!peak.value || !value) return '0%'
  return `${Math.max(4, Math.round((value / peak.value) * 100))}%`
}

function numberText(value: number | undefined): string {
  return (Number(value) || 0).toLocaleString(locale.value)
}

function scoreText(value: number | undefined): string {
  return (Number(value) || 0).toLocaleString(locale.value, { maximumFractionDigits: 4 })
}

function timestampText(value: string | undefined): string {
  return formatUsageTimestamp(value, props.stats?.timezone, locale.value)
}
</script>

<style scoped lang="less">
.usage-report {
  color: var(--td-text-color-primary);
  font-size: var(--app-text-base);
  font-variant-numeric: tabular-nums;
  min-width: 0;

  &__header,
  &__actions,
  &__meta,
  .usage-section__head,
  .usage-legend,
  .usage-chart__axis {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 12px;
  }

  &__header,
  .usage-section__head,
  .usage-chart__axis {
    justify-content: space-between;
  }

  &__header {
    margin-bottom: 12px;
  }

  &__heading {
    min-width: 0;
  }

  h2,
  h3 {
    font-weight: 600;
    margin: 0;
  }

  h2 {
    font-size: var(--app-text-2xl);
  }

  h3 {
    font-size: var(--app-text-lg);
    margin: 0 0 12px;
  }

  &__subtitle,
  &__meta,
  .usage-legend,
  .usage-chart__axis {
    color: var(--td-text-color-secondary);
  }

  &__meta {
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

.usage-notice--info {
  border-color: var(--td-warning-color-3);
  background: var(--td-warning-color-light);
  color: var(--td-text-color-primary);
}

.usage-metrics {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: 10px;
  margin-bottom: 20px;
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

.usage-section {
  margin-top: 22px;
}

.usage-section__head {
  align-items: baseline;
  margin-bottom: 10px;

  h3 {
    margin: 0;
  }
}

.usage-legend {
  font-size: var(--app-text-sm);
  gap: 14px;

  span {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  i {
    display: inline-block;
    width: 10px;
    height: 10px;
    border-radius: var(--app-radius-xs);
  }
}

i.is-retrieve {
  background: var(--td-brand-color);
}

i.is-cited {
  background: var(--td-warning-color);
}

.usage-chart {
  display: flex;
  align-items: end;
  gap: 3px;
  height: 112px;
  border-bottom: 1px solid var(--td-component-stroke);
}

.usage-chart__day {
  display: flex;
  flex: 1;
  align-items: end;
  min-width: 2px;
  height: 100%;

  &:hover .usage-chart__bars {
    opacity: 0.75;
  }
}

.usage-chart__bars {
  display: flex;
  align-items: end;
  justify-content: center;
  gap: 2px;
  width: 100%;
  height: 100%;

  i {
    width: 50%;
    max-width: 10px;
    min-height: 0;
    border-radius: var(--app-radius-xs) var(--app-radius-xs) 0 0;
  }
}

.usage-chart__axis {
  font-size: var(--app-text-xs);
  margin-top: 6px;
}

.usage-table-wrap {
  overflow: auto;
  max-height: 420px;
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

.usage-table__title {
  white-space: normal;
  overflow-wrap: anywhere;
}

.usage-count {
  display: inline-block;
  margin-left: 6px;
  padding: 1px 7px;
  border-radius: var(--app-radius-pill);
  background: var(--td-bg-color-component);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
  font-weight: 400;
}

.usage-empty {
  padding: 18px;
  text-align: center;
  color: var(--td-text-color-secondary);
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-md);
}
</style>
