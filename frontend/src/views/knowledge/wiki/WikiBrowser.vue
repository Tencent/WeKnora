<template>
  <div class="wiki-browser">
    <WikiGraphView ref="graphView" :key="knowledgeBaseId" :active="view === 'graph'"
      :knowledge-base-id="knowledgeBaseId" :render-markdown="renderMarkdown" @preview-image="openImagePreview">
      <template #recovery>
        <WikiDocumentRecovery ref="recoveryPanel" :knowledge-base-id="knowledgeBaseId" :can-edit="canEdit"
          @open-source-doc="id => emit('open-source-doc', id)" @open-page="navigateToSlug" @retried="loadStats" />
      </template>
      <template #issues>
        <div v-if="stats && stats.pending_issues > 0" class="wiki-global-issues-status graph-issues-badge"
          @click="showGlobalIssuesDrawer = true">
          <t-icon name="error-circle" style="color: var(--td-warning-color);" />
          <span class="queue-text">{{ $t('knowledgeEditor.wikiBrowser.globalIssuesCount', { count: stats.pending_issues }) }}</span>
        </div>
      </template>
    </WikiGraphView>

    <WikiSidebar ref="sidebar" :active="view !== 'graph'" :knowledge-base-id="knowledgeBaseId"
      :can-edit="canEdit" :stats="stats" :selected-page-id="selectedPage?.id"
      :index-available="indexAvailable" :index-active="activeSystemView === 'index'"
      @select="selectPage" @open-index="openIndexView" @create-page="openCreatePageDialog">
      <WikiDocumentRecovery ref="recoveryPanel" :knowledge-base-id="knowledgeBaseId" :can-edit="canEdit"
        @open-source-doc="id => emit('open-source-doc', id)" @open-page="navigateToSlug" @retried="loadStats" />

      <div v-if="stats && (stats.pending_tasks > 0 || stats.is_active)" class="wiki-queue-status">
        <t-loading size="small" />
        <span class="queue-text">{{ $t('knowledgeEditor.wikiBrowser.queueStatus', {
          count: stats.pending_tasks || 0
        }) }}</span>
      </div>
      <!-- Global Issues -->
      <div v-if="stats && stats.pending_issues > 0" class="wiki-global-issues-status"
        @click="showGlobalIssuesDrawer = true">
        <t-icon name="error-circle" style="color: var(--td-warning-color);" />
        <span class="queue-text">{{ $t('knowledgeEditor.wikiBrowser.globalIssuesCount', {
          count:
            stats.pending_issues
        }) }}</span>
      </div>
    </WikiSidebar>

    <template v-if="view !== 'graph'">
      <!-- Right Panel: Reader -->
      <div class="wiki-content">
        <div class="wiki-reader">
          <div class="wiki-reader-inner">
            <template v-if="selectedPage">
              <!-- Navigation -->
              <div v-if="navHistory.length || navFromSystemView" class="wiki-nav-bar">
                <a href="#" class="wiki-nav-back" @click.prevent="goBack">
                  <t-icon name="arrow-left" size="14px" />
                  <span>{{ backLabel }}</span>
                </a>
              </div>

              <!-- Page header -->
              <div class="wiki-reader-header">
                <div class="wiki-reader-title-row">
                  <div class="wiki-reader-title-block">
                    <h2 v-if="!editingPage" class="wiki-reader-title">
                      <span class="wiki-reader-title-text">{{ selectedPage.title }}</span>

                      <t-popup v-if="pageIssues.length > 0" v-model="showIssuesBox" placement="bottom-left"
                        trigger="click"
                        :overlayInnerStyle="{ padding: 0, boxShadow: 'var(--td-shadow-3)', borderRadius: '8px', width: '560px', maxWidth: '90vw' }">
                        <span class="wiki-issue-trigger"
                          :title="$t('knowledgeEditor.wikiBrowser.issueTitle', { count: pageIssues.length })">
                          <t-icon name="error-circle-filled" style="color: var(--td-warning-color);" />
                        </span>

                        <template #content>
                          <div class="wiki-issue-popup-content">
                            <div class="wiki-issue-popup-header">
                              <div class="wiki-issue-popup-title">
                                <span>{{ $t('knowledgeEditor.wikiBrowser.issueFixSuggestions', {
                                  count:
                                    pageIssues.length
                                })
                                }}</span>
                              </div>
                              <AssistantButton v-if="props.canEdit"
                                :label="$t('knowledgeEditor.wikiBrowser.issueFixBtn')" @click="triggerAutoFix" />
                            </div>
                            <div class="wiki-issue-popup-list">
                              <div v-for="issue in pageIssues" :key="issue.id" class="wiki-issue-popup-item">
                                <div class="wiki-issue-popup-main">
                                  <div class="wiki-issue-popup-tags">
                                    <t-tag v-if="issue.issue_type === 'mixed_entities'" theme="warning" variant="light"
                                      size="small">{{
                                        $t('knowledgeEditor.wikiBrowser.issueMixed') }}</t-tag>
                                    <t-tag v-else-if="issue.issue_type === 'contradictory_facts'" theme="danger"
                                      variant="light" size="small">{{
                                        $t('knowledgeEditor.wikiBrowser.issueConflict') }}</t-tag>
                                    <t-tag v-else-if="issue.issue_type === 'out_of_date'" theme="default" variant="light"
                                      size="small">{{
                                        $t('knowledgeEditor.wikiBrowser.issueOutdated') }}</t-tag>
                                    <t-tag v-else theme="primary" variant="light" size="small">{{
                                      $t('knowledgeEditor.wikiBrowser.issueAttention') }}</t-tag>
                                  </div>
                                  <div class="wiki-issue-popup-desc">
                                    {{ issue.description }}
                                  </div>
                                  <div class="wiki-issue-popup-meta">
                                    <span class="wiki-issue-popup-reporter">
                                      {{ issue.reported_by === 'wiki-researcher-agent' ?
                                        $t('knowledgeEditor.wikiBrowser.issueAiLinter') :
                                        $t('knowledgeEditor.wikiBrowser.issueReportedBy', {
                                          reporter:
                                            issue.reported_by
                                        }) }}
                                    </span>
                                    <div v-if="props.canEdit" class="wiki-issue-popup-actions">
                                      <AssistantButton :label="$t('knowledgeEditor.wikiBrowser.issueFixSingle')"
                                        @click="triggerFixIssue(issue)" />
                                      <span class="wiki-issue-popup-action"
                                        style="color: var(--td-text-color-placeholder);"
                                        @click="handleIssueIgnore(issue.id)">{{
                                          $t('knowledgeEditor.wikiBrowser.issueIgnore') }}</span>
                                    </div>
                                  </div>
                                </div>
                              </div>
                            </div>
                          </div>
                        </template>
                      </t-popup>
                    </h2>
                    <t-input v-else v-model="editForm.title" class="wiki-edit-field wiki-edit-field--title"
                      :placeholder="$t('knowledgeEditor.wikiBrowser.editTitlePlaceholder')" />
                    <div class="wiki-reader-title-badges wiki-reader-title-badges--secondary">
                      <span v-if="editingPage" class="wiki-badge wiki-badge--editing">
                        {{ $t('knowledgeEditor.wikiBrowser.editingBadge') }}
                      </span>
                      <span class="wiki-badge wiki-badge--type">
                        <t-icon :name="getPageIcon(selectedPage)" />
                        {{ getTypeLabel(selectedPage.page_type) }}
                      </span>
                      <span class="wiki-badge wiki-badge--ver">
                        {{ $t('knowledgeEditor.wikiBrowser.version', { ver: selectedPage.version }) }}
                      </span>
                      <t-tooltip v-if="editSourceVisible(selectedPage.last_edit_source)"
                        :content="editSourceLabel(selectedPage.last_edit_source)">
                        <span class="wiki-badge wiki-badge--source">
                          <t-icon :name="editSourceIcon(selectedPage.last_edit_source)" />
                          {{ editSourceLabel(selectedPage.last_edit_source) }}
                        </span>
                      </t-tooltip>
                      <span v-for="alias in (selectedPage.aliases || [])" :key="alias"
                        class="wiki-badge wiki-badge--alias"
                        :title="`${$t('knowledgeEditor.wikiBrowser.aliases')} ${alias}`">
                        <t-icon name="link" />
                        {{ alias }}
                      </span>
                    </div>
                    <p v-if="!editingPage && selectedPage.summary" class="wiki-reader-lead">{{ selectedPage.summary }}</p>
                    <t-textarea v-if="editingPage" v-model="editForm.summary"
                      class="wiki-edit-field wiki-edit-field--summary" :autosize="{ minRows: 2, maxRows: 4 }"
                      :placeholder="$t('knowledgeEditor.wikiBrowser.editSummaryPlaceholder')" />
                  </div>
                  <div class="wiki-reader-aside">
                    <div class="wiki-reader-actions" role="toolbar"
                      :aria-label="$t('knowledgeEditor.wikiBrowser.pageActions')">
                      <template v-if="editingPage">
                        <t-button theme="primary" size="small" :loading="savingPage" @click="savePageEdit()">
                          {{ $t('common.save') }}
                        </t-button>
                        <t-button variant="text" size="small" :disabled="savingPage" @click="cancelEditPage">
                          {{ $t('common.cancel') }}
                        </t-button>
                      </template>
                      <template v-else>
                        <AssistantActionsButton icon-only :label="$t('assistant.actions.readContent')"
                          :actions="readingAssistantActions" />
                        <t-tooltip v-if="props.canEdit" :content="$t('knowledgeEditor.wikiBrowser.editBtn')"
                          placement="top">
                          <button type="button" class="wiki-action-btn"
                            :aria-label="$t('knowledgeEditor.wikiBrowser.editBtn')" @click="startEditPage">
                            <t-icon name="edit" />
                          </button>
                        </t-tooltip>
                        <t-tooltip :content="$t('knowledgeEditor.wikiBrowser.historyBtn')" placement="top">
                          <button type="button" class="wiki-action-btn"
                            :aria-label="$t('knowledgeEditor.wikiBrowser.historyBtn')" @click="openRevisionDrawer">
                            <t-icon name="history" />
                          </button>
                        </t-tooltip>
                        <t-tooltip :content="$t('knowledgeEditor.wikiBrowser.viewInGraph')" placement="top">
                          <button type="button" class="wiki-action-btn"
                            :aria-label="$t('knowledgeEditor.wikiBrowser.viewInGraph')"
                            @click="emit('view-graph', selectedPage.slug)">
                            <t-icon name="chart-bubble" />
                          </button>
                        </t-tooltip>
                        <t-popconfirm v-if="props.canEdit" theme="danger"
                          :content="$t('knowledgeEditor.wikiBrowser.deletePageConfirm', { title: selectedPage.title })"
                          @confirm="confirmDeletePage">
                          <t-tooltip :content="$t('knowledgeEditor.wikiBrowser.deletePageBtn')" placement="top">
                            <button type="button" class="wiki-action-btn wiki-action-btn--danger"
                              :aria-label="$t('knowledgeEditor.wikiBrowser.deletePageBtn')">
                              <t-icon name="delete" />
                            </button>
                          </t-tooltip>
                        </t-popconfirm>
                      </template>
                    </div>
                    <div v-if="!editingPage" class="wiki-reader-aside-meta">
                      <span class="wiki-reader-aside-meta-item">
                        <t-icon name="time" size="14px" />
                        {{ formatDate(selectedPage.updated_at) }}
                      </span>
                    </div>
                  </div>
                </div>
              </div>

              <!-- Content -->
              <WikiMarkdownBody v-if="!editingPage" :html="renderedContent" :knowledge-base-id="knowledgeBaseId"
                @navigate="navigateToSlug" @preview-image="openImagePreview" />

              <!-- Inline markdown editor (canEdit only). Saves are guarded by
                   the page version captured at edit start; the backend answers
                   409 when someone (or the pipeline) edited in between. -->
              <div v-else class="wiki-page-editor">
                <t-textarea v-model="editForm.content" class="wiki-edit-field wiki-edit-field--content"
                  :autosize="{ minRows: 16, maxRows: 40 }"
                  :placeholder="$t('knowledgeEditor.wikiBrowser.editContentPlaceholder')" />
                <t-alert v-if="editConflictVersion !== null" theme="warning" class="wiki-page-editor-conflict"
                  :message="t('knowledgeEditor.wikiBrowser.editConflictHint', { ver: editConflictVersion })">
                  <template #operation>
                    <span class="wiki-page-editor-conflict-actions">
                      <t-link theme="primary" hover="color" @click="reloadLatestIntoEditor">
                        {{ $t('knowledgeEditor.wikiBrowser.editConflictReload') }}
                      </t-link>
                      <t-link theme="warning" hover="color" @click="overwriteSavePage">
                        {{ $t('knowledgeEditor.wikiBrowser.editConflictOverwrite') }}
                      </t-link>
                    </span>
                  </template>
                </t-alert>
              </div>

              <!-- Page footer: backlinks + sources -->
              <footer v-if="!editingPage && (selectedPage.in_links?.length || parsedSourceRefs.length)"
                class="wiki-reader-footer">
                <div v-if="selectedPage.in_links?.length" class="wiki-reader-footer-row">
                  <span class="wiki-reader-footer-label">{{ $t('knowledgeEditor.wikiBrowser.linkedFrom') }}</span>
                  <span class="wiki-reader-footer-value">
                    <a v-for="link in selectedPage.in_links" :key="'in-' + link" href="#"
                      class="wiki-content-link" @click.prevent="navigateToSlug(link)">
                      {{ slugDisplayName(link) }}
                    </a>
                  </span>
                </div>
                <div v-if="parsedSourceRefs.length" class="wiki-reader-footer-row">
                  <span class="wiki-reader-footer-label">{{ $t('knowledgeEditor.wikiBrowser.sources') }}</span>
                  <span class="wiki-reader-footer-value">
                    <a v-for="ref in parsedSourceRefs" :key="ref.id" href="#" class="wiki-content-link"
                      @click.prevent="emit('open-source-doc', ref.id)">
                      {{ ref.title }}
                    </a>
                  </span>
                </div>
              </footer>
            </template>

            <!-- System view: index overview rendered as markdown. Starts
                 with intro only; an IntersectionObserver-driven sentinel
                 at the bottom auto-appends the next directory section
                 (Summary → Entity → Concept → …) as the user scrolls
                 near the end. [[wiki-link]] clicks inside the rendered
                 body are handled by WikiMarkdownBody just like a
                 regular wiki page. -->
            <template v-else-if="activeSystemView === 'index'">
              <div class="wiki-reader-header">
                <h2 class="wiki-reader-title">{{ $t('knowledgeEditor.wikiBrowser.indexTitle') }}</h2>
                <div class="wiki-reader-meta">
                  <t-tag size="small" theme="default" variant="light-outline">
                    {{ $t('knowledgeEditor.wikiBrowser.indexOverviewTag') }}
                  </t-tag>
                </div>
              </div>
              <WikiEmptyState v-if="indexLoading && !indexMarkdown" class="wiki-reader-empty"
                :title="$t('knowledgeEditor.wikiBrowser.loading')" />
              <template v-else-if="indexMarkdown">
                <WikiMarkdownBody class="wiki-index-body" :html="renderedIndexMarkdown"
                  :knowledge-base-id="knowledgeBaseId" @navigate="navigateToSlug" @preview-image="openImagePreview" />
                <div v-if="indexHasMore" ref="indexSentinelRef" class="wiki-index-sentinel">
                  <span v-if="indexLoading" class="wiki-index-loading">
                    {{ $t('knowledgeEditor.wikiBrowser.loading') }}
                  </span>
                </div>
              </template>
              <WikiEmptyState v-else-if="!indexLoading" class="wiki-reader-empty"
                :title="$t('knowledgeEditor.wikiBrowser.indexEmpty')" />
            </template>

            <!-- No page selected -->
            <WikiEmptyState v-else class="wiki-reader-empty" icon="browse"
              :title="hasContentPages ? $t('knowledgeEditor.wikiBrowser.selectPageHint') : $t('knowledgeEditor.wikiBrowser.emptyTitle')"
              :description="hasContentPages ? '' : $t('knowledgeEditor.wikiBrowser.emptyDesc')" />
          </div>
        </div>
      </div>
    </template>

    <!-- Image Preview -->
    <Teleport to="body">
      <picturePreview v-if="imagePreviewVisible" :reviewImg="imagePreviewVisible" :reviewUrl="imagePreviewUrl"
        @closePreImg="closeImagePreview" />
    </Teleport>

    <!-- Global Issues Drawer -->
    <t-drawer v-model:visible="showGlobalIssuesDrawer" :header="$t('knowledgeEditor.wikiBrowser.globalIssuesTitle')"
      size="480px" :footer="false" class="wiki-global-issues-drawer">
      <div class="wiki-issue-popup-list">
        <div v-for="issue in globalIssues" :key="issue.id" class="wiki-issue-popup-item">
          <div class="wiki-issue-popup-main">
            <div class="wiki-issue-popup-tags">
              <t-tag v-if="issue.issue_type === 'mixed_entities'" theme="warning" variant="light" size="small">{{
                $t('knowledgeEditor.wikiBrowser.issueMixed') }}</t-tag>
              <t-tag v-else-if="issue.issue_type === 'contradictory_facts'" theme="danger" variant="light"
                size="small">{{
                  $t('knowledgeEditor.wikiBrowser.issueConflict') }}</t-tag>
              <t-tag v-else-if="issue.issue_type === 'out_of_date'" theme="default" variant="light" size="small">{{
                $t('knowledgeEditor.wikiBrowser.issueOutdated') }}</t-tag>
              <t-tag v-else theme="primary" variant="light" size="small">{{
                $t('knowledgeEditor.wikiBrowser.issueAttention')
              }}</t-tag>
            </div>
            <div class="wiki-issue-popup-desc">
              <div style="font-weight: 500; margin-bottom: 4px; color: var(--td-brand-color); cursor: pointer;"
                @click="navigateToSlugAndFix(issue.slug)">
                <t-icon name="link" size="12px" /> {{ $t('knowledgeEditor.wikiBrowser.issuePagePrefix') }}{{
                  slugDisplayName(issue.slug) }}
              </div>
              {{ issue.description }}
            </div>
            <div class="wiki-issue-popup-meta">
              <span class="wiki-issue-popup-reporter">
                {{ issue.reported_by === 'wiki-researcher-agent' ? $t('knowledgeEditor.wikiBrowser.issueAiLinter') :
                  $t('knowledgeEditor.wikiBrowser.issueReportedBy', { reporter: issue.reported_by }) }}
              </span>
              <div class="wiki-issue-popup-actions">
                <span class="wiki-issue-popup-action" @click="navigateToSlugAndFix(issue.slug)"
                  style="font-weight: 500;">
                  <t-icon name="arrow-right-circle" style="margin-right: 4px;" />{{
                    $t('knowledgeEditor.wikiBrowser.issueGoFix') }}
                </span>
                <span class="wiki-issue-popup-action" style="color: var(--td-text-color-placeholder);"
                  @click="handleGlobalIssueIgnore(issue.id)">{{ $t('knowledgeEditor.wikiBrowser.issueIgnore') }}</span>
              </div>
            </div>
          </div>
        </div>
        <div v-if="globalIssues.length === 0"
          style="padding: 40px; text-align: center; color: var(--td-text-color-placeholder);">
          {{ $t('knowledgeEditor.wikiBrowser.globalIssuesEmpty') }}
        </div>
      </div>
    </t-drawer>

    <!-- Revision history drawer -->
    <WikiRevisionDrawer v-model:visible="showRevisionDrawer" :kb-id="props.knowledgeBaseId"
      :slug="selectedPage?.slug || ''" :current-page="selectedPage" :can-edit="props.canEdit"
      @reverted="onPageReverted" />

    <!-- Create page dialog -->
    <t-dialog v-model:visible="showCreatePageDialog" :header="$t('knowledgeEditor.wikiBrowser.newPageTitle')"
      :confirm-btn="{ content: $t('common.confirm'), loading: creatingPage }" :cancel-btn="$t('common.cancel')"
      width="520px" @confirm="submitCreatePage">
      <div class="wiki-create-page-form">
        <div class="wiki-create-page-field">
          <label>{{ $t('knowledgeEditor.wikiBrowser.newPageTitleLabel') }}</label>
          <t-input v-model="createPageForm.title"
            :placeholder="$t('knowledgeEditor.wikiBrowser.newPageTitlePlaceholder')" @input="syncCreatePageSlug" />
        </div>
        <div class="wiki-create-page-field">
          <label>{{ $t('knowledgeEditor.wikiBrowser.newPageSlugLabel') }}</label>
          <t-input v-model="createPageForm.slug"
            :placeholder="$t('knowledgeEditor.wikiBrowser.newPageSlugPlaceholder')"
            @input="createPageSlugTouched = true" />
          <div class="wiki-create-page-hint">{{ $t('knowledgeEditor.wikiBrowser.newPageSlugHint') }}</div>
        </div>
        <div class="wiki-create-page-field">
          <label>{{ $t('knowledgeEditor.wikiBrowser.newPageTypeLabel') }}</label>
          <t-select v-model="createPageForm.pageType">
            <t-option value="concept" :label="$t('knowledgeEditor.wikiBrowser.filterConcept')" />
            <t-option value="entity" :label="$t('knowledgeEditor.wikiBrowser.filterEntity')" />
            <t-option value="synthesis" :label="$t('knowledgeEditor.wikiBrowser.filterSynthesis')" />
            <t-option value="comparison" :label="$t('knowledgeEditor.wikiBrowser.filterComparison')" />
          </t-select>
        </div>
        <div class="wiki-create-page-field">
          <label>{{ $t('knowledgeEditor.wikiBrowser.newPageContentLabel') }}</label>
          <t-textarea v-model="createPageForm.content" :autosize="{ minRows: 6, maxRows: 16 }"
            :placeholder="$t('knowledgeEditor.wikiBrowser.editContentPlaceholder')" />
        </div>
      </div>
    </t-dialog>
  </div>
