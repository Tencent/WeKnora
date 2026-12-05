<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import SettingDrawer from '@/components/settings/SettingDrawer.vue'
import { getManualKnowledgeRevision, listManualKnowledgeRevisions, type ManualKnowledgeRevision } from '@/api/knowledge-base'
import { diffWikiRevision } from '@/utils/wikiRevisionDiff'

const props = defineProps<{ visible: boolean; knowledgeId: string }>()
const emit = defineEmits<{ (e: 'update:visible', value: boolean): void }>()
const { t } = useI18n()
const visible = computed({ get: () => props.visible, set: value => emit('update:visible', value) })
const revisions = ref<ManualKnowledgeRevision[]>([])
const nextCursor = ref(0)
const loading = ref(false)
const detailLoading = ref(false)
const failed = ref(false)
const detailFailed = ref(false)
const fromVersion = ref<number>()
const toVersion = ref<number>()
const fromSnapshot = ref<ManualKnowledgeRevision>()
const toSnapshot = ref<ManualKnowledgeRevision>()
const view = ref('diff')
let visit = 0
let detailVisit = 0
const options = computed(() => revisions.value.map(row => ({
  value: row.version, label: `v${row.version} · ${new Date(row.created_at).toLocaleString()}`,
})))
const sections = computed(() => {
  if (!fromSnapshot.value || !toSnapshot.value) return []
  return diffWikiRevision(
    { title: fromSnapshot.value.title, summary: '', content: fromSnapshot.value.content || '' },
    { title: toSnapshot.value.title, summary: '', content: toSnapshot.value.content || '' },
  )
})

async function loadPage(before = 0, token = visit) {
  loading.value = true
  failed.value = false
  try {
    const response: any = await listManualKnowledgeRevisions(props.knowledgeId, before)
    if (token !== visit || !props.visible) return
    const rows: ManualKnowledgeRevision[] = response.data.items
    revisions.value = before ? [...revisions.value, ...rows] : rows
    nextCursor.value = response.data.next_cursor || 0
    if (!before && rows.length) {
      fromVersion.value = rows[1]?.version || rows[0].version
      toVersion.value = rows[0].version
      view.value = rows.length > 1 ? 'diff' : 'source'
    }
  } catch {
    if (token === visit && props.visible) failed.value = true
  } finally {
    if (token === visit) loading.value = false
  }
}

async function loadPair() {
  const token = ++detailVisit
  fromSnapshot.value = undefined
  toSnapshot.value = undefined
  detailFailed.value = false
  if (!props.visible || !props.knowledgeId || !fromVersion.value || !toVersion.value) return
  detailLoading.value = true
  try {
    const [from, to]: any[] = await Promise.all([
      getManualKnowledgeRevision(props.knowledgeId, fromVersion.value),
      getManualKnowledgeRevision(props.knowledgeId, toVersion.value),
    ])
    if (token !== detailVisit || !props.visible) return
    fromSnapshot.value = from.data
    toSnapshot.value = to.data
  } catch {
    if (token === detailVisit && props.visible) detailFailed.value = true
  } finally {
    if (token === detailVisit) detailLoading.value = false
  }
}

watch(() => [props.visible, props.knowledgeId], () => {
  const token = ++visit
  ++detailVisit
  revisions.value = []
  fromVersion.value = undefined
  toVersion.value = undefined
  fromSnapshot.value = undefined
  toSnapshot.value = undefined
  nextCursor.value = 0
  failed.value = false
  detailLoading.value = false
  if (props.visible && props.knowledgeId) void loadPage(0, token)
}, { immediate: true })
watch([fromVersion, toVersion], () => { void loadPair() })
</script>

<template>
  <SettingDrawer v-model:visible="visible" :title="t('manualEditor.history.title')" icon="history"
    width="900px" :min-width="600" :max-width="1280" hide-footer>
    <div class="manual-history">
      <p class="history-note">{{ t('manualEditor.history.retention') }}</p>
      <t-alert v-if="failed" theme="error" :message="t('manualEditor.history.error')">
        <template #operation><t-button variant="text" @click="loadPage(revisions.length ? nextCursor : 0)">
          {{ t('common.retry') }}</t-button></template>
      </t-alert>
      <t-loading v-if="loading && !revisions.length" />
      <p v-else-if="!revisions.length && !failed">{{ t('manualEditor.history.empty') }}</p>
      <template v-if="revisions.length">
        <div class="history-controls">
          <label>{{ t('manualEditor.history.from') }}
            <t-select v-model="fromVersion" :options="options" /></label>
          <label>{{ t('manualEditor.history.to') }}
            <t-select v-model="toVersion" :options="options" /></label>
          <t-radio-group v-model="view" variant="default-filled" :options="[
            { label: t('manualEditor.history.diff'), value: 'diff' },
            { label: t('manualEditor.history.source'), value: 'source' },
          ]" />
        </div>
        <t-button v-if="nextCursor" theme="default" variant="outline" :loading="loading"
          @click="loadPage(nextCursor)">{{ t('manualEditor.history.loadMore') }}</t-button>
        <t-loading v-if="detailLoading" />
        <t-alert v-else-if="detailFailed" theme="error" :message="t('manualEditor.history.error')">
          <template #operation><t-button variant="text" @click="loadPair">{{ t('common.retry') }}</t-button></template>
        </t-alert>
        <template v-else-if="toSnapshot">
          <p>{{ toSnapshot.title }} · {{ toSnapshot.editor_id || t('manualEditor.history.unknownEditor') }}</p>
          <pre v-if="view === 'source'" class="history-source">{{ toSnapshot.content }}</pre>
          <template v-else>
            <p v-if="!sections.length">{{ t('knowledgeEditor.wikiBrowser.revisionDiffEmpty') }}</p>
            <section v-for="section in sections" :key="section.field">
              <h4>{{ t(section.field === 'title' ? 'knowledgeEditor.wikiBrowser.revisionDiffTitle' : 'knowledgeEditor.wikiBrowser.revisionDiffContent') }}</h4>
              <pre class="history-source"><span v-for="(line, index) in section.lines" :key="index"
                :class="`history-${line.type}`">{{ line.type === 'add' ? '+' : line.type === 'del' ? '-' : ' ' }}{{ line.text }}
</span></pre>
            </section>
          </template>
        </template>
      </template>
    </div>
  </SettingDrawer>
</template>

<style scoped>
.manual-history { padding: 20px; display: grid; gap: 16px; }
.history-note { color: var(--td-text-color-secondary); margin: 0; }
.history-controls { display: flex; gap: 12px; align-items: flex-end; flex-wrap: wrap; }
.history-controls label { display: grid; gap: 4px; min-width: 220px; flex: 1; }
.history-source { white-space: pre-wrap; overflow-wrap: anywhere; font: var(--app-text-md)/1.7 var(--td-font-family-code); }
.history-add { background: var(--td-success-color-1); }
.history-del { background: var(--td-error-color-1); }
</style>
