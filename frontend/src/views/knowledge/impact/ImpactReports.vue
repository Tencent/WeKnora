<template>
  <div class="impact-reports">
    <div class="impact-toolbar">
      <div class="impact-toolbar__title">
        <t-icon name="relation" size="18px" />
        <span>{{ t(`${NS}.title`) }}</span>
        <span v-if="reports.length" class="impact-toolbar__count">{{ t(`${NS}.count`, { count: reports.length }) }}</span>
      </div>
      <div class="impact-toolbar__actions">
        <t-button size="small" variant="outline" :loading="loading" @click="load">
          <template #icon><t-icon name="refresh" /></template>
          {{ t(`${NS}.refresh`) }}
        </t-button>
      </div>
    </div>

    <t-alert v-if="error" theme="error" :message="error" class="impact-error" />

    <div v-if="canEdit" class="impact-analyze">
      <t-select
        v-model="selectedKnowledgeId"
        :placeholder="t(`${NS}.pickDoc`)"
        filterable
        clearable
        size="small"
        class="impact-analyze__select"
        :options="excelOptions"
      />
      <t-input v-model="sheetName" size="small" class="impact-analyze__sheet" :placeholder="t(`${NS}.sheetPlaceholder`)" clearable />
      <t-input v-model="lastColumn" size="small" class="impact-analyze__column" :placeholder="t(`${NS}.columnPlaceholder`)" clearable />
      <t-button size="small" theme="primary" :disabled="!selectedKnowledgeId" :loading="analyzing" @click="analyze('incremental')">
        {{ t(`${NS}.analyzeIncremental`) }}
      </t-button>
      <t-button size="small" variant="outline" :disabled="!selectedKnowledgeId" :loading="analyzing" @click="analyze('full')">
        {{ t(`${NS}.analyzeFull`) }}
      </t-button>
    </div>
    <p class="impact-analyze__hint">{{ t(`${NS}.analyzeHint`) }}</p>

    <t-loading :loading="loading" size="small">
      <EmptyState v-if="!reports.length && !loading" icon="relation" :title="t(`${NS}.empty`)" :description="t(`${NS}.emptyHint`)" />
      <div v-else class="impact-list">
        <div v-for="report in reports" :key="report.id" class="impact-card" :class="{ 'impact-card--active': active?.id === report.id }">
          <button type="button" class="impact-card__head" @click="active = active?.id === report.id ? null : report">
            <t-tag size="small" :theme="report.status === 'complete' ? 'success' : 'warning'" variant="light">
              {{ report.status === 'complete' ? t(`${NS}.statusComplete`) : t(`${NS}.statusNeedsReview`) }}
            </t-tag>
            <t-tag size="small" theme="primary" variant="light">
              {{ report.mode === 'full' ? t(`${NS}.modeFull`) : t(`${NS}.modeIncremental`) }}
            </t-tag>
            <span class="impact-card__table">{{ report.table }}</span>
            <span class="impact-card__meta">
              {{ t(`${NS}.summary`, {
                changes: report.scope.Changes?.length || 0,
                features: report.scope.Features?.length || 0,
                tests: report.scope.Tests?.length || 0,
              }) }}
            </span>
            <span class="impact-card__time">{{ formatTime(report.updated_at) }}</span>
            <t-icon :name="active?.id === report.id ? 'chevron-up' : 'chevron-down'" size="16px" />
          </button>

          <div v-if="active?.id === report.id" class="impact-card__body">
            <div class="impact-stats">
              <span>{{ t(`${NS}.statsScan`, { rows: report.stats.scanned_rows, rules: report.stats.scanned_rules }) }}</span>
              <span>{{ t(`${NS}.statsWrite`, { rows: report.stats.written_rows, deleted: report.stats.deleted_rows }) }}</span>
              <span>{{ t(`${NS}.statsModel`, { calls: report.stats.model_calls, wiki: report.stats.wiki_refreshes }) }}</span>
            </div>

            <div v-if="report.scope.Features?.length" class="impact-section">
              <div class="impact-section__title">{{ t(`${NS}.features`) }}</div>
              <t-tag v-for="f in report.scope.Features" :key="f" size="small" variant="outline" class="impact-chip">{{ f }}</t-tag>
            </div>
            <div v-if="report.scope.Tests?.length" class="impact-section">
              <div class="impact-section__title">{{ t(`${NS}.tests`) }}</div>
              <t-tag v-for="test in report.scope.Tests" :key="test" size="small" variant="outline" class="impact-chip">{{ test }}</t-tag>
            </div>

            <div class="impact-section">
              <div class="impact-section__title">{{ t(`${NS}.changes`) }}</div>
              <t-table
                :data="changeRows(report)"
                :columns="changeColumns"
                row-key="key"
                size="small"
                :bordered="true"
                :hover="true"
              >
                <template #status="{ row }">
                  <t-tag size="small" :theme="row.needsReview ? 'warning' : 'success'" variant="light">
                    {{ row.needsReview ? t(`${NS}.itemNeedsReview`) : t(`${NS}.itemComplete`) }}
                  </t-tag>
                </template>
                <template #evidence="{ row }">
                  <div v-if="row.evidence.length" class="impact-evidence">
                    <div v-for="(e, i) in row.evidence" :key="i" class="impact-evidence__item">
                      <span class="impact-evidence__rule">{{ e.rule }}</span>
                      <button v-if="e.knowledgeId" type="button" class="impact-evidence__source impact-evidence__link"
                        @click="emit('open-source-doc', e.knowledgeId)">{{ e.source }}</button>
                      <span v-else class="impact-evidence__source">{{ e.source }}</span>
                      <t-tag size="small" variant="light" theme="default">{{ e.version === 'before' ? t(`${NS}.versionBefore`) : t(`${NS}.versionAfter`) }}</t-tag>
                    </div>
                  </div>
                  <span v-else class="impact-evidence__missing">{{ t(`${NS}.noEvidence`) }}</span>
                </template>
              </t-table>
            </div>

            <p v-if="report.scope.NeedsReview" class="impact-review-hint">
              <t-icon name="info-circle" />
              {{ t(`${NS}.reviewHint`) }}
            </p>
          </div>
        </div>
      </div>
    </t-loading>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import EmptyState from '@/components/EmptyState.vue'