</template>

<script setup lang="ts">
import { useAssistantDataChange } from '@/utils/assistantDataChange'
import { ref, computed, reactive, onMounted, onUnmounted, watch, nextTick } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { marked, Renderer, type Tokens } from 'marked'
import { ensureLiteralSingleTildeOnGlobalMarked } from '@/utils/markedLiteralTilde'
import { MessagePlugin } from 'tdesign-vue-next'
import WikiDocumentRecovery from './WikiDocumentRecovery.vue'
import WikiSidebar from './WikiSidebar.vue'
import { sanitizeMarkdownHTML } from '@/utils/security'
import WikiMarkdownBody from './WikiMarkdownBody.vue'
import WikiEmptyState from './WikiEmptyState.vue'
import picturePreview from '@/components/picture-preview.vue'
import WikiRevisionDrawer from './WikiRevisionDrawer.vue'
import { resolveWikiBacklinkTitle } from './wikiBacklinkTitles'
import { createWikiMarkdownRenderer } from './wikiMermaid'
import WikiGraphView from './WikiGraphView.vue'
import { formatDate, getPageIcon, wikiPageTypeLabel } from './wikiPageTypes'
import { getKnowledgeDetails } from '@/api/knowledge-base'
import { useAssistantStore } from '@/stores/assistant'
import AssistantButton from '@/components/assistant/AssistantButton.vue'
import AssistantActionsButton from '@/components/assistant/AssistantActionsButton.vue'
import { useAssistantPageContext } from '@/composables/useAssistantPageContext'
import {
  createWikiPage,
  updateWikiPage,
  deleteWikiPage,
  getWikiPage,
  getWikiIndex,
  getWikiStats,
  listWikiIssues,
  updateWikiIssueStatus,
  type WikiPage,
  type WikiStats,
  type WikiPageIssue,
  type WikiIndexGroup,
  type WikiIndexEntryDTO,
} from '@/api/wiki'

