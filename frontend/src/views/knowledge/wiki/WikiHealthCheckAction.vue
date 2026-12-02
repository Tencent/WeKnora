<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { runWikiLint, type WikiLintReport } from '@/api/wiki'

const props = defineProps<{ knowledgeBaseId: string }>()
const { t } = useI18n()
const visible = ref(false)
const loading = ref(false)
const failed = ref(false)
const report = shallowRef<WikiLintReport>()
const findings = computed(() => report.value?.issues ?? [])
const visibleFindings = computed(() => findings.value.slice(0, 50))
let generation = 0

watch(() => props.knowledgeBaseId, () => {
  generation++
  loading.value = false
  visible.value = false
  failed.value = false
  report.value = undefined
})
onBeforeUnmount(() => { generation++ })

async function checkWiki() {
  if (!props.knowledgeBaseId) return
  visible.value = true
  if (loading.value) return
  failed.value = false
  report.value = undefined
  loading.value = true
  const kbId = props.knowledgeBaseId
  const request = ++generation
  try {
    const result = await runWikiLint(kbId)
    if (generation !== request) return
    if (result.knowledge_base_id !== kbId) throw new Error('Wiki health report does not match the selected knowledge base')
    report.value = result
  } catch {
    if (generation === request) failed.value = true
  } finally {
    if (generation === request) loading.value = false
  }
}
</script>

<template>
  <t-button size="small" variant="outline" @click="checkWiki">
    <template #icon><t-icon name="check-circle" /></template>
    {{ t('knowledgeEditor.wikiBrowser.healthCheck.run') }}
  </t-button>
  <t-dialog v-model:visible="visible" :header="t('knowledgeEditor.wikiBrowser.healthCheck.title')"
    :footer="false" width="min(640px, 95vw)">
    <div v-if="loading" role="status"><t-loading size="small" /> {{ t('common.loading') }}</div>
    <template v-else-if="failed">
      <p role="alert">{{ t('knowledgeEditor.wikiBrowser.healthCheck.failed') }}</p>
      <t-button variant="outline" size="small" @click="checkWiki">{{ t('common.retry') }}</t-button>
    </template>
    <template v-else-if="report">
      <p>{{ t('knowledgeEditor.wikiBrowser.healthCheck.score', { score: report.health_score }) }}</p>
      <p v-if="findings.length === 0">{{ t('knowledgeEditor.wikiBrowser.healthCheck.empty') }}</p>
      <template v-else>
        <p>{{ t('knowledgeEditor.wikiBrowser.healthCheck.count', {
          shown: visibleFindings.length, total: findings.length
        }) }}</p>
        <ul class="wiki-health-findings">
          <li v-for="(finding, index) in visibleFindings" :key="index">
            <code>{{ finding.page_slug }}</code><span v-if="finding.target_slug"> → <code>{{ finding.target_slug }}</code></span>
            <p>{{ finding.description }}</p>
          </li>
        </ul>
      </template>
    </template>
  </t-dialog>
</template>

<style scoped>
.wiki-health-findings {
  max-height: 50vh;
  overflow: auto;
  padding-inline-start: 24px;
  overflow-wrap: anywhere;
}
.wiki-health-findings p { margin: 4px 0 12px; }
</style>