import { listKnowledgeFiles } from '@/api/knowledge-base'
import {
  analyzeKnowledgeImpact,
  listImpactReports,
  type ImpactReport,
} from '@/api/requirement-impact'

const props = defineProps<{
  knowledgeBaseId: string
  canEdit?: boolean
}>()

const emit = defineEmits<{ (event: 'open-source-doc', id: string): void }>()

const NS = 'knowledgeEditor.wikiBrowser.impact'
const { t } = useI18n()

const loading = ref(false)
const analyzing = ref(false)
const error = ref('')
const reports = ref<ImpactReport[]>([])
const active = ref<ImpactReport | null>(null)
const excelDocs = ref<Array<{ id: string; title: string }>>([])
const selectedKnowledgeId = ref('')
const sheetName = ref('')
const lastColumn = ref('')

const excelOptions = computed(() =>
  excelDocs.value.map((d) => ({ label: d.title, value: d.id })),
)

const changeColumns = computed(() => [
  { colKey: 'field', title: t(`${NS}.colField`), width: 200 },
  { colKey: 'rowId', title: t(`${NS}.colRow`), width: 90 },
  { colKey: 'kind', title: t(`${NS}.colKind`), width: 80 },
  { colKey: 'before', title: t(`${NS}.colBefore`), width: 110 },
  { colKey: 'after', title: t(`${NS}.colAfter`), width: 110 },
  { colKey: 'status', title: t(`${NS}.colStatus`), width: 110 },
  { colKey: 'evidence', title: t(`${NS}.colEvidence`) },
])

function changeRows(report: ImpactReport) {
  return (report.scope.Changes || []).map((item, i) => ({
    key: `${report.id}-${i}`,
    field: item.Change.Field,
    rowId: item.Change.RowID,
    kind: t(`${NS}.kind_${item.Change.Kind}`),
    before: item.Change.Before ?? '—',
    after: item.Change.After ?? '—',
    needsReview: item.NeedsReview,
    evidence: (item.Matches || []).map((m) => ({
      rule: m.Rule.ID,
      source: m.Rule.Source,
      knowledgeId: m.Rule.SourceKnowledgeID,
      version: m.Version,
    })),
  }))
}