const route = useRoute()
const assistant = useAssistantStore()

ensureLiteralSingleTildeOnGlobalMarked()

class WikiRenderer extends Renderer {
  override link(token: Tokens.Link): string {
    // Wiki pages have no source directory to resolve a sibling Markdown file against.
    if (/^(?![a-z][a-z\d+.-]*:|\/)[^?#]*\.md(?:[?#]|$)/i.test(token.href)) {
      return this.parser.parseInline(token.tokens)
    }
    return super.link(token)
  }
}
const wikiRenderer = createWikiMarkdownRenderer(new WikiRenderer())

const { t } = useI18n()

const props = defineProps<{
  knowledgeBaseId: string
  view?: 'browser' | 'graph'
  // canEdit 由父组件 KnowledgeBase.vue 透传（与 canEdit computed 同源）。
  // 控制 AutoFix / FixIssue / IgnoreIssue 三个写操作按钮的可见性，
  // 对应后端 g.OwnedWikiKBOrAdmin() 守卫（KB creator OR Admin+ OR
  // org-share editor）。父组件没传时按 false 兜底，避免漏 gate。
  canEdit?: boolean
}>()

const emit = defineEmits<{
  (e: 'open-source-doc', knowledgeId: string): void
  (e: 'status-change', payload: { pendingTasks: number; isActive: boolean; pendingIssues: number }): void
  (e: 'view-graph', slug: string): void
}>()

const sidebar = ref<InstanceType<typeof WikiSidebar> | null>(null)
const hasContentPages = computed(() => sidebar.value?.hasContentPages ?? false)
const selectedPage = ref<WikiPage | null>(null)

// Index view state. The reader renders an incrementally-built markdown
// string rather than a structured list — opening the view loads intro
// only, and "Load more" appends one directory section at a time in a
// fixed order (Summary → Entity → Concept → Synthesis → Comparison).
// Once the last section exhausts its pages, indexHasMore flips off.
//
// We deliberately avoid keeping a parallel structured list + a parallel
// markdown buffer; the markdown is the single source of truth the reader
// renders, and [[wiki-link]] clicks flow through the same
// WikiMarkdownBody as regular page bodies.
const indexMarkdown = ref('')
const indexLoading = ref(false)
const indexAvailable = ref(false)
// Per-section pagination cursor. Empty string = not yet loaded; empty
// cursor AFTER a load = that section is exhausted. `indexSectionIdx`
// tracks which section in INDEX_SECTION_ORDER is "next to load" — we
// advance to the following section only when the current one runs out.
const indexSections = ref<Record<string, { loaded: boolean; cursor: string; total: number }>>({})
const indexSectionIdx = ref(0)
const indexSentinelRef = ref<HTMLElement | null>(null)
let indexObserver: IntersectionObserver | null = null

// Order matters: Summary first (these are the document-level pages the
// user most often wants to see), then the LLM-derived ones. Matches the
// plan's "intro then Summary → Entity → Concept → …" progression.
const INDEX_SECTION_ORDER = [
  'summary',
  'entity',
  'concept',
  'synthesis',
  'comparison',
] as const
// activeSystemView lets the reader toggle between a regular wiki page and the
// virtual index overview. Entering the index clears the selected page, and
// picking a page clears the system view flag.
const activeSystemView = ref<'' | 'index'>('')

const pageIssues = ref<WikiPageIssue[]>([])
const readingAssistantActions = computed(() => {
  const source = JSON.stringify({ knowledge_base_id: props.knowledgeBaseId, wiki_slug: selectedPage.value?.slug });
  return [
    { key: 'summary', label: t('assistant.actions.readSummary'), query: t('assistant.prompts.readSummary', { source }) },
    { key: 'steps', label: t('assistant.actions.readSteps'), query: t('assistant.prompts.readSteps', { source }) },
    { key: 'faq', label: t('assistant.actions.extractFaq'), query: t('assistant.prompts.extractFaq', { source }) },
  ];
})
const showIssuesBox = ref(false)
useAssistantPageContext(() => {
  const page = selectedPage.value
  if (!page) return null
  return {
    page: 'wiki',
    knowledgeBaseId: props.knowledgeBaseId,
    wikiSlug: page.slug,
    wikiTitle: page.title,
    wikiIssueIds: pageIssues.value.map(issue => issue.id),
  }
})
const showGlobalIssuesDrawer = ref(false)
const globalIssues = ref<WikiPageIssue[]>([])
const recoveryPanel = ref<InstanceType<typeof WikiDocumentRecovery> | null>(null)
const stats = ref<WikiStats | null>(null)
const graphView = ref<InstanceType<typeof WikiGraphView> | null>(null)

async function loadGlobalIssues() {
  try {
    const res = await listWikiIssues(props.knowledgeBaseId, '', 'pending')
    globalIssues.value = (res as any).data || res as any || []
  } catch (e) {
    console.error('Failed to load global wiki issues:', e)
    globalIssues.value = []
  }
}

watch(showGlobalIssuesDrawer, (val) => {
  if (val) void loadGlobalIssues()
})

async function navigateToSlugAndFix(slug: string) {
  showGlobalIssuesDrawer.value = false
  if (props.view === 'graph') {
    void graphView.value?.selectPage(slug)
  } else {
    await navigateToSlug(slug)
    showIssuesBox.value = true
  }
}

async function handleGlobalIssueIgnore(issueId: string) {
  try {
    await updateWikiIssueStatus(props.knowledgeBaseId, issueId, 'ignored')
    // Refresh list
    const res = await listWikiIssues(props.knowledgeBaseId, '', 'pending')
    globalIssues.value = (res as any).data || res as any || []
    loadStats()
  } catch (e) {
    console.error('Failed to update issue status:', e)
  }
}

const navHistory = ref<WikiPage[]>([])
// navFromSystemView remembers that the user was viewing the Index when they
// clicked into a slug, so goBack can restore it
// once the page-level history stack is empty. We keep this parallel to
// navHistory rather than widening its element type — navHistory is
// consumed everywhere as `WikiPage[]` and that contract stays cleaner
// if the system-view sentinel lives in its own ref.
const navFromSystemView = ref<'' | 'index'>('')

// Pipeline ingest stores source_refs as bare knowledge IDs (see wiki_ingest_batch)
// so filenames do not leak into LLM citation strings. Resolve titles for display.
const sourceRefTitleCache = reactive<Record<string, string>>({})
let sourceRefTitleRequestSeq = 0

function parseSourceRefEntry(ref: string): { id: string; title: string } {
  const pipeIdx = ref.indexOf('|')
  if (pipeIdx > 0) {
    return { id: ref.substring(0, pipeIdx), title: ref.substring(pipeIdx + 1) }
  }
  const cached = sourceRefTitleCache[ref]
  if (cached) {
    return { id: ref, title: cached }
  }
  return {
    id: ref,
    title: ref.length > 20 ? ref.substring(0, 8) + '...' : ref,
  }
}

const parsedSourceRefs = computed(() => {
  if (!selectedPage.value?.source_refs?.length) return []
  return selectedPage.value.source_refs.map(parseSourceRefEntry)
})

async function hydrateSourceRefTitles(refs: string[]) {
  const ids = refs.filter((ref) => ref.indexOf('|') < 0 && !sourceRefTitleCache[ref])
  if (!ids.length) return
  const seq = ++sourceRefTitleRequestSeq
  for (const id of ids) {
    try {
      const res = await getKnowledgeDetails(id)
      if (seq !== sourceRefTitleRequestSeq) return
      const data = (res as any)?.data ?? res
      const title = data?.title || data?.file_name || data?.fileName
      if (title) sourceRefTitleCache[id] = title
    } catch {
      // Keep truncated-ID fallback when the doc was deleted or is inaccessible.
    }
  }
}

watch(
  () => selectedPage.value?.source_refs,
  (refs) => {
    if (refs?.length) hydrateSourceRefTitles(refs)
  },
  { immediate: true },
)

const imagePreviewVisible = ref(false)
const imagePreviewUrl = ref('')

function openImagePreview(url: string) {
  imagePreviewUrl.value = url
  imagePreviewVisible.value = true
}

function closeImagePreview() {
  imagePreviewVisible.value = false
  imagePreviewUrl.value = ''
}

function renderMarkdown(content: string): string {
  // Pre-process wiki links [[slug|name]] to custom HTML tags
  let preprocessed = content.replace(/\[\[([^\]]+)\]\]/g, (_, inner: string) => {
    const pipeIdx = inner.indexOf('|')
    const slug = pipeIdx > 0 ? inner.substring(0, pipeIdx).trim() : inner.trim()
    const display = pipeIdx > 0 ? inner.substring(pipeIdx + 1).trim() : slugDisplayName(slug)
    return `<a href="#" class="wiki-content-link" data-slug="${slug}">${display}</a>`
  })

  const html = marked.parse(preprocessed, { breaks: true, async: false, renderer: wikiRenderer }) as string
  return sanitizeMarkdownHTML(html)
}

const getTypeLabel = (type: string) => wikiPageTypeLabel(type, t)

const renderedContent = computed(() => {
  if (!selectedPage.value) return ''
  const body = stripDuplicateLeadingTitle(selectedPage.value.content || '', selectedPage.value.title)
  return renderMarkdown(body)
})

function stripDuplicateLeadingTitle(content: string, title: string): string {
  if (!content || !title) return content
  const lines = content.split('\n')
  let i = 0
  while (i < lines.length && lines[i].trim() === '') i++
  if (i >= lines.length) return content
  const headingMatch = lines[i].match(/^#\s+(.+?)\s*$/)
  if (!headingMatch) return content
  const heading = headingMatch[1].trim()
  const pageTitle = title.trim()
  if (heading !== pageTitle && heading.toLowerCase() !== pageTitle.toLowerCase()) return content
  i++
  while (i < lines.length && lines[i].trim() === '') i++
  return lines.slice(i).join('\n')
}

// Label shown next to the back arrow on page headers. Prefers the
// nearest page-history entry when available so the user sees where
// they'll land; falls back to the Index label when the current
// page was opened directly from a system view.
const backLabel = computed(() => {
  if (navHistory.value.length > 0) {
    return navHistory.value[navHistory.value.length - 1].title
  }
  if (navFromSystemView.value === 'index') {
    return t('knowledgeEditor.wikiBrowser.indexTitle')
  }
  return ''
})

// Rendered markdown for the incremental index view. Re-runs every time
// indexMarkdown grows (initial intro load or a loadMore section append).
const renderedIndexMarkdown = computed(() => {
  if (!indexMarkdown.value) return ''
  return renderMarkdown(indexMarkdown.value)
})

// True while another section or page is available to load. Starts true
// after the first fetch (intro only loaded, sections untouched), becomes
// false once the last section in INDEX_SECTION_ORDER is exhausted.
const indexHasMore = computed(() => {
  if (!indexAvailable.value) return false
  if (indexSectionIdx.value >= INDEX_SECTION_ORDER.length) return false
  return true
})

// loadIndex probes the wiki index so the sidebar knows to show the pinned
// Index entry. We ask the backend for intro only (zero
// group types) — a bounded response regardless of KB size. Sections are
// fetched lazily after the user actually opens the Index view; see
// loadMoreIndexSection.
// stripLegacyIndexDirectory removes the inline "## Summary (N)\n[[...]]
// ..." directory listing from a legacy index row. Old wiki_pages rows
// stored "intro + directory markdown" in content; after the refactor
// intro is the whole payload, but pre-existing KBs still carry the
// directory until the next ingest batch rewrites it (see
// wikiIngestService.rebuildIndexPage). We don't want the stale
// directory to show up in the reader alongside the new live-fetched
// sections, so we clip everything from the first `\n## ` heading on.
function stripLegacyIndexDirectory(intro: string): string {
  if (!intro) return ''
  const idx = intro.indexOf('\n## ')
  if (idx < 0) return intro.trim()
  return intro.slice(0, idx).trim()
}

async function loadIndex() {
  try {
    // We only need intro on the initial probe — the directory groups
    // are fetched lazily once the user opens the Index view. Passing
    // an unknown type filter yields a cheap single count(*) + 0 rows
    // on the backend instead of scanning every directory group, and
    // the frontend discards the resulting empty group unconditionally.
    const idxRes = await getWikiIndex(props.knowledgeBaseId, { types: ['__intro_only__'], limit: 1 })
    const body: any = (idxRes as any).data || (idxRes as any)
    const intro: string = body?.intro || ''
    const cleanIntro = stripLegacyIndexDirectory(intro)
    indexMarkdown.value = cleanIntro ? cleanIntro + '\n' : ''
    indexAvailable.value = true
    indexSections.value = {}
    indexSectionIdx.value = 0
  } catch (e) {
    console.error('Failed to load wiki index:', e)
  }
}

// openIndexView switches the reader into the markdown-rendered index
// overview. Re-uses the intro already fetched during loadPages(); only
// re-fetches on first ever open or if a prior attempt failed.
async function openIndexView() {
  selectedPage.value = null
  activeSystemView.value = 'index'
  if (!indexMarkdown.value) {
    indexLoading.value = true
    try {
      await loadIndex()
    } finally {
      indexLoading.value = false
    }
  }
  // Observer is mounted/unmounted from a watch on activeSystemView
  // + indexSentinelRef below, so nothing else to do here — entering
  // the view is a render-time concern.
}

function appendIndexDirectoryLines(items: WikiIndexEntryDTO[]): string {
  let out = ''
  const emittedDirs = new Set<string>()
  for (const entry of items) {
    const path = (Array.isArray(entry.category_path) ? entry.category_path : [])
      .map(part => String(part || '').trim())
      .filter(Boolean)
    for (let i = 0; i < path.length; i++) {
      const parts = path.slice(0, i + 1)
      const key = parts.join('/')
      if (emittedDirs.has(key)) continue
      emittedDirs.add(key)
      out += `${'  '.repeat(i)}**${path[i]}**\n`
    }
    const display = entry.title || entry.slug
    const indent = '  '.repeat(path.length)
    if (entry.summary) {
      out += `${indent}[[${entry.slug}|${display}]] — ${entry.summary}\n`
    } else {
      out += `${indent}[[${entry.slug}|${display}]]\n`
    }
  }
  return out
}

// loadMoreIndexSection advances the directory one step forward. The
// order is fixed (Summary → Entity → Concept → …); within a section we
// paginate with the backend's cursor, and only move to the next section
// when the current one is exhausted. Each call produces one network
// round trip that appends a markdown block to indexMarkdown.
//
// Rendering is append-only markdown rather than a structured list so
// the viewer feels like a regular wiki page — [[wiki-link]] clicks flow
// through WikiMarkdownBody just like every other page body. Entries
// are rendered as plain lines (not list items) so the reader doesn't
// carry list bullets next to every link.
async function loadMoreIndexSection() {
  if (indexLoading.value) return
  if (indexSectionIdx.value >= INDEX_SECTION_ORDER.length) return

  const type = INDEX_SECTION_ORDER[indexSectionIdx.value]
  const state = indexSections.value[type] || { loaded: false, cursor: '', total: 0 }
  const isFirstChunkOfSection = !state.loaded

  indexLoading.value = true
  try {
    const res = await getWikiIndex(props.knowledgeBaseId, {
      types: [type],
      limit: 50,
      cursor: isFirstChunkOfSection ? undefined : state.cursor || undefined,
    })
    const body: any = (res as any).data || (res as any)
    const group = (body?.groups || []).find((g: WikiIndexGroup) => g.type === type)

    const items: WikiIndexEntryDTO[] = group?.items || []
    const total: number = group?.total || 0
    const nextCursor: string = group?.next_cursor || ''

    // Only emit a section heading the first time we see entries for a
    // type. An empty section is skipped entirely so the reader doesn't
    // see "## Entity (0)" for a KB with no entities.
    let appended = ''
    if (isFirstChunkOfSection && items.length > 0) {
      const label = getTypeLabel(type)
      appended += `\n## ${label} (${total})\n\n`
    }
    appended += appendIndexDirectoryLines(items)
    if (appended) {
      indexMarkdown.value = indexMarkdown.value + appended
    }

    indexSections.value[type] = {
      loaded: true,
      cursor: nextCursor,
      total,
    }

    // Advance to the next section when this one has no more pages.
    // When the section is flat-out empty (total === 0), skip the
    // heading entirely and move on without emitting any markdown.
    if (!nextCursor) {
      indexSectionIdx.value += 1
    }
  } catch (e) {
    console.error(`Failed to load more index entries for ${INDEX_SECTION_ORDER[indexSectionIdx.value]}:`, e)
  } finally {
    indexLoading.value = false
  }

  // IntersectionObserver does NOT re-fire while the target stays
  // continuously intersecting. On small KBs (say a wiki with only
  // 3 summary pages and no entities / concepts) the sentinel sits
  // inside the viewport from the moment we finish the first section,
  // so without this nudge the remaining sections would never load.
  //
  // After every append we yield a tick (so the DOM reflows and the
  // sentinel's new rect is valid) then re-check: if it's still in
  // view and we have more to load, recurse. The recursion bottoms
  // out when either hasMore turns off or the sentinel is pushed
  // below the fold by the accumulated entries.
  await nextTick()
  if (indexHasMore.value && sentinelInView()) {
    loadMoreIndexSection()
  }
}

// sentinelInView reports whether the load sentinel's rect currently
// overlaps the viewport (± the same 200px cushion the observer uses),
// so after loading a section we know whether to drain another round
// even though the observer itself won't fire again while the target
// stays visible.
function sentinelInView(): boolean {
  const el = indexSentinelRef.value
  if (!el) return false
  const rect = el.getBoundingClientRect()
  const vh = window.innerHeight || document.documentElement.clientHeight
  // 200px margin matches the observer's rootMargin so the drain
  // threshold and the scroll-triggered threshold stay consistent.
  return rect.top < vh + 200 && rect.bottom > -200
}

// Mount/unmount the IntersectionObserver around the Index sentinel.
// We use rootMargin to pre-load when the user scrolls within ~200px
// of the sentinel, which hides the network round-trip behind the
// scroll motion.
watch([indexSentinelRef, () => activeSystemView.value], async ([el, view]) => {
  if (indexObserver) {
    indexObserver.disconnect()
    indexObserver = null
  }
  if (view !== 'index' || !el) return
  indexObserver = new IntersectionObserver((entries) => {
    for (const entry of entries) {
      if (entry.isIntersecting && indexHasMore.value && !indexLoading.value) {
        loadMoreIndexSection()
      }
    }
  }, { rootMargin: '200px' })
  indexObserver.observe(el)
})

onUnmounted(() => {
  if (indexObserver) {
    indexObserver.disconnect()
    indexObserver = null
  }
})

async function loadPages() {
  await Promise.all([loadIndex(), sidebar.value?.reload()])
  if (selectedPage.value || activeSystemView.value) return
  const slug = route.query.slug
  if (typeof slug === 'string' && slug) {
    void navigateToSlug(slug)
  } else if (indexAvailable.value) {
    void openIndexView()
  }
}
let statsTimer: ReturnType<typeof setInterval> | null = null

async function loadStats() {
  try {
    const res = await getWikiStats(props.knowledgeBaseId)
    stats.value = (res as any).data || res as any
    void recoveryPanel.value?.refresh(!!statsTimer && !stats.value?.pending_tasks && !stats.value?.is_active)

    // Notify parent so it can reflect wiki status (e.g. indexing badge in the breadcrumb)
    if (stats.value) {
      emit('status-change', {
        pendingTasks: stats.value.pending_tasks || 0,
        isActive: !!stats.value.is_active,
        pendingIssues: stats.value.pending_issues || 0,
      })
    }

    // Poll if there are pending tasks or wiki ingest is active
    if (stats.value && (stats.value.pending_tasks > 0 || stats.value.is_active)) {
      if (!statsTimer) {
        statsTimer = setInterval(() => {
          loadStats()
        }, 5000)
      }
    } else if (statsTimer) {
      // If completed, clear timer and reload pages once to get new content
      clearInterval(statsTimer)
      statsTimer = null
      loadPages()
      // Also refresh the currently opened page (right panel) so users see updated content
      refreshSelectedPage()
      // If currently viewing the graph, reload it as well so new nodes/edges show up
      if (props.view === 'graph') {
        void graphView.value?.reload()
      }
    }
  } catch (e) { /* ignore */ }
}

// --- Manual page editing / version management ---------------------------

const editingPage = ref(false)
const savingPage = ref(false)
const editForm = ref({ title: '', summary: '', content: '' })
// Version the user started editing from — the optimistic-lock guard sent
// with the save. 409 → someone (or the pipeline) edited in between.
const editBaseVersion = ref(0)
const editConflictVersion = ref<number | null>(null)

const showRevisionDrawer = ref(false)

const showCreatePageDialog = ref(false)
const creatingPage = ref(false)
const createPageForm = ref({ title: '', slug: '', pageType: 'concept', content: '' })
const createPageSlugTouched = ref(false)

// Navigating to another page (or view) silently drops an in-progress edit;
// the editor is inline, so a route-level guard would be overkill here.
watch(() => selectedPage.value?.slug, () => {
  editingPage.value = false
  editConflictVersion.value = null
})

function startEditPage() {
  if (!selectedPage.value) return
  editForm.value = {
    title: selectedPage.value.title,
    summary: selectedPage.value.summary || '',
    content: selectedPage.value.content || '',
  }
  editBaseVersion.value = selectedPage.value.version
  editConflictVersion.value = null
  editingPage.value = true
}

function cancelEditPage() {
  editingPage.value = false
  editConflictVersion.value = null
}

async function savePageEdit(versionOverride?: number) {
  if (!selectedPage.value) return
  const slug = selectedPage.value.slug
  savingPage.value = true
  try {
    const res = await updateWikiPage(props.knowledgeBaseId, slug, {
      title: editForm.value.title,
      summary: editForm.value.summary,
      content: editForm.value.content,
      version: versionOverride ?? editBaseVersion.value,
    })
    const updated = ((res as any).data || res) as WikiPage
    // Updates omit the display-only titles; retain the current detail map.
    selectedPage.value = { ...selectedPage.value, ...updated }
    editingPage.value = false
    editConflictVersion.value = null
    sidebar.value?.updatePageTitle(slug, updated.title)
    MessagePlugin.success(t('knowledgeEditor.wikiBrowser.editSaveSuccess'))
  } catch (e: any) {
    // The request interceptor rejects with a flattened { status, message,
    // ...body } object, so the conflict payload sits on `e` directly.
    if (e?.status === 409) {
      editConflictVersion.value = e?.current_version ?? 0
    } else {
      MessagePlugin.error(e?.message || t('knowledgeEditor.wikiBrowser.editSaveFailed'))
    }
  } finally {
    savingPage.value = false
  }
}

// overwriteSavePage resolves an edit conflict by re-saving on top of the
// server's current version (last write wins, but the loser's version stays
// in the revision history, so nothing is destroyed).
async function overwriteSavePage() {
  if (!selectedPage.value) return
  try {
    const res = await getWikiPage(props.knowledgeBaseId, selectedPage.value.slug)
    const latest = ((res as any).data || res) as WikiPage
    await savePageEdit(latest.version)
  } catch (e) {
    console.error('Failed to fetch latest version for overwrite save:', e)
    MessagePlugin.error(t('knowledgeEditor.wikiBrowser.editSaveFailed'))
  }
}

// reloadLatestIntoEditor resolves an edit conflict by discarding the local
// draft and re-opening the editor on the server's current content.
async function reloadLatestIntoEditor() {
  await refreshSelectedPage()
  startEditPage()
}

async function confirmDeletePage() {
  if (!selectedPage.value) return
  const slug = selectedPage.value.slug
  try {
    await deleteWikiPage(props.knowledgeBaseId, slug)
    MessagePlugin.success(t('knowledgeEditor.wikiBrowser.deletePageSuccess'))
    selectedPage.value = null
    editingPage.value = false
    loadPages()
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('knowledgeEditor.wikiBrowser.deletePageFailed'))
  }
}