function formatTime(iso: string) {
  if (!iso) return ''
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString()
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await listImpactReports(props.knowledgeBaseId)
    reports.value = res.data || []
    if (active.value) {
      active.value = reports.value.find((r) => r.id === active.value?.id) || null
    }
  } catch (e: any) {
    error.value = e?.message || String(e)
  } finally {
    loading.value = false
  }
}

async function loadExcelDocs() {
  try {
    const res: any = await listKnowledgeFiles(props.knowledgeBaseId, { page: 1, page_size: 200 })
    const rows = res?.data?.data || res?.data || []
    excelDocs.value = (Array.isArray(rows) ? rows : [])
      .filter((k: any) => ['xlsx', 'xls'].includes((k.file_type || '').toLowerCase()))
      .map((k: any) => ({ id: k.id, title: k.title || k.file_name }))
  } catch {
    excelDocs.value = []
  }
}

async function analyze(mode: 'incremental' | 'full') {
  if (!selectedKnowledgeId.value) return
  analyzing.value = true
  try {
    const res = await analyzeKnowledgeImpact(props.knowledgeBaseId, selectedKnowledgeId.value, {
      mode,
      sheet: sheetName.value || undefined,
      last_column: lastColumn.value || undefined,
    })
    const n = res.data?.reports?.length || 0
    MessagePlugin.success(
      res.data?.kind === 'requirement'
        ? t(`${NS}.analyzeDoneRules`, { count: res.data?.stats?.written_rules || 0 })
        : t(`${NS}.analyzeDone`, { count: n }),
    )
    await load()
    if (res.data?.reports?.length) {
      active.value = reports.value.find((r) => r.id === res.data.reports![0].id) || null
    }
  } catch (e: any) {
    MessagePlugin.error(e?.message || String(e))
  } finally {
    analyzing.value = false
  }
}

watch(() => props.knowledgeBaseId, () => {
  active.value = null
  selectedKnowledgeId.value = ''
  load()
  loadExcelDocs()
})

onMounted(() => {
  load()
  loadExcelDocs()
})

defineExpose({ refresh: load })
</script>

<style scoped lang="less">
.impact-reports {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 16px 20px;
  overflow-y: auto;
  flex: 1;
}
.impact-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  &__title {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 600;
    font-size: var(--app-text-lg);
  }
  &__count {
    color: var(--td-text-color-secondary);
    font-weight: 400;
    font-size: var(--app-text-md);
  }
}
.impact-analyze {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
  &__select { width: 280px; }
  &__sheet { width: 150px; }
  &__column { width: 130px; }
  &__hint {
    margin: 0;
    color: var(--td-text-color-placeholder);
    font-size: var(--app-text-sm);
  }
}
.impact-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.impact-card {
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-md);
  background: var(--td-bg-color-container);
  &__head {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 10px 14px;
    background: none;
    border: none;
    cursor: pointer;
    font: inherit;
    text-align: left;
  }
  &__table { font-weight: 600; }
  &__meta { color: var(--td-text-color-secondary); font-size: var(--app-text-md); flex: 1; }
  &__time { color: var(--td-text-color-placeholder); font-size: var(--app-text-sm); }
  &__body {
    padding: 0 14px 14px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
}
.impact-stats {
  display: flex;
  gap: 16px;
  flex-wrap: wrap;
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-sm);
}
.impact-section {
  &__title {
    font-size: var(--app-text-md);
    font-weight: 600;
    margin-bottom: 6px;
  }
}
.impact-chip { margin: 0 6px 6px 0; }
.impact-evidence {
  display: flex;
  flex-direction: column;
  gap: 4px;
  &__item {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  &__rule { font-weight: 600; }
  &__source {
    font-family: monospace;
    font-size: var(--app-text-sm);
    color: var(--td-text-color-secondary);
  }
  &__link { color: var(--td-brand-color); text-decoration: underline; cursor: pointer; background: none; border: 0; padding: 0; }
  &__missing { color: var(--td-warning-color); font-size: var(--app-text-sm); }
}
.impact-review-hint {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 0;
  color: var(--td-warning-color);
  font-size: var(--app-text-md);
}
.impact-error { margin-bottom: 4px; }
</style>