function openRevisionDrawer() {
  if (!selectedPage.value) return
  showRevisionDrawer.value = true
}

function onPageReverted(page: WikiPage) {
  selectedPage.value = page
  editingPage.value = false
  sidebar.value?.updatePageTitle(page.slug, page.title)
}

function openCreatePageDialog() {
  createPageForm.value = { title: '', slug: '', pageType: 'concept', content: '' }
  createPageSlugTouched.value = false
  showCreatePageDialog.value = true
}

// syncCreatePageSlug derives "<type>/<slugified-title>" while the user has
// not touched the slug field themselves. Only ASCII-ish titles produce a
// usable slug automatically; otherwise the user types one.
function syncCreatePageSlug() {
  if (createPageSlugTouched.value) return
  const base = createPageForm.value.title
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9\s_-]/g, '')
    .replace(/\s+/g, '-')
    .replace(/-{2,}/g, '-')
    .replace(/^-|-$/g, '')
  createPageForm.value.slug = base ? `${createPageForm.value.pageType}/${base}` : ''
}

async function submitCreatePage() {
  const title = createPageForm.value.title.trim()
  const slug = createPageForm.value.slug.trim().replace(/^\/+|\/+$/g, '')
  if (!title || !slug) {
    MessagePlugin.warning(t('knowledgeEditor.wikiBrowser.newPageMissingFields'))
    return
  }
  if (!/^[\p{L}\p{N}][\p{L}\p{N}\s_\-/]*$/u.test(slug)) {
    MessagePlugin.warning(t('knowledgeEditor.wikiBrowser.newPageSlugHint'))
    return
  }
  creatingPage.value = true
  try {
    await createWikiPage(props.knowledgeBaseId, {
      slug,
      title,
      page_type: createPageForm.value.pageType,
      content: createPageForm.value.content,
    })
    showCreatePageDialog.value = false
    MessagePlugin.success(t('knowledgeEditor.wikiBrowser.newPageSuccess'))
    loadPages()
    navigateToSlug(slug)
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('knowledgeEditor.wikiBrowser.newPageFailed'))
  } finally {
    creatingPage.value = false
  }
}

function editSourceVisible(source?: string): boolean {
  return source === 'user' || source === 'agent' || source === 'revert'
}

function editSourceLabel(source?: string): string {
  switch (source) {
    case 'user':
      return t('knowledgeEditor.wikiBrowser.editSourceUser')
    case 'agent':
      return t('knowledgeEditor.wikiBrowser.editSourceAgent')
    case 'revert':
      return t('knowledgeEditor.wikiBrowser.editSourceRevert')
    default:
      return t('knowledgeEditor.wikiBrowser.editSourcePipeline')
  }
}

function editSourceIcon(source?: string): string {
  switch (source) {
    case 'user':
      return 'user'
    case 'agent':
      return 'tools'
    case 'revert':
      return 'rollback'
    default:
      return 'file-code'
  }
}

function editSourceTheme(source?: string): 'primary' | 'success' | 'warning' | 'default' {
  switch (source) {
    case 'user':
      return 'success'
    case 'agent':
      return 'primary'
    case 'revert':
      return 'warning'
    default:
      return 'default'
  }
}

// Refresh the currently selected page's content without touching navigation history
async function refreshSelectedPage() {
  if (!selectedPage.value) return
  const slug = selectedPage.value.slug
  try {
    const res = await getWikiPage(props.knowledgeBaseId, slug)
    selectedPage.value = (res as any).data || res as any
    await loadPageIssues(slug)
  } catch (e) {
    console.error(`Failed to refresh wiki page ${slug}:`, e)
  }
}

async function loadPageIssues(slug: string) {
  try {
    const res = await listWikiIssues(props.knowledgeBaseId, slug, 'pending')
    pageIssues.value = (res as any).data || res as any || []
    showIssuesBox.value = false
  } catch (e) {
    console.error('Failed to load wiki issues:', e)
    pageIssues.value = []
    showIssuesBox.value = false
  }
}

async function selectPage(page: WikiPage) {
  try {
    if (selectedPage.value && selectedPage.value.id !== page.id) {
      navHistory.value.push(selectedPage.value)
    } else if (!selectedPage.value && activeSystemView.value) {
      // Jumping out of a system view (Index / Log) onto a page.
      // navHistory only holds WikiPages, so we stash the origin
      // system view separately; goBack restores it when the history
      // stack is empty.
      navFromSystemView.value = activeSystemView.value
    }
    activeSystemView.value = ''
    const res = await getWikiPage(props.knowledgeBaseId, page.slug)
    selectedPage.value = (res as any).data || res as any
    await loadPageIssues(page.slug)
  } catch (e) {
    console.error('Failed to load wiki page:', e)
  }
}

async function navigateToSlug(slug: string) {
  try {
    if (selectedPage.value && selectedPage.value.slug !== slug) {
      navHistory.value.push(selectedPage.value)
    } else if (!selectedPage.value && activeSystemView.value) {
      // Clicking a [[slug]] from inside Index / Log — same rationale
      // as selectPage above: record the system-view origin so the
      // reader's back arrow can return to it.
      navFromSystemView.value = activeSystemView.value
    }
    activeSystemView.value = ''
    const res = await getWikiPage(props.knowledgeBaseId, slug)
    selectedPage.value = (res as any).data || res as any
    await loadPageIssues(slug)
  } catch (e) {
    console.error(`Failed to navigate to ${slug}:`, e)
  }
}

function goBack() {
  const prev = navHistory.value.pop()
  if (prev) {
    selectedPage.value = prev
    loadPageIssues(prev.slug)
    return
  }
  // History stack is empty but we remember the page was opened from
  // a system view — restore that instead of leaving the reader empty.
  if (navFromSystemView.value) {
    const view = navFromSystemView.value
    navFromSystemView.value = ''
    selectedPage.value = null
    if (view === 'index') openIndexView()
  }
}

async function handleIssueIgnore(issueId: string) {
  try {
    await updateWikiIssueStatus(props.knowledgeBaseId, issueId, 'ignored')
    if (selectedPage.value) {
      await loadPageIssues(selectedPage.value.slug)
    }
  } catch (e) {
    console.error('Failed to update issue status:', e)
  }
}

function triggerFixIssue(issue: WikiPageIssue) {
  if (!selectedPage.value) return
  showIssuesBox.value = false
  assistant.open({
    query: t('knowledgeEditor.wikiBrowser.issueFixPromptSingle', { description: issue.description }),
    focus: { wikiIssueIds: [issue.id] },
  })
}

function triggerAutoFix() {
  if (!selectedPage.value || pageIssues.value.length === 0) return
  showIssuesBox.value = false
  assistant.open({
    query: t('knowledgeEditor.wikiBrowser.issueFixPromptAll', { count: pageIssues.value.length }),
    focus: { wikiIssueIds: pageIssues.value.map(issue => issue.id) },
  })
}

// The assistant may have rewritten the page or resolved its issues.
watch(() => assistant.visible, (visible, wasVisible) => {
  if (!wasVisible || visible || editingPage.value) return
  void refreshSelectedPage()
  void loadStats()
})

// Convert slug like "entity/acme-corp" to a readable label "acme-corp"
function slugDisplayName(slug: string): string {
  return resolveWikiBacklinkTitle(slug, selectedPage.value?.in_link_titles ?? {}, sidebar.value?.pages ?? [])
}

watch(() => route.query.slug, (newSlug) => {
  if (newSlug && typeof newSlug === 'string') {
    if (!selectedPage.value || selectedPage.value.slug !== newSlug) {
      if (props.view === 'graph') {
        void graphView.value?.selectPage(newSlug)
      } else {
        navigateToSlug(newSlug)
      }
    }
  }
})

useAssistantDataChange((changes) => {
  if (!changes.some(change => change.ids.knowledgeBaseIds.includes(props.knowledgeBaseId))) return
  void loadPages()
  void refreshSelectedPage()
  void loadStats()
  if (showGlobalIssuesDrawer.value) void loadGlobalIssues()
}, { areas: ['wiki'] })

onMounted(() => {
  loadPages()
  loadStats()
})

onUnmounted(() => {
  if (statsTimer) {
    clearInterval(statsTimer)
  }
})
</script>

<style scoped lang="less">
.wiki-browser {
  display: flex;
  height: 100%;
  min-height: 0;
  background: var(--td-bg-color-container);
  // Align list rows with the session sidebar grid (menu.vue).
  --wiki-list-inset-x: 10px;
  --wiki-list-row-radius: 6px;
  --wiki-list-row-min-height: 30px;
}

.wiki-queue-status {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-sm);
  color: var(--td-text-color-secondary);
  font-size: var(--app-text-md);

  .queue-text {
    line-height: 1.2;
  }
}

.wiki-global-issues-status {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 12px;
  background: var(--td-warning-color-light);
  border-radius: var(--app-radius-sm);
  color: var(--td-warning-color-8);
  font-size: var(--app-text-md);
  cursor: pointer;
  transition: filter var(--app-motion-base);

  &:hover {
    filter: brightness(0.95);
  }

  .queue-text {
    line-height: 1.2;
    font-weight: 500;
  }
}

// ── Right Content ──
.wiki-content {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  overflow: hidden;
}

.wiki-reader {
  flex: 1;
  overflow-y: auto;
  padding: 0 24px 16px;
}

.wiki-reader-inner {
  width: 100%;
}

.wiki-reader-header {
  margin-bottom: 24px;
}

.wiki-reader-lead {
  margin: 10px 0 0;
  font-size: var(--app-text-lg);
  line-height: 1.65;
  color: var(--td-text-color-secondary);
}

.wiki-reader-title-block {
  flex: 1;
  min-width: 0;
}

.wiki-reader-aside {
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 8px;
}

.wiki-reader-aside-meta {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 4px;
  max-width: 220px;
}

.wiki-reader-aside-meta-item {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--app-text-sm);
  line-height: 1.4;
  color: var(--td-text-color-placeholder);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.wiki-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: var(--app-radius-xs);
  font-size: var(--app-text-sm);
  line-height: 1.4;
  color: var(--td-text-color-secondary);
  background: var(--td-bg-color-secondarycontainer);

  .t-icon {
    font-size: var(--app-text-md);
    flex-shrink: 0;
  }
}

.wiki-badge--ver {
  font-family: var(--td-font-family-mono);
  font-variant-numeric: tabular-nums;
}

.wiki-badge--editing {
  color: var(--td-warning-color);
  background: var(--td-warning-color-1);
}

.wiki-badge--source {
  cursor: default;
}

.wiki-badge--alias {
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.wiki-nav-bar {
  margin-bottom: 8px;
}

.wiki-nav-back {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
  text-decoration: none;
  padding: 4px 8px;
  margin-left: -8px;
  border-radius: var(--app-radius-xs);
  transition: all var(--app-motion-fast);

  &:hover {
    color: var(--td-brand-color);
    background: var(--td-bg-color-container-hover);
  }
}

.wiki-reader-title-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 20px;
}

.wiki-reader-title {
  margin: 0;
  font-size: 26px;
  font-weight: 600;
  line-height: 1.3;
  color: var(--td-text-color-primary);
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 8px;
}

.wiki-reader-title-text {
  min-width: 0;
}

.wiki-reader-title-badges {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

.wiki-reader-title-badges--secondary {
  margin-top: 8px;
}

.wiki-edit-field {
  width: 100%;

  :deep(.t-input),
  :deep(.t-textarea) {
    border-radius: var(--app-radius-md);
    background: var(--td-bg-color-container);
    transition: border-color var(--app-motion-fast) ease, box-shadow var(--app-motion-fast) ease;
  }

  :deep(.t-input:focus-within),
  :deep(.t-textarea:focus-within) {
    border-color: var(--td-brand-color);
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--td-brand-color) 10%, transparent);
  }
}

.wiki-edit-field--title {
  width: 100%;

  :deep(.t-input__inner) {
    font-size: 22px;
    font-weight: 600;
    line-height: 1.35;
    padding: 10px 12px;
    height: auto;
    min-height: 44px;
  }
}

.wiki-edit-field--summary {
  margin: 10px 0 0;

  :deep(.t-textarea__inner) {
    font-size: var(--app-text-base);
    line-height: 1.6;
    padding: 10px 12px;
    resize: vertical;
  }
}

.wiki-edit-field--content {
  :deep(.t-textarea__inner) {
    font-family: var(--td-font-family-mono);
    font-size: var(--app-text-base);
    line-height: 1.7;
    padding: 12px 14px;
    resize: vertical;
  }
}

.wiki-reader-actions {
  display: flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
}

.wiki-action-btn {
  width: 32px;
  height: 32px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-placeholder);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  cursor: pointer;
  transition: color var(--app-motion-fast) ease;

  .t-icon {
    font-size: var(--app-text-xl);
  }

  &:hover {
    color: var(--td-text-color-primary);
  }

  &.wiki-action-btn--danger:hover {
    color: var(--td-error-color);
  }
}

.wiki-reader-aliases {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  margin: 0 0 8px;
  font-size: var(--app-text-md);
  line-height: 1.4;
}

.wiki-alias-label {
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-md);
  line-height: 1.4;
}

.wiki-alias-tag {
  // Slight vertical nudge so the tag baseline lines up with the label.
  vertical-align: middle;
}

.wiki-reader-meta {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  min-width: 0;
}

.wiki-page-editor {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin-top: 16px;
}

.wiki-page-editor-conflict {
  margin-bottom: 0;
}

.wiki-page-editor-conflict-actions {
  display: inline-flex;
  align-items: center;
  gap: 12px;
}

.wiki-create-page-form {
  display: flex;
  flex-direction: column;
  gap: 14px;

  .wiki-create-page-field {
    display: flex;
    flex-direction: column;
    gap: 6px;

    label {
      font-size: var(--app-text-md);
      color: var(--td-text-color-secondary);
    }
  }

  .wiki-create-page-hint {
    font-size: var(--app-text-sm);
    color: var(--td-text-color-placeholder);
  }
}

.wiki-reader-links {
  padding: 12px 16px;
  background: var(--td-bg-color-secondarycontainer);
  border-radius: var(--app-radius-md);
  margin-bottom: 20px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.wiki-link-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: var(--app-text-md);
}

.wiki-link-label {
  color: var(--td-text-color-secondary);
  font-weight: 500;
  flex-shrink: 0;
}

.wiki-link-tag {
  color: var(--td-brand-color);
  text-decoration: none;
  font-family: var(--app-font-family-mono);
  font-size: var(--app-text-sm);
  padding: 2px 8px;
  background: color-mix(in srgb, var(--td-brand-color) 6%, transparent);
  border-radius: var(--app-radius-xs);
  transition: background var(--app-motion-fast);

  &:hover {
    background: color-mix(in srgb, var(--td-brand-color) 12%, transparent);
  }
}

// Wiki reader styles are for the knowledge-base document surface only.
// Chat answer Markdown styles are centralized in components/css/chat-markdown.less.
.wiki-reader-footer {
  margin-top: 32px;
  padding-top: 18px;
  border-top: 1px solid var(--td-component-stroke);
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.wiki-reader-footer-row {
  display: flex;
  align-items: baseline;
  gap: 16px;
  font-size: var(--app-text-md);
  line-height: 1.65;
}

.wiki-reader-footer-label {
  flex: 0 0 64px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.wiki-reader-footer-value {
  min-width: 0;
  flex: 1;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 20px;
}

.wiki-reader-footer .wiki-content-link {
  color: var(--td-brand-color);
  text-decoration: none;
  border-bottom: 1px dashed var(--td-brand-color);
  cursor: pointer;
  font-weight: 500;

  &:hover {
    border-bottom-style: solid;
    text-decoration: none !important;
  }
}

// ── Index overview (system view) ──
// The index view renders as markdown through the same pipeline as a
// normal wiki page, so it inherits .wiki-reader-body styling automatically.
// We use a sentinel below the body to drive auto-pagination via
// IntersectionObserver — the user never sees a "Load more" button.
.wiki-index-sentinel {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 32px;
  padding: 16px 0 24px;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-md);
}

.wiki-index-loading {
  opacity: 0.7;
}

.graph-issues-badge {
  box-shadow: var(--td-shadow-1);
  opacity: 0.95;
}
// ── Issues Popup ──
.wiki-issue-trigger {
  margin-left: 8px;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: var(--app-text-3xl);
  transition: opacity var(--app-motion-base) ease;

  &:hover {
    opacity: 0.8;
  }
}

.wiki-issue-popup-content {
  display: flex;
  flex-direction: column;
  background: var(--td-bg-color-container);
  border-radius: var(--app-radius-md);
  overflow: hidden;
}

.wiki-issue-popup-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 12px 16px;
  background: var(--td-bg-color-secondarycontainer);
  border-bottom: 1px solid var(--td-component-stroke);
}

.wiki-issue-popup-title {
  display: flex;
  align-items: center;
  font-weight: 500;
  font-size: var(--app-text-base);
  color: var(--td-text-color-primary);

  .wiki-issue-popup-icon {
    color: var(--td-brand-color);
    margin-right: 8px;
    font-size: var(--app-text-xl);
  }
}

.wiki-issue-popup-list {
  display: flex;
  flex-direction: column;
  max-height: 400px;
  overflow-y: auto;
  gap: 12px;
  padding: 8px 12px;
}

.wiki-issue-popup-item {
  display: flex;
  padding: 16px;
  gap: 12px;
  border: 1px solid var(--td-component-border);
  border-radius: var(--app-radius-sm);
  transition: box-shadow var(--app-motion-base) ease, border-color var(--app-motion-base) ease;
  background: var(--td-bg-color-container);

  &:hover {
    border-color: var(--td-brand-color-light);
  }
}

.wiki-issue-popup-main {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.wiki-issue-popup-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.wiki-issue-popup-desc {
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-word;
  max-height: 150px;
  overflow-y: auto;
  padding-right: 4px;
}

/* 优化描述区域的滚动条样式 */
.wiki-issue-popup-desc::-webkit-scrollbar {
  width: 4px;
}

.wiki-issue-popup-desc::-webkit-scrollbar-thumb {
  background: var(--td-scrollbar-color);
  border-radius: var(--app-radius-xs);
}

.wiki-issue-popup-desc::-webkit-scrollbar-track {
  background: transparent;
}

.wiki-issue-popup-meta {
  display: flex;
  align-items: center;
  gap: 16px;
  margin-top: 8px;
  padding-top: 12px;
  border-top: 1px dashed var(--td-component-stroke);
}

.wiki-issue-popup-reporter {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
  flex: 1;
}

.wiki-issue-popup-actions {
  display: flex;
  align-items: center;
  gap: 12px;
}

.wiki-issue-popup-action {
  font-size: var(--app-text-sm);
  color: var(--td-brand-color);
  cursor: pointer;
  transition: opacity var(--app-motion-base) ease;

  &:hover {
    opacity: 0.8;
  }
}
</style>
