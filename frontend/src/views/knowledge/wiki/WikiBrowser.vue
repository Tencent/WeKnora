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

    <template v-if="view !== 'graph'">
      <!-- Left Panel: Page List -->
      <aside class="wiki-sidebar">
        <div class="wiki-sidebar-header">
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
          <t-input v-model="searchQuery" :placeholder="$t('knowledgeEditor.wikiBrowser.searchPlaceholder')" clearable
            @enter="doSearch" @clear="searchResults = null">
            <template #prefixIcon><t-icon name="search" /></template>
          </t-input>
        </div>

        <div class="wiki-page-list" ref="pageListRef">
          <!-- Search mode: flat list of hits, no group chrome. Clearing
               the search snaps back to the bucketed view below. -->
          <template v-if="searchResults !== null">
            <div v-for="page in searchResults" :key="page.id"
              :class="['wiki-page-item', { active: selectedPage?.id === page.id }]" @click="selectPage(page)">
              <div class="wiki-page-item-title">{{ page.title }}</div>
              <div class="wiki-page-item-summary">{{ page.summary }}</div>
              <div class="wiki-page-item-meta">
                <span>{{ formatDate(page.updated_at) }}</span>
              </div>
            </div>
            <WikiEmptyState v-if="searchResults.length === 0 && !loading"
              :description="$t('knowledgeEditor.wikiBrowser.searchNoResults') || '没有找到匹配的页面'" />
          </template>

          <template v-else>
            <!-- Index overview (pinned at top). Rendered lazily from a
                 structured API response — never loads the full directory
                 as markdown. -->
            <div v-if="indexAvailable" :class="['wiki-nav-item', { active: activeSystemView === 'index' }]"
              @click="openIndexView">
              <t-icon name="catalog" class="wiki-nav-icon" />
              <span class="wiki-nav-text">{{ $t('knowledgeEditor.wikiBrowser.indexTitle') }}</span>
            </div>

            <div class="wiki-sidebar-divider" v-if="indexAvailable"></div>

            <!-- Tab bar + tree share one horizontal inset so the "new folder"
                 action lines up with the folder rows below. -->
            <div v-if="visibleTabs.length > 0 || activeGroup" class="wiki-tree-panel">
              <div v-if="visibleTabs.length > 0" class="wiki-tab-bar">
                <div class="wiki-tab-bar-scroll">
                  <div v-for="tab in visibleTabs" :key="tab.type"
                    :class="['wiki-tab', { active: activeTab === tab.type }]" @click="setActiveTab(tab.type)">
                    <span class="wiki-tab-label">{{ tab.label }}</span>
                    <span class="wiki-tab-count">{{ tab.total }}</span>
                  </div>
                </div>
                <div class="wiki-tab-bar-actions">
                  <div class="wiki-view-toggle" role="group"
                    :aria-label="$t('knowledgeEditor.wikiBrowser.viewModeToggle')">
                    <t-tooltip :content="$t('knowledgeEditor.wikiBrowser.viewTree')" placement="top">
                      <button type="button" class="wiki-view-toggle-btn"
                        :class="{ active: sidebarViewMode === 'tree' }" :aria-pressed="sidebarViewMode === 'tree'"
                        :aria-label="$t('knowledgeEditor.wikiBrowser.viewTree')" :disabled="sidebarViewSwitching"
                        @click="switchSidebarViewMode('tree')">
                        <t-icon name="tree-list" />
                      </button>
                    </t-tooltip>
                    <t-tooltip :content="$t('knowledgeEditor.wikiBrowser.viewList')" placement="top">
                      <button type="button" class="wiki-view-toggle-btn"
                        :class="{ active: sidebarViewMode === 'list' }" :aria-pressed="sidebarViewMode === 'list'"
                        :aria-label="$t('knowledgeEditor.wikiBrowser.viewList')" :disabled="sidebarViewSwitching"
                        @click="switchSidebarViewMode('list')">
                        <t-icon name="view-list" />
                      </button>
                    </t-tooltip>
                  </div>
                  <t-tooltip v-if="props.canEdit" :content="$t('knowledgeEditor.wikiBrowser.newRootFolder')" placement="top">
                    <button type="button" class="wiki-tab-bar-action"
                      :disabled="sidebarViewMode !== 'tree' || sidebarViewSwitching || sidebarTabSwitching"
                      :aria-label="$t('knowledgeEditor.wikiBrowser.newRootFolder')"
                      @click.stop="startCreateRootFolder">
                      <t-icon name="folder-add" />
                    </button>
                  </t-tooltip>
                  <t-tooltip v-if="props.canEdit" :content="$t('knowledgeEditor.wikiBrowser.newPageBtn')" placement="top">
                    <button type="button" class="wiki-tab-bar-action"
                      :aria-label="$t('knowledgeEditor.wikiBrowser.newPageBtn')" @click.stop="openCreatePageDialog">
                      <t-icon name="file-add" />
                    </button>
                  </t-tooltip>
                </div>
              </div>

              <!-- Active-tab list -->
              <template v-if="activeGroup && sidebarViewMode === 'tree'">
                <!-- The list container is itself the "move to root" drop target;
                   folder rows stop propagation so their own drop wins. This
                   avoids inserting/removing a drop bar during the drag, which
                   was cancelling the native drag after the first success. -->
                <div ref="treeListRef"
                  :class="['wiki-tree-list', { 'wiki-tree-list--root-drop': dropTargetKey === '__root__' }]"
                  @dragover.prevent="onRootDragOver" @dragleave="onDirectoryDragLeave('__root__')"
                  @drop.prevent="onDropOnDirectory($event, '', [])">
                  <div v-if="creatingRootFolder" class="wiki-directory-item wiki-directory-item--editing"
                    :style="{ '--wiki-tree-depth': 0 }" @click.stop>
                    <input ref="creatingRootFolderInputRef" v-model="creatingRootFolderName"
                      class="wiki-directory-rename-input"
                      :placeholder="$t('knowledgeEditor.wikiBrowser.folderNamePlaceholder')"
                      @keydown.enter="submitCreateRootFolder" @keydown.esc="cancelCreateRootFolder" />
                    <div class="wiki-tree-trailing wiki-folder-inline-actions">
                      <t-button variant="text" theme="default" size="small" class="wiki-folder-action-btn confirm"
                        @click.stop="submitCreateRootFolder">
                        <t-icon name="check" size="16px" />
                      </t-button>
                      <t-button variant="text" theme="default" size="small" class="wiki-folder-action-btn cancel"
                        @click.stop="cancelCreateRootFolder">
                        <t-icon name="close" size="16px" />
                      </t-button>
                    </div>
                  </div>
                  <template v-for="item in activeTreeRows" :key="item.rowKey">
                    <div v-if="item.kind === 'directory'"
                      :class="['wiki-directory-item', { 'wiki-directory-item--drop': dropTargetKey === item.pathKey }]"
                      :style="{ '--wiki-tree-depth': item.depth }" :draggable="editingFolderId !== item.folderId"
                      @click="toggleDirectory(item.pathKey)"
                      @dragstart="onFolderDragStart($event, item.folderId, item.path)" @dragend="onPageDragEnd"
                      @dragover.prevent.stop="onDirectoryDragOver($event, item.pathKey)"
                      @dragleave.stop="onDirectoryDragLeave(item.pathKey)"
                      @drop.prevent.stop="onDropOnDirectory($event, item.folderId, item.path)">
                      <t-icon :name="item.collapsed ? 'chevron-right' : 'chevron-down'" class="wiki-directory-toggle" />
                      <input v-if="editingFolderId === item.folderId" v-model="editingName"
                        class="wiki-directory-rename-input"
                        :placeholder="$t('knowledgeEditor.wikiBrowser.folderNamePlaceholder')" @click.stop
                        @keydown.enter="commitRenameFolder(item.folderId, item.label)" @keydown.esc="cancelRenameFolder"
                        @blur="commitRenameFolder(item.folderId, item.label)" />
                      <template v-else>
                        <span class="wiki-directory-title">{{ item.label }}</span>
                        <div class="wiki-tree-trailing">
                          <span class="wiki-directory-count">{{ item.count }}</span>
                          <WikiFolderActions v-if="item.folderId" :name="item.label" :page-count="item.count"
                            :has-children="item.hasChildren"
                            @create="(name: string) => createFolder(item.folderId, item.path, name)"
                            @rename="() => startRenameFolder(item.folderId, item.label)"
                            @delete="() => deleteFolder(item.folderId)" />
                        </div>
                      </template>
                    </div>
                    <div v-else-if="item.kind === 'load-more'" class="wiki-directory-load-more"
                      :data-loadmore-key="item.rowKey" :style="{ '--wiki-tree-depth': item.depth }"
                      @click="loadPagesForType(item.type, { categoryPath: item.path })">
                      <t-loading v-if="item.loading" size="small" />
                      <template v-else>
                        <t-icon name="chevron-down" />
                        <span>{{ $t('knowledgeEditor.wikiBrowser.loadMoreShort') }}</span>
                      </template>
                    </div>
                    <div v-else
                      :class="['wiki-page-item', 'wiki-page-item--tree', { active: selectedPage?.id === item.page.id }]"
                      :style="{ '--wiki-tree-depth': item.depth }" :title="item.page.title" draggable="true"
                      @click="selectPage(item.page)" @dragstart="onPageDragStart($event, item.page)"
                      @dragend="onPageDragEnd">
                      <t-icon :name="getPageIcon(item.page)"
                        :class="['wiki-page-file-icon', `wiki-page-file-icon--${item.page.page_type}`]" />
                      <span class="wiki-page-item-title">{{ item.page.title }}</span>
                    </div>
                  </template>
                </div>
                <!-- Sentinel: when this hits the viewport, fetch the next
                   page. The tree list itself is intentionally plain DOM:
                   rows are already paged, and avoiding dynamic row
                   measurement keeps expand/collapse visually stable. -->
                <div v-if="activeGroup.hasMore" ref="groupSentinelRef" class="wiki-group-sentinel"
                  :data-type="activeGroup.type"></div>
                <div v-if="activeGroup.loading" class="wiki-group-loading">
                  <t-loading size="small" />
                </div>
              </template>

              <!-- Classic flat list. It owns a separate paged dataset because
                   tree mode requests one directory at a time. -->
              <template v-else-if="activeGroup">
                <RecycleScroller class="wiki-group-scroller" :items="activeFlatPages"
                  :item-size="WIKI_PAGE_ITEM_HEIGHT" key-field="id" :buffer="400" page-mode
                  v-slot="{ item }">
                  <div :class="['wiki-page-item', 'wiki-page-item--list', { active: selectedPage?.id === item.id }]"
                    @click="selectPage(item)">
                    <div class="wiki-page-item-title">{{ item.title }}</div>
                    <div class="wiki-page-item-summary">{{ item.summary }}</div>
                    <div class="wiki-page-item-meta">
                      <span>{{ formatDate(item.updated_at) }}</span>
                    </div>
                  </div>
                </RecycleScroller>
                <div v-if="activeFlatState?.hasMore" ref="groupSentinelRef" class="wiki-group-sentinel"
                  :data-type="activeGroup.type"></div>
                <div v-if="activeFlatState?.loading" class="wiki-group-loading">
                  <t-loading size="small" />
                </div>
              </template>
            </div>

            <!-- Empty state -->
            <WikiEmptyState v-if="!hasContentPages && !loading" icon="file-unknown" icon-size="36px"
              :title="$t('knowledgeEditor.wikiBrowser.emptyTitle')"
              :description="$t('knowledgeEditor.wikiBrowser.emptyDesc')" />
          </template>
        </div>
      </aside>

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

    <!-- In-place move confirmation, anchored at the drop point. Confirming runs
         the actual move API; cancelling discards the staged move. -->
    <teleport to="body">
      <div v-if="pendingMove" class="wiki-move-confirm-mask" @click="cancelPendingMove">
        <div class="wiki-move-confirm anchored-form-popup-card"
          :style="{ left: `${pendingMove.x}px`, top: `${pendingMove.y}px` }" @click.stop>
          <div class="anchored-form-popup-title">
            {{ $t('knowledgeEditor.wikiBrowser.moveConfirmTitle') }}
          </div>
          <div class="anchored-form-popup-body">
            {{ $t('knowledgeEditor.wikiBrowser.moveConfirm', { target: pendingMove.targetLabel }) }}
          </div>
          <div class="anchored-form-popup-footer">
            <t-button variant="outline" @click="cancelPendingMove">
              {{ $t('common.cancel') }}
            </t-button>
            <t-button theme="primary" @click="confirmPendingMove">
              {{ $t('common.confirm') }}
            </t-button>
          </div>
        </div>
      </div>
    </teleport>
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
import { RecycleScroller } from 'vue-virtual-scroller'
import { sanitizeMarkdownHTML } from '@/utils/security'
import WikiMarkdownBody from './WikiMarkdownBody.vue'
import WikiEmptyState from './WikiEmptyState.vue'
import picturePreview from '@/components/picture-preview.vue'
import WikiFolderActions from './WikiFolderActions.vue'
import WikiRevisionDrawer from './WikiRevisionDrawer.vue'
import {
  expandedWikiDirectoryPaths,
  expandWikiDirectoryPath,
} from './wikiDirectoryState'
import { resolveWikiBacklinkTitle } from './wikiBacklinkTitles'
import { createWikiMarkdownRenderer } from './wikiMermaid'
import WikiGraphView from './WikiGraphView.vue'
import { wikiPageTypeLabel } from './wikiPageTypes'
import { getKnowledgeDetails } from '@/api/knowledge-base'
import { useAssistantStore } from '@/stores/assistant'
import AssistantButton from '@/components/assistant/AssistantButton.vue'
import AssistantActionsButton from '@/components/assistant/AssistantActionsButton.vue'
import { useAssistantPageContext } from '@/composables/useAssistantPageContext'
import {
  listWikiPages,
  listWikiFolders,
  createWikiFolder,
  updateWikiFolder,
  deleteWikiFolder,
  moveWikiPage,
  createWikiPage,
  updateWikiPage,
  deleteWikiPage,
  getWikiPage,
  getWikiIndex,
  getWikiStats,
  searchWikiPages,
  listWikiIssues,
  updateWikiIssueStatus,
  type WikiPage,
  type WikiFolderNode,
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

const pages = ref<WikiPage[]>([])
const selectedPage = ref<WikiPage | null>(null)

// Per-type pagination state for the sidebar. 4万-page wikis used to load
// the entire page list into `pages.value` at startup (50 pages of 500 =
// 25k rows of JSON fetched even when the user only wants to glance at
// one type). Instead we now keep one bucket per page_type and lazy-load
// them on demand:
//
//   * Each bucket tracks loaded items, next page cursor, total count
//     (from the backend), and whether a fetch is currently in flight.
//   * Tabs (summary/entity/concept/…) only request their bucket when
//     the user expands that group, and more items are pulled when the
//     virtualized scroller nears the bottom.
//
// `pages.value` is still kept and contains the union of all loaded
// items, purely as a fallback lookup table for `slugDisplayName()` and
// similar "I saw this title somewhere" paths.
interface PageTypeBucket {
  items: WikiPage[]
  nextPage: number   // page cursor for the next fetch, 1-based
  total: number      // KB-wide count reported by the backend for this type
  loading: boolean
  initialized: boolean // true once the first page has been fetched
  categoryPaths: Array<{ path: string[]; count: number }>
  // folderIdByPath maps a materialized folder path ("AI/LLM") to its stable
  // wiki_folders id, populated as folder levels load. Drag-and-drop and the
  // directory rows resolve a folder's id through this map.
  folderIdByPath: Record<string, string>
  categoriesLoading: boolean
  categoriesInitialized: boolean
  // categoryPages tracks the directory-skeleton pagination per parent level,
  // keyed by directoryPathKey(type, parentPath). Each level is paged in on
  // demand so a folder with thousands of siblings doesn't arrive in one shot.
  categoryPages: Record<string, DirectoryCategoryState>
  directoryPages: Record<string, DirectoryPageState>
  flatItems: WikiPage[]
  flatNextPage: number
  flatTotal: number
  flatLoading: boolean
  flatInitialized: boolean
}
interface DirectoryPageState {
  nextPage: number
  total: number
  loading: boolean
  initialized: boolean
}
interface DirectoryCategoryState {
  nextPage: number   // next directory page to fetch, 1-based
  totalPages: number
  loading: boolean
  initialized: boolean
}
type WikiTreeRow =
  | { kind: 'directory'; rowKey: string; pathKey: string; folderId: string; path: string[]; label: string; depth: number; count: number; hasChildren: boolean; collapsed: boolean }
  | { kind: 'load-more'; rowKey: string; type: string; path: string[]; depth: number; loading: boolean }
  | { kind: 'page'; rowKey: string; page: WikiPage; depth: number }
interface WikiTreeDirectory {
  label: string
  path: string[]
  dirs: Map<string, WikiTreeDirectory>
  pages: WikiPage[]
  count: number
}
const pagesByType = ref<Record<string, PageTypeBucket>>({})
const collapsedDirectories = ref<Set<string>>(new Set())
const touchedDirectories = ref<Set<string>>(new Set())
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

// When the user types into the search box we leave pagination mode and
// show a flat result list instead. Bucketed state is preserved behind
// the scenes so clearing the query can snap back without re-fetching.
const searchResults = ref<WikiPage[] | null>(null)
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
const searchQuery = ref('')
const loading = ref(false)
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

// typeOrder drives the order of groups in the sidebar. Keep in sync
// with WIKI_PAGE_TYPES on the backend; unknown types fall through to
// the "other" bucket at the bottom of groupedPages.
const typeOrder = ['summary', 'entity', 'concept', 'synthesis', 'comparison']

// Entity and concept pages look and behave alike, so the sidebar merges all
// non-summary content types under a single "knowledge" tab and distinguishes
// the individual page types by icon instead. Summary keeps its own tab and is
// shown after the knowledge tab.
const KNOWLEDGE_TAB = 'knowledge'
const KNOWLEDGE_TYPES = ['entity', 'concept', 'synthesis', 'comparison']
// CONTENT_TABS are the sidebar tabs in display order: the merged knowledge tab
// first, then summary. Each tab maps to its own bucket keyed by the tab id.
const CONTENT_TABS = [KNOWLEDGE_TAB, 'summary']

// tabPageTypes maps a sidebar tab onto the comma-separated page_type filter the
// backend expects. The knowledge tab folds every non-summary content type into
// one request so the server returns a single merged list and directory
// skeleton — no per-type fan-out on the client.
function tabPageTypes(tab: string): string {
  return tab === KNOWLEDGE_TAB ? KNOWLEDGE_TYPES.join(',') : tab
}

// Pick the default sidebar tab in CONTENT_TABS display order (knowledge
// before summary), not whatever tab happened to finish loading first.
function preferredDefaultTab(tabs: Array<{ type: string }>): string {
  for (const tab of CONTENT_TABS) {
    if (tabs.some(t => t.type === tab)) return tab
  }
  return tabs[0]?.type || ''
}

// groupedPages projects the bucketed state into the shape the sidebar
// template expects: one {type, label, items, total, loading, hasMore}
// per displayed group. Built-in tab totals come from whole-library stats;
// groups with no pages remain visible when they still contain directories.
const groupedPages = computed(() => {
  type Group = {
    type: string
    label: string
    pages: WikiPage[]
    total: number
    loading: boolean
    hasMore: boolean
  }
  const out: Group[] = []
  const seen = new Set<string>()
  // Stats are reported per real page_type; the knowledge tab sums its members
  // so the count is available before the first page request completes.
  const statTotal = (tab: string) => {
    const byType = stats.value?.pages_by_type
    if (!byType) return 0
    if (tab === KNOWLEDGE_TAB) return KNOWLEDGE_TYPES.reduce((sum, t) => sum + (byType[t] || 0), 0)
    return byType[tab] || 0
  }
  const push = (tab: string) => {
    const bucket = pagesByType.value[tab]
    if (!bucket) return
    const total = CONTENT_TABS.includes(tab)
      ? statTotal(tab)
      : bucket.total || statTotal(tab) || bucket.categoryPaths.length
    if (total === 0 && bucket.items.length === 0 && bucket.categoryPaths.length === 0) return
    out.push({
      type: tab,
      label: getTypeLabel(tab),
      pages: bucket.items,
      total,
      loading: bucket.loading,
      hasMore: bucket.total > 0 && bucket.items.length < bucket.total,
    })
    seen.add(tab)
  }
  for (const tab of CONTENT_TABS) push(tab)
  // Any tabs present in the buckets but not handled above go last in insertion
  // order so the sidebar doesn't suddenly hide a future tab.
  for (const tab of Object.keys(pagesByType.value)) {
    if (seen.has(tab)) continue
    if (tab === 'index') continue
    push(tab)
  }
  return out
})

// hasContentPages is the sidebar's empty-state gate. The old version
// looked at `contentPages.length === 0`, which forced a full load to
// decide whether the wiki was truly empty. Now we check bucket totals
// reported by the backend — zero everywhere means no content pages.
const hasContentPages = computed(() => {
  for (const bucket of Object.values(pagesByType.value)) {
    if (bucket.total > 0 || bucket.categoryPaths.length > 0) return true
  }
  return false
})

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

// activeTab drives which page_type's list is visible in the sidebar.
// Pre-tabbed UX stacked collapsible groups, but on a 40k-page KB the
// expanded groups left multiple virtualized viewports and scroll events got
// ambiguous — "which list am I scrolling?" The tabbed version removes
// that ambiguity by mounting exactly one scroller at a time.
const activeTab = ref<string>('')
type SidebarViewMode = 'tree' | 'list'
const SIDEBAR_VIEW_MODE_KEY = 'weknora.wiki.sidebar.viewMode'
function initialSidebarViewMode(): SidebarViewMode {
  try {
    return localStorage.getItem(SIDEBAR_VIEW_MODE_KEY) === 'list' ? 'list' : 'tree'
  } catch {
    return 'tree'
  }
}
const sidebarViewMode = ref<SidebarViewMode>(initialSidebarViewMode())
// Suppress visibleTabs watcher during the first sidebar load. Knowledge and
// summary buckets load in parallel; whichever API returns first used to win
// the race and stick on summary even though knowledge is the intended default.
let initialSidebarLoad = true
// The outer scroll container. We reset it on tab switches so the retained
// scroll position from the old tab doesn't immediately expose the new
// tab's sentinel and cascade load-more calls.
const pageListRef = ref<HTMLElement | null>(null)
const sidebarViewSwitching = ref(false)
const sidebarTabSwitching = ref(false)

watch(sidebarViewMode, (mode) => {
  try { localStorage.setItem(SIDEBAR_VIEW_MODE_KEY, mode) } catch { /* ignore */ }
  cancelCreateRootFolder()
  if (pageListRef.value) pageListRef.value.scrollTop = 0
})

async function switchSidebarViewMode(mode: SidebarViewMode) {
  if (mode === sidebarViewMode.value || sidebarViewSwitching.value) return
  sidebarViewSwitching.value = true
  try {
    // The flat list has its own unscoped pagination stream. Fetch its first
    // page before swapping containers so the user never lands on an empty
    // RecycleScroller while the request is still in flight.
    if (mode === 'list' && activeTab.value) {
      const ready = await loadFlatPagesForType(activeTab.value)
      if (!ready && activeFlatPages.value.length === 0) return
    }
    sidebarViewMode.value = mode
  } finally {
    sidebarViewSwitching.value = false
  }
}

function waitForTabData(type: string, mode: SidebarViewMode): Promise<void> {
  const isBusy = () => {
    const bucket = pagesByType.value[type]
    if (!bucket) return false
    return mode === 'list'
      ? bucket.flatLoading
      : bucket.loading || bucket.categoriesLoading
  }
  if (!isBusy()) return Promise.resolve()

  return new Promise(resolve => {
    const stop = watch(isBusy, (busy) => {
      if (!busy) {
        stop()
        resolve()
      }
    }, { flush: 'post' })
    // The request may finish between the initial check and watcher setup.
    if (!isBusy()) {
      stop()
      resolve()
    }
  })
}

async function setActiveTab(type: string) {
  if (activeTab.value === type || sidebarTabSwitching.value) return
  sidebarTabSwitching.value = true
  ensureBucket(type)
  try {
    // Initial sidebar requests run in parallel. A tab can become visible from
    // stats before its page/folder requests finish, so prepare the target
    // bucket before replacing the current content instead of briefly mounting
    // an empty tree/list on the first click after refresh.
    if (sidebarViewMode.value === 'list') {
      await loadFlatPagesForType(type)
    } else {
      await Promise.all([
        loadPagesForType(type),
        loadCategoriesForType(type),
      ])
    }
    await waitForTabData(type, sidebarViewMode.value)

    cancelCreateRootFolder()
    activeTab.value = type
  } finally {
    sidebarTabSwitching.value = false
  }
  // Snap back to the top before the new list renders so the sentinel
  // has to be scrolled to, not simply appear at a retained scroll depth.
  if (pageListRef.value) pageListRef.value.scrollTop = 0
}

// visibleTabs mirrors groupedPages but is meant for rendering the
// horizontal tab bar: only non-empty types survive, in typeOrder with
// any unknown types appended after.
const visibleTabs = computed(() =>
  groupedPages.value.map(g => ({ type: g.type, label: g.label, total: g.total }))
)

// activeGroup resolves activeTab into the current group descriptor,
// or null when the active type has been deselected (e.g. after a
// filter toggle zeroed out every bucket).
const activeGroup = computed(() => {
  if (!activeTab.value) return null
  return groupedPages.value.find(g => g.type === activeTab.value) || null
})

const activeFlatPages = computed(() => {
  if (!activeTab.value) return []
  return pagesByType.value[activeTab.value]?.flatItems || []
})

const activeFlatState = computed(() => {
  if (!activeTab.value) return null
  const bucket = pagesByType.value[activeTab.value]
  if (!bucket) return null
  return {
    loading: bucket.flatLoading,
    hasMore: !bucket.flatInitialized || bucket.flatItems.length < bucket.flatTotal,
  }
})

function pageCategoryPath(page: WikiPage): string[] {
  const raw = Array.isArray(page.category_path) ? page.category_path : []
  return raw.map(part => String(part || '').trim()).filter(Boolean)
}

function directoryPathKey(type: string, parts: string[]): string {
  return `${type}:${parts.join('/')}`
}

function toggleDirectory(pathKey: string) {
  const next = new Set(collapsedDirectories.value)
  if (next.has(pathKey)) {
    next.delete(pathKey)
    const parsed = parseDirectoryPathKey(pathKey)
    if (parsed) {
      loadCategoriesForType(parsed.type, { parentPath: parsed.path })
      loadPagesForType(parsed.type, { categoryPath: parsed.path })
    }
  } else {
    next.add(pathKey)
  }
  collapsedDirectories.value = next

  const touched = new Set(touchedDirectories.value)
  touched.add(pathKey)
  touchedDirectories.value = touched
}

function parseDirectoryPathKey(pathKey: string): { type: string; path: string[] } | null {
  const idx = pathKey.indexOf(':')
  if (idx < 0) return null
  const type = pathKey.slice(0, idx)
  const path = pathKey.slice(idx + 1).split('/').map(part => part.trim()).filter(Boolean)
  return { type, path }
}

function clearDirectoryStateForType(type: string) {
  const prefix = `${type}:`
  collapsedDirectories.value = new Set([...collapsedDirectories.value].filter(key => !key.startsWith(prefix)))
  touchedDirectories.value = new Set([...touchedDirectories.value].filter(key => !key.startsWith(prefix)))
}

function initializeDefaultCollapsedDirectories(type: string, pagesToInspect: WikiPage[]) {
  if (pagesToInspect.length === 0) return

  const next = new Set(collapsedDirectories.value)
  const touched = touchedDirectories.value
  let changed = false

  for (const page of pagesToInspect) {
    const path = pageCategoryPath(page)
    for (let i = 0; i < path.length; i++) {
      const key = directoryPathKey(type, path.slice(0, i + 1))
      if (touched.has(key) || next.has(key)) continue
      next.add(key)
      changed = true
    }
  }

  if (changed) {
    collapsedDirectories.value = next
  }
}

const activeTreeRows = computed<WikiTreeRow[]>(() => {
  const group = activeGroup.value
  if (!group) return []
  const groupType = group.type

  const rows: WikiTreeRow[] = []
  const root: WikiTreeDirectory = {
    label: '',
    path: [],
    dirs: new Map(),
    pages: [],
    count: 0,
  }

  function ensureDirectory(parent: WikiTreeDirectory, label: string): WikiTreeDirectory {
    const existing = parent.dirs.get(label)
    if (existing) return existing

    const dir: WikiTreeDirectory = {
      label,
      path: [...parent.path, label],
      dirs: new Map(),
      pages: [],
      count: 0,
    }
    parent.dirs.set(label, dir)
    return dir
  }

  // Each tab maps to a single bucket; the knowledge tab's bucket already holds
  // the server-merged pages and directory skeleton (page_type=entity,concept,…).
  const bucket = pagesByType.value[groupType]
  const hasCategorySkeleton = (bucket?.categoryPaths.length || 0) > 0
  for (const category of bucket?.categoryPaths || []) {
    const categoryPath = category.path
    let cursor = root
    for (let i = 0; i < categoryPath.length; i++) {
      const part = categoryPath[i]
      cursor = ensureDirectory(cursor, part)
      if (i === categoryPath.length - 1) {
        cursor.count = category.count
      }
    }
  }

  for (const page of group.pages) {
    const path = pageCategoryPath(page)
    let cursor = root
    if (!hasCategorySkeleton) cursor.count += 1

    for (const part of path) {
      cursor = ensureDirectory(cursor, part)
      if (!hasCategorySkeleton) cursor.count += 1
    }

    cursor.pages.push(page)
  }

  function appendDirectory(dir: WikiTreeDirectory, depth: number) {
    const key = directoryPathKey(groupType, dir.path)
    const collapsed = collapsedDirectories.value.has(key)
    rows.push({
      kind: 'directory',
      rowKey: `dir:${key}`,
      pathKey: key,
      folderId: bucket?.folderIdByPath[dir.path.join('/')] || '',
      path: dir.path,
      label: dir.label,
      depth,
      count: dir.count,
      hasChildren: dir.dirs.size > 0,
      collapsed,
    })
    if (collapsed) return

    for (const child of dir.dirs.values()) {
      appendDirectory(child, depth + 1)
    }
    for (const page of dir.pages) {
      rows.push({
        kind: 'page',
        rowKey: `page:${page.id}`,
        page,
        depth: depth + 1,
      })
    }
    const state = bucket?.directoryPages[key]
    const hasMore = state && state.total > 0 && (state.nextPage - 1) * WIKI_SIDEBAR_PAGE_SIZE < state.total
    if (state?.loading || hasMore) {
      rows.push({
        kind: 'load-more',
        rowKey: `load-more:${key}`,
        type: groupType,
        path: dir.path,
        depth: depth + 1,
        loading: !!state?.loading,
      })
    }
  }

  for (const dir of root.dirs.values()) {
    appendDirectory(dir, 0)
  }
  for (const page of root.pages) {
    rows.push({
      kind: 'page',
      rowKey: `page:${page.id}`,
      page,
      depth: 0,
    })
  }
  return rows
})

// Keep activeTab in sync with what's available. When loadPages first
// populates buckets, pick the first non-empty tab. When a user deletes
// the last page of the active type we transparently switch to the next
// available one so the sidebar never shows "tab selected with no list".
watch(visibleTabs, (tabs) => {
  if (initialSidebarLoad) return
  if (tabs.length === 0) {
    activeTab.value = ''
    return
  }
  if (!tabs.some(t => t.type === activeTab.value)) {
    activeTab.value = preferredDefaultTab(tabs)
  }
})

// IntersectionObserver-driven infinite scroll for the active tab. We
// observe a 1px sentinel placed after the list; when it enters the
// viewport we pull the next page for the active bucket. Guards in
// loadPagesForType prevent double-fetching.
const groupSentinelRef = ref<HTMLElement | null>(null)
let groupSentinelObserver: IntersectionObserver | null = null
watch([groupSentinelRef, sidebarViewMode], ([el]) => {
  if (groupSentinelObserver) {
    groupSentinelObserver.disconnect()
    groupSentinelObserver = null
  }
  if (!el) return
  groupSentinelObserver = new IntersectionObserver((entries) => {
    for (const entry of entries) {
      if (!entry.isIntersecting) continue
      const type = (entry.target as HTMLElement).dataset.type
      if (!type) continue
      if (sidebarViewMode.value === 'list') loadFlatPagesForType(type)
      else loadPagesForType(type)
    }
  }, { rootMargin: '200px' })
  groupSentinelObserver.observe(el)
}, { flush: 'post' })

const WIKI_PAGE_ITEM_HEIGHT = 100

// Auto-load for the "load more" rows that live INSIDE the tree (more
// pages within an expanded directory, or more sub-folders at a level).
// The bottom group sentinel only covers the root page list; these rows
// can sit in the MIDDLE of the list, so we observe each of them. When a
// row scrolls into view it fires its loader instead of waiting for a
// manual click. Re-attaching on every activeTreeRows change also drains
// the case the user asked about — "current page loaded but more remain,
// and the row never reached the bottom": observe() re-fires for any row
// still intersecting after the previous batch rendered, and the loader
// guards stop the cascade once the directory is exhausted or the row is
// pushed out of view.
const treeListRef = ref<HTMLElement | null>(null)
let loadMoreObserver: IntersectionObserver | null = null

function dispatchLoadMore(rowKey: string) {
  const row = activeTreeRows.value.find(r => r.rowKey === rowKey)
  if (!row) return
  if (row.kind === 'load-more') {
    loadPagesForType(row.type, { categoryPath: row.path })
  }
}

watch([activeTreeRows, treeListRef], () => {
  if (loadMoreObserver) {
    loadMoreObserver.disconnect()
    loadMoreObserver = null
  }
  const container = treeListRef.value
  if (!container) return
  loadMoreObserver = new IntersectionObserver((entries) => {
    for (const entry of entries) {
      if (!entry.isIntersecting) continue
      const key = (entry.target as HTMLElement).dataset.loadmoreKey
      if (key) dispatchLoadMore(key)
    }
  }, { rootMargin: '200px' })
  container.querySelectorAll<HTMLElement>('[data-loadmore-key]')
    .forEach(el => loadMoreObserver!.observe(el))
}, { flush: 'post' })

const getTypeLabel = (type: string) => wikiPageTypeLabel(type, t)

// getPageIcon picks a distinct icon per page_type so the merged knowledge
// tab can still tell entities, concepts, etc. apart at a glance.
function getPageIcon(page: WikiPage): string {
  const map: Record<string, string> = {
    entity: 'tag',
    concept: 'lightbulb',
    synthesis: 'relativity',
    comparison: 'view-module',
    summary: 'file',
  }
  return map[page.page_type] || 'file'
}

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

// WIKI_SIDEBAR_PAGE_SIZE is the per-type fetch batch. Small enough that
// the initial paint is snappy even on a big KB, large enough that the
// virtualized scroller normally gets everything it needs in one request
// for common wikis. Later pages are pulled on scroll.
const WIKI_SIDEBAR_PAGE_SIZE = 100

function emptyBucket(): PageTypeBucket {
  return {
    items: [],
    nextPage: 1,
    total: 0,
    loading: false,
    initialized: false,
    categoryPaths: [],
    folderIdByPath: {},
    categoriesLoading: false,
    categoriesInitialized: false,
    categoryPages: {},
    directoryPages: {},
    flatItems: [],
    flatNextPage: 1,
    flatTotal: 0,
    flatLoading: false,
    flatInitialized: false,
  }
}

async function loadFlatPagesForType(type: string, reset = false): Promise<boolean> {
  const bucket = ensureBucket(type)
  if (bucket.flatLoading) return bucket.flatItems.length > 0
  if (!reset && bucket.flatInitialized && bucket.flatItems.length >= bucket.flatTotal) return true

  bucket.flatLoading = true
  try {
    const requestPage = reset ? 1 : bucket.flatNextPage
    const res = await listWikiPages(props.knowledgeBaseId, {
      page_type: tabPageTypes(type),
      page: requestPage,
      page_size: WIKI_SIDEBAR_PAGE_SIZE,
      sort_by: 'wiki_path',
      sort_order: 'asc',
    })
    const body: any = (res as any).data || res
    const batch: WikiPage[] = body?.pages || []
    if (reset) {
      bucket.flatItems = batch
      bucket.flatNextPage = 2
    } else {
      const seen = new Set(bucket.flatItems.map(page => page.id))
      for (const page of batch) {
        if (!seen.has(page.id)) bucket.flatItems.push(page)
      }
      bucket.flatNextPage += 1
    }
    bucket.flatTotal = Number(body?.total) || 0
    bucket.flatInitialized = true

    const seenPages = new Set(pages.value.map(page => page.id))
    for (const page of batch) {
      if (!seenPages.has(page.id)) pages.value.push(page)
    }
    return true
  } catch (e) {
    console.error(`Failed to load flat wiki pages of type ${type}:`, e)
    return false
  } finally {
    bucket.flatLoading = false
  }
}

function ensureBucket(type: string): PageTypeBucket {
  if (!pagesByType.value[type]) {
    pagesByType.value[type] = emptyBucket()
  }
  return pagesByType.value[type]
}

// loadCategoriesForType pulls the child folders of one directory level from the
// authoritative wiki_folders tree. Empty folders are returned only for the
// merged knowledge tab (multi page_type); the summary tab omits them.
// bucket.folderIdByPath; the root level uses id "". Each level's children are
// returned in one shot (the tree is navigation-sized), so there is no
// per-level "load more folders" pagination anymore.
async function loadCategoriesForType(type: string, opts: { reset?: boolean; parentPath?: string[] } = {}) {
  const bucket = ensureBucket(type)
  const parentPath = opts.parentPath || []
  const parentKey = directoryPathKey(type, parentPath)
  const isRoot = parentPath.length === 0

  const parentId = isRoot ? '' : bucket.folderIdByPath[parentPath.join('/')]
  // A deeper level whose parent folder id we have not yet recorded cannot be
  // resolved against the (id-based) folders endpoint — skip until it loads.
  if (!isRoot && parentId === undefined) return

  let state = bucket.categoryPages[parentKey]
  if (state?.loading) return
  if (!opts.reset && state && state.initialized) return // a level is loaded in a single request
  if (!state) {
    state = { nextPage: 1, totalPages: 1, loading: false, initialized: false }
  }

  const setState = (next: DirectoryCategoryState) => {
    bucket.categoryPages = { ...bucket.categoryPages, [parentKey]: next }
  }
  setState({ ...state, loading: true })
  if (isRoot) bucket.categoriesLoading = true
  try {
    const res = await listWikiFolders(props.knowledgeBaseId, parentId || '', tabPageTypes(type))
    const body: any = (res as any).data || res
    const folders: WikiFolderNode[] = Array.isArray(body?.folders) ? body.folders : []
    const incoming = folders
      .map(folder => ({
        path: String(folder.path || '').split('/').map(part => part.trim()).filter(Boolean),
        count: Number(folder.page_count) || 0,
        id: String(folder.id || ''),
      }))
      .filter(entry => entry.path.length > 0)
      // Summary is a single page_type; empty folders belong in the merged
      // knowledge view only (backend filters too — belt-and-suspenders).
      .filter(entry => type !== 'summary' || entry.count > 0)

    const existing = new Map((opts.reset ? [] : bucket.categoryPaths)
      .map(entry => [directoryPathKey(type, entry.path), entry]))
    const folderIds = opts.reset ? {} : { ...bucket.folderIdByPath }
    for (const entry of incoming) {
      existing.set(directoryPathKey(type, entry.path), { path: entry.path, count: entry.count })
      folderIds[entry.path.join('/')] = entry.id
    }
    bucket.categoryPaths = Array.from(existing.values())
    bucket.folderIdByPath = folderIds
    if (opts.reset) bucket.categoryPages = {}
    setState({ nextPage: 2, totalPages: 1, loading: false, initialized: true })
    if (isRoot) bucket.categoriesInitialized = true
    initializeDefaultCollapsedDirectories(type, incoming.map(entry => ({
      category_path: entry.path,
    } as WikiPage)))
  } catch (e) {
    console.error(`Failed to load wiki folders of type ${type}:`, e)
    setState({ ...state, loading: false })
  } finally {
    if (isRoot) bucket.categoriesLoading = false
  }
}

// reloadDirectoryForType resets and reloads both the folder skeleton and the
// pages for one tab. Used after a structural mutation (move page, create /
// rename / delete folder) so the tree reflects the new layout authoritatively
// instead of guessing at the optimistic delta.
async function reloadDirectoryForType(
  type: string,
  opts: { preserveDirectoryState?: boolean } = {},
) {
  const refreshFlatList = sidebarViewMode.value === 'list' || ensureBucket(type).flatInitialized
  const expandedPaths = opts.preserveDirectoryState
    ? expandedWikiDirectoryPaths(type, collapsedDirectories.value, touchedDirectories.value)
    : []
  if (!opts.preserveDirectoryState) clearDirectoryStateForType(type)
  await loadPagesForType(type, {
    reset: true,
    preserveDirectoryState: opts.preserveDirectoryState,
  })
  await loadCategoriesForType(type, { reset: true })
  // Folder data is fetched one level at a time. Reload preserved paths in
  // parent-first order so each child request can resolve its parent folder id.
  for (const path of expandedPaths) {
    await Promise.all([
      loadPagesForType(type, { categoryPath: path }),
      loadCategoriesForType(type, { parentPath: path }),
    ])
  }
  if (refreshFlatList) await loadFlatPagesForType(type, true)
}

// --- Drag-and-drop: move a page or folder into a folder ------------------
// draggedItem holds whatever is being dragged — a page (move into folder) or a
// folder (reparent). dropTargetKey is the row highlighted as the hover target
// ("__root__" for the toolbar drop zone). Both clear on dragend / drop so a
// cancelled drag leaves no sticky highlight.
type DraggedItem =
  | { kind: 'page'; page: WikiPage }
  | { kind: 'folder'; folderId: string; path: string[] }
const draggedItem = ref<DraggedItem | null>(null)
const dropTargetKey = ref<string>('')

// primeDragData sets dataTransfer so the native HTML5 drag actually starts.
// Firefox refuses to initiate a drag unless some data is set, and without an
// explicit effectAllowed/dropEffect the cursor shows "no-drop" and the drop
// event never fires — which is why the move felt impossible to trigger.
function primeDragData(e: DragEvent) {
  if (!e.dataTransfer) return
  e.dataTransfer.effectAllowed = 'move'
  try {
    e.dataTransfer.setData('text/plain', '')
  } catch {
    // Some browsers throw if setData is called outside a real dragstart; ignore.
  }
}

function onPageDragStart(e: DragEvent, page: WikiPage) {
  draggedItem.value = { kind: 'page', page }
  primeDragData(e)
}

function onFolderDragStart(e: DragEvent, folderId: string, path: string[]) {
  if (!folderId) return
  draggedItem.value = { kind: 'folder', folderId, path }
  primeDragData(e)
}

function onPageDragEnd() {
  draggedItem.value = null
  dropTargetKey.value = ''
}

function onDirectoryDragOver(e: DragEvent, pathKey: string) {
  if (!draggedItem.value) return
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
  dropTargetKey.value = pathKey
}

// onRootDragOver fires on the list container itself. Folder rows stop their
// dragover from bubbling here, so reaching this handler means the cursor is
// over empty list space (or a page row) — i.e. a "move to root" target.
function onRootDragOver(e: DragEvent) {
  if (!draggedItem.value) return
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
  dropTargetKey.value = '__root__'
}

function onDirectoryDragLeave(pathKey: string) {
  if (dropTargetKey.value === pathKey) dropTargetKey.value = ''
}

// A move is staged here on drop and only executed once the user confirms via
// the in-place confirmation popup (anchored at the drop point). This avoids
// silently mutating the tree on an accidental drag.
const pendingMove = ref<
  | { item: DraggedItem; folderId: string; targetLabel: string; x: number; y: number }
  | null
>(null)

function onDropOnDirectory(e: DragEvent, folderId: string, path: string[]) {
  const item = draggedItem.value
  draggedItem.value = null
  dropTargetKey.value = ''
  if (!item) return
  const targetPath = path.join('/')

  if (item.kind === 'page') {
    // No-op when the page already lives in this folder.
    if ((pageCategoryPath(item.page) || []).join('/') === targetPath) return
  } else {
    // Folder reparent. Reject no-op (same parent) and the illegal move of a
    // folder into itself or one of its descendants.
    const sourcePath = item.path.join('/')
    if (sourcePath === targetPath) return
    if (folderId === item.folderId) return
    if (targetPath === sourcePath || targetPath.startsWith(`${sourcePath}/`)) {
      MessagePlugin.warning(t('knowledgeEditor.wikiBrowser.moveFolderIntoSelf'))
      return
    }
  }

  const targetLabel = path.length > 0
    ? path[path.length - 1]
    : t('knowledgeEditor.wikiBrowser.rootFolderLabel')
  pendingMove.value = { item, folderId, targetLabel, x: e.clientX, y: e.clientY }
}

function cancelPendingMove() {
  pendingMove.value = null
}

async function confirmPendingMove() {
  const move = pendingMove.value
  pendingMove.value = null
  if (!move) return
  const { item, folderId } = move

  if (item.kind === 'page') {
    try {
      await moveWikiPage(props.knowledgeBaseId, item.page.slug, folderId)
      MessagePlugin.success(t('knowledgeEditor.wikiBrowser.movePageSuccess'))
      await reloadDirectoryForType(activeTab.value)
    } catch (e) {
      console.error('Failed to move wiki page:', e)
      MessagePlugin.error(t('knowledgeEditor.wikiBrowser.movePageFailed'))
    }
    return
  }

  try {
    await updateWikiFolder(props.knowledgeBaseId, item.folderId, { parent_id: folderId, move_parent: true })
    MessagePlugin.success(t('knowledgeEditor.wikiBrowser.moveFolderSuccess'))
    await reloadDirectoryForType(activeTab.value)
  } catch (e: any) {
    console.error('Failed to move wiki folder:', e)
    MessagePlugin.error(
      e?.message || t('knowledgeEditor.wikiBrowser.moveFolderFailed'),
    )
  }
}

// --- Folder create / rename / delete -------------------------------------
// These are invoked by the in-place WikiFolderActions popup (no full-page
// dialog). The popup owns the input / confirm surface; these handlers only do
// the API call, surface a toast, and reload the affected tab so the tree
// reflects the new layout authoritatively.
async function createFolder(parentId: string, parentPath: string[], name: string) {
  const type = activeTab.value
  const scrollTop = pageListRef.value?.scrollTop
  try {
    await createWikiFolder(props.knowledgeBaseId, parentId, name)
    MessagePlugin.success(t('knowledgeEditor.wikiBrowser.createFolderSuccess'))
    // Keep the current path expanded so refreshing the authoritative tree does
    // not collapse it and clamp the sidebar scroll position back to the root.
    if (parentPath.length > 0) {
      const state = expandWikiDirectoryPath(
        type,
        parentPath,
        collapsedDirectories.value,
        touchedDirectories.value,
      )
      collapsedDirectories.value = state.collapsed
      touchedDirectories.value = state.touched
    }
    await reloadDirectoryForType(type, { preserveDirectoryState: true })
    await nextTick()
    if (activeTab.value === type && scrollTop !== undefined && pageListRef.value) {
      pageListRef.value.scrollTop = scrollTop
    }
  } catch (e: any) {
    console.error('Failed to create wiki folder:', e)
    MessagePlugin.error(e?.message || t('knowledgeEditor.wikiBrowser.createFolderFailed'))
  }
}

// Inline rename: the directory row swaps its label for a text input instead
// of opening a popup. editingFolderId marks the active row; editingName backs
// the input. Committed on Enter / blur, abandoned on Escape.
const editingFolderId = ref('')
const editingName = ref('')

const creatingRootFolder = ref(false)
const creatingRootFolderName = ref('')
const creatingRootFolderInputRef = ref<HTMLInputElement | null>(null)

function startCreateRootFolder() {
  if (creatingRootFolder.value) return
  creatingRootFolder.value = true
  creatingRootFolderName.value = ''
  nextTick(() => {
    creatingRootFolderInputRef.value?.focus()
  })
}

function cancelCreateRootFolder() {
  creatingRootFolder.value = false
  creatingRootFolderName.value = ''
}

async function submitCreateRootFolder() {
  const name = creatingRootFolderName.value.trim()
  if (!name) return
  cancelCreateRootFolder()
  await createFolder('', [], name)
}

function startRenameFolder(folderId: string, currentName: string) {
  if (!folderId) return
  editingFolderId.value = folderId
  editingName.value = currentName
  // Only one rename input exists at a time; focus + select it once rendered.
  nextTick(() => {
    const el = document.querySelector('.wiki-directory-rename-input') as HTMLInputElement | null
    el?.focus()
    el?.select()
  })
}

function cancelRenameFolder() {
  editingFolderId.value = ''
  editingName.value = ''
}

async function commitRenameFolder(folderId: string, originalName: string) {
  if (editingFolderId.value !== folderId) return
  const name = editingName.value.trim()
  cancelRenameFolder()
  if (!name || name === originalName) return
  try {
    await updateWikiFolder(props.knowledgeBaseId, folderId, { name })
    MessagePlugin.success(t('knowledgeEditor.wikiBrowser.renameFolderSuccess'))
    await reloadDirectoryForType(activeTab.value)
  } catch (e: any) {
    console.error('Failed to rename wiki folder:', e)
    MessagePlugin.error(e?.message || t('knowledgeEditor.wikiBrowser.renameFolderFailed'))
  }
}

async function deleteFolder(folderId: string) {
  if (!folderId) return
  try {
    await deleteWikiFolder(props.knowledgeBaseId, folderId)
    MessagePlugin.success(t('knowledgeEditor.wikiBrowser.deleteFolderSuccess'))
    await reloadDirectoryForType(activeTab.value)
  } catch (e: any) {
    console.error('Failed to delete wiki folder:', e)
    MessagePlugin.error(e?.message || t('knowledgeEditor.wikiBrowser.deleteFolderFailed'))
  }
}

// loadPagesForType fetches the next page for a single type bucket. The
// first call seeds `total` from the backend so subsequent `hasMore`
// checks work without another round-trip. Guard against concurrent
// invocations for the same type (e.g. scroll event fires rapidly while
// a network request is still in flight).
async function loadPagesForType(
  type: string,
  opts: { reset?: boolean; categoryPath?: string[]; preserveDirectoryState?: boolean } = {},
) {
  const bucket = ensureBucket(type)
  const categoryPath = opts.categoryPath || []
  const scopedToCategory = categoryPath.length > 0
  const scopedPathKey = scopedToCategory ? directoryPathKey(type, categoryPath) : ''
  if (scopedToCategory && !bucket.directoryPages[scopedPathKey]) {
    bucket.directoryPages = {
      ...bucket.directoryPages,
      [scopedPathKey]: { nextPage: 1, total: 0, loading: false, initialized: false },
    }
  }
  const scopedState = scopedToCategory ? bucket.directoryPages[scopedPathKey] : null
  if (scopedState?.loading || (!scopedToCategory && bucket.loading)) return
  if (scopedToCategory) {
    const state = scopedState
    if (!state) return
    if (state.initialized && state.total > 0 && (state.nextPage - 1) * WIKI_SIDEBAR_PAGE_SIZE >= state.total) return
  } else if (!opts.reset && bucket.initialized && bucket.items.length >= bucket.total) {
    return
  }

  if (scopedState) {
    bucket.directoryPages = {
      ...bucket.directoryPages,
      [scopedPathKey]: { ...scopedState, loading: true },
    }
  }
  else bucket.loading = true
  try {
    const currentScopedState = scopedToCategory ? bucket.directoryPages[scopedPathKey] : null
    const requestPage = opts.reset ? 1 : (currentScopedState ? currentScopedState.nextPage : bucket.nextPage)
    const res = await listWikiPages(props.knowledgeBaseId, {
      page_type: tabPageTypes(type),
      page: requestPage,
      page_size: WIKI_SIDEBAR_PAGE_SIZE,
      sort_by: 'wiki_path',
      sort_order: 'asc',
      category_path: categoryPath.join('/'),
      category_depth: categoryPath.length,
    })
    const body: any = (res as any).data || res
    const batch: WikiPage[] = body?.pages || []
    const reportedTotal = Number(body?.total) || 0

    if (!scopedToCategory) {
      if (opts.reset) {
        bucket.items = batch
        bucket.nextPage = 2
        bucket.directoryPages = {}
        if (!opts.preserveDirectoryState) clearDirectoryStateForType(type)
      } else {
        const seenItems = new Set(bucket.items.map(p => p.id))
        for (const p of batch) {
          if (!seenItems.has(p.id)) bucket.items.push(p)
        }
        bucket.nextPage += 1
      }
      bucket.total = reportedTotal
      bucket.initialized = true
    } else if (currentScopedState) {
      const seenItems = new Set(bucket.items.map(p => p.id))
      for (const p of batch) {
        if (!seenItems.has(p.id)) bucket.items.push(p)
      }
      bucket.directoryPages = {
        ...bucket.directoryPages,
        [scopedPathKey]: {
          ...currentScopedState,
          total: reportedTotal,
          nextPage: currentScopedState.nextPage + 1,
          initialized: true,
          loading: false,
        },
      }
    }
    initializeDefaultCollapsedDirectories(type, batch)

    // Mirror the newly arrived rows into the flat pages list so
    // slugDisplayName and friends keep working.
    if (batch.length > 0) {
      const seen = new Set(pages.value.map(p => p.id))
      for (const p of batch) {
        if (!seen.has(p.id)) pages.value.push(p)
      }
    }
  } catch (e) {
    console.error(`Failed to load wiki pages of type ${type}:`, e)
  } finally {
    if (scopedState) {
      const latest = bucket.directoryPages[scopedPathKey]
      if (latest?.loading) {
        bucket.directoryPages = {
          ...bucket.directoryPages,
          [scopedPathKey]: { ...latest, loading: false, initialized: true },
        }
      }
    }
    else bucket.loading = false
  }

  await nextTick()
}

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

// loadPages is the sidebar's top-level initialization. It wires up the
// empty buckets (so groupedPages produces stable group slots even
// before any fetch completes), pulls the pinned system pages, and then
// kicks off the first page of each content type bucket in parallel —
// cheap because each bucket caps at WIKI_SIDEBAR_PAGE_SIZE rows.
//
// Historically this function looped listWikiPages({page:1..50}) and
// accumulated up to 25k rows in `pages.value`. On a 4万-page KB that
// was multiple seconds of network + serialization + O(n) group
// computation before the user saw anything.
async function loadPages() {
  loading.value = true
  try {
    searchResults.value = null
    for (const tab of CONTENT_TABS) ensureBucket(tab)
    await loadIndex()
    await Promise.all(CONTENT_TABS.map(async tab => {
      await loadPagesForType(tab, { reset: true })
      await loadCategoriesForType(tab, { reset: true })
    }))

    // Default to the knowledge tab (first in CONTENT_TABS) once every
    // bucket has had a chance to load. On later reloads (e.g. after
    // indexing finishes) keep the user's current tab when still valid.
    if (initialSidebarLoad) {
      activeTab.value = preferredDefaultTab(visibleTabs.value)
      initialSidebarLoad = false
    } else {
      const tabValid = activeTab.value && visibleTabs.value.some(tab => tab.type === activeTab.value)
      if (!tabValid) {
        activeTab.value = preferredDefaultTab(visibleTabs.value)
      }
    }
    if (sidebarViewMode.value === 'list' && activeTab.value) {
      await loadFlatPagesForType(activeTab.value, true)
    }

    // Auto-select based on query string or default to the index
    // overview. The index is the natural landing view — it shows
    // intro + a paginated directory of every page type.
    if (!selectedPage.value && activeSystemView.value === '') {
      if (route.query.slug && typeof route.query.slug === 'string') {
        navigateToSlug(route.query.slug)
      } else if (indexAvailable.value) {
        openIndexView()
      }
    }
  } finally {
    loading.value = false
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
    updateSidebarPageTitle(slug, updated.title)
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
  updateSidebarPageTitle(page.slug, page.title)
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

// updateSidebarPageTitle patches the already-loaded sidebar entries in place
// after a rename so the tree reflects the edit without a full reload.
function updateSidebarPageTitle(slug: string, title: string) {
  for (const p of pages.value) {
    if (p.slug === slug) p.title = title
  }
  for (const bucket of Object.values(pagesByType.value)) {
    for (const p of bucket.items) {
      if (p.slug === slug) p.title = title
    }
    for (const p of bucket.flatItems) {
      if (p.slug === slug) p.title = title
    }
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

async function doSearch() {
  if (!searchQuery.value.trim()) {
    searchResults.value = null
    return
  }
  loading.value = true
  try {
    const res = await searchWikiPages(props.knowledgeBaseId, searchQuery.value)
    const hits: WikiPage[] = (res as any).data?.pages || (res as any).pages || []
    searchResults.value = hits
    // Also seed `pages.value` with hits so slugDisplayName / navigation
    // heuristics keep resolving titles correctly without re-fetching.
    const seen = new Set(pages.value.map(p => p.id))
    for (const p of hits) {
      if (!seen.has(p.id)) pages.value.push(p)
    }
  } catch (e) { console.error('Wiki search failed:', e) }
  finally { loading.value = false }
}

function formatDate(dateStr: string) {
  if (!dateStr) return ''
  const d = new Date(dateStr)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}/${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

// Convert slug like "entity/acme-corp" to a readable label "acme-corp"
function slugDisplayName(slug: string): string {
  return resolveWikiBacklinkTitle(slug, selectedPage.value?.in_link_titles ?? {}, pages.value)
}

// Reload all pages when search query is cleared (backspace or clear button).
// `searchResults = null` snaps back to the bucketed view without refetching
// anything — the buckets still hold whatever the user scrolled in before
// they started searching.
let searchTimer: ReturnType<typeof setTimeout> | null = null
watch(searchQuery, (val) => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    if (!val || !val.trim()) {
      searchResults.value = null
    } else {
      doSearch()
    }
  }, 300)
})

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
  if (groupSentinelObserver) {
    groupSentinelObserver.disconnect()
    groupSentinelObserver = null
  }
  if (loadMoreObserver) {
    loadMoreObserver.disconnect()
    loadMoreObserver = null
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

// ── Left Sidebar ──
.wiki-sidebar {
  width: 280px;
  min-width: 240px;
  border-right: 1px solid var(--td-component-stroke);
  display: flex;
  flex-direction: column;
  flex-shrink: 0;
  background: var(--td-bg-color-container);
}

.wiki-sidebar-header {
  padding: 0 10px 8px 0;
  margin-left: -8px;
  padding-left: 8px;
  display: flex;
  flex-direction: column;
  gap: 8px;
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

.wiki-page-list {
  flex: 1;
  overflow-y: auto;
  padding: 0 8px 12px 0;
  margin-left: -8px;
  padding-left: 8px;
}

.wiki-tree-list {
  padding: 0 0 4px;
}

// Tab bar + tree list share horizontal inset. Tree rows are plain flex and
// left-aligned; only folder rows reserve trailing space for count / actions.
.wiki-tree-panel {
  --wiki-tree-depth-indent: 14px;
  padding: 0;
}

.wiki-tab-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0 6px;
  position: sticky;
  top: 0;
  z-index: 10;
  background: var(--td-bg-color-container);
}

.wiki-tab-bar-scroll {
  display: flex;
  gap: 16px;
  min-width: 0;
  flex: 1;
  overflow-x: auto;
  scrollbar-width: none;

  &::-webkit-scrollbar {
    display: none;
  }
}

.wiki-tab-bar-actions {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 6px;
}

.wiki-view-toggle {
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border-radius: var(--app-radius-sm);
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
}

.wiki-view-toggle-btn {
  width: 24px;
  height: 22px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-xs);
  background: transparent;
  color: var(--td-text-color-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition: background-color var(--app-motion-instant) ease, color var(--app-motion-instant) ease;

  &:hover {
    color: var(--td-text-color-primary);
  }

  &.active {
    color: var(--td-brand-color);
    background: var(--td-bg-color-container);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.06);
  }

  .t-icon {
    font-size: var(--app-text-lg);
  }
}

.wiki-tab-bar-action {
  width: 26px;
  height: 26px;
  padding: 0;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--td-text-color-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  cursor: pointer;
  transition: background-color var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  .t-icon {
    font-size: var(--app-text-lg);
  }

  &:hover {
    color: var(--td-brand-color);
    background: var(--td-bg-color-container-hover);
  }

  &:disabled {
    color: var(--td-text-color-placeholder);
    background: transparent;
    cursor: not-allowed;
    opacity: 0.45;
  }
}

.wiki-tree-trailing {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 2px;
  margin-left: auto;
  flex-shrink: 0;
}

.wiki-group-sentinel {
  // Invisible sentinel watched by IntersectionObserver to trigger
  // the next page fetch. Height > 0 so it reliably enters the viewport.
  height: 1px;
  width: 100%;
}

.wiki-group-loading {
  display: flex;
  justify-content: center;
  padding: 6px 0;
}

.wiki-nav-item {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: var(--wiki-list-row-min-height);
  padding: 0 10px 0 var(--wiki-list-inset-x);
  border-radius: var(--wiki-list-row-radius);
  cursor: pointer;
  margin-bottom: 0;
  transition: background var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }

  &.active {
    background: var(--td-bg-color-container-hover);

    .wiki-nav-text {
      color: var(--td-brand-color);
      font-weight: 400;
    }

    .wiki-nav-icon {
      color: var(--td-brand-color);
    }
  }

  .wiki-nav-icon {
    font-size: var(--app-text-xl);
    color: var(--td-text-color-secondary);
  }

  .wiki-nav-text {
    font-size: var(--app-text-base);
    font-weight: 400;
    line-height: 20px;
    color: var(--td-text-color-primary);
  }
}

.wiki-sidebar-divider {
  height: 1px;
  background: var(--td-component-stroke);
  margin: 6px 0;
}

.wiki-tab {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 7px 2px 8px;
  border-radius: 0;
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
  cursor: pointer;
  white-space: nowrap;
  flex-shrink: 0;
  position: relative;
  transition: background var(--app-motion-fast), color var(--app-motion-fast);

  &:hover {
    color: var(--td-text-color-primary);
  }

  &.active {
    color: var(--td-brand-color);
    font-weight: 600;

    &::after {
      content: '';
      position: absolute;
      left: 2px;
      right: 2px;
      bottom: 1px;
      height: 2px;
      border-radius: 2px 2px 0 0;
      background: var(--td-brand-color);
    }
  }

  .wiki-tab-count {
    font-size: var(--app-text-xs);
    padding: 0;
    line-height: 1;
    color: var(--td-text-color-placeholder);
  }

  &.active .wiki-tab-count {
    color: var(--td-brand-color);
    font-weight: 500;
  }
}

.wiki-page-item {
  min-height: var(--wiki-list-row-min-height);
  box-sizing: border-box;
  overflow: hidden;
  padding: 6px 10px 6px var(--wiki-list-inset-x);
  border-radius: var(--wiki-list-row-radius);
  cursor: pointer;
  margin-bottom: 0;
  user-select: none;
  transition: background var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    background: var(--td-bg-color-container-hover);
  }

  &.active {
    background: var(--td-bg-color-container-hover);

    .wiki-page-item-title {
      color: var(--td-brand-color);
    }
  }
}

.wiki-group-scroller {
  min-height: 60px;
  margin: 4px 0;
}

.wiki-page-item--list {
  height: 98px;
  padding: 8px 10px 8px var(--wiki-list-inset-x);
}

.wiki-page-item--list .wiki-page-item-title {
  display: block;
  font-size: var(--app-text-base);
  font-weight: 400;
  line-height: 20px;
  margin-bottom: 4px;
  color: var(--td-text-color-primary);
  transition: color var(--app-motion-fast) ease;
}

.wiki-page-item-summary {
  font-size: var(--app-text-sm);
  line-height: 1.5;
  color: var(--td-text-color-secondary);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  margin-bottom: 6px;
}

.wiki-page-item-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-placeholder);
}

.wiki-directory-item {
  height: 34px;
  box-sizing: border-box;
  overflow: hidden;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 10px 0 calc(var(--wiki-tree-depth, 0) * var(--wiki-tree-depth-indent, 14px) + var(--wiki-list-inset-x));
  border-radius: var(--wiki-list-row-radius);
  cursor: pointer;
  margin: 0;
  color: var(--td-text-color-secondary);
  background: transparent;
  user-select: none;
  transition: background var(--app-motion-fast) ease, color var(--app-motion-fast) ease;

  &:hover {
    background: var(--td-bg-color-container-hover);
    color: var(--td-text-color-primary);

    :deep(.wiki-directory-action--reveal) {
      opacity: 1;
    }
  }
}

.wiki-directory-rename-input {
  flex: 1;
  min-width: 0;
  height: 24px;
  border: 1px solid var(--td-brand-color);
  border-radius: var(--app-radius-xs);
  padding: 0 6px;
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  background: var(--td-bg-color-container);
  outline: none;
}

.wiki-directory-item--drop {
  background: var(--td-brand-color-light);
  box-shadow: inset 0 0 0 1px var(--td-brand-color);
}

.wiki-directory-item--editing {
  cursor: default;

  &:hover {
    background: transparent;
    color: var(--td-text-color-secondary);
  }
}

.wiki-folder-inline-actions {
  display: flex;
  gap: 2px;
  flex-shrink: 0;

  :deep(.t-button) {
    padding: 0 4px;
    height: 24px;
  }

  :deep(.wiki-folder-action-btn) {
    border-radius: var(--app-radius-xs);
    transition: all var(--app-motion-base) ease;

    .t-icon {
      font-size: var(--app-text-base);
    }
  }

  :deep(.wiki-folder-action-btn.confirm) {
    background: transparent;
    color: var(--td-text-color-secondary);

    &:hover {
      background: var(--td-bg-color-secondarycontainer);
      color: var(--td-brand-color);
    }
  }

  :deep(.wiki-folder-action-btn.cancel) {
    background: transparent;
    color: var(--td-text-color-secondary);

    &:hover {
      background: var(--td-bg-color-secondarycontainer);
      color: var(--td-error-color);
    }
  }
}

// While dragging, the whole list is the "move to root" target; a subtle inset
// ring signals it without inserting any element that would shift the layout.
.wiki-tree-list--root-drop {
  border-radius: var(--app-radius-sm);
  box-shadow: inset 0 0 0 1px var(--td-brand-color);
}

// In-place move confirmation anchored at the drop point (teleported to body).
.wiki-move-confirm-mask {
  position: fixed;
  inset: 0;
  z-index: 3500;
}

.wiki-move-confirm {
  position: fixed;
  // x/y are the drop coords; nudge so the card sits just below-right of the
  // cursor. max-width + viewport clamping keep it on-screen for edge drops.
  transform: translate(8px, 8px);
}

.wiki-directory-toggle,
.wiki-page-file-icon {
  flex: 0 0 auto;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-lg);
}

.wiki-directory-title,
.wiki-page-item-title {
  min-width: 0;
  flex: 1;
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.wiki-directory-title {
  font-weight: 600;
}

.wiki-directory-count {
  flex: 0 0 auto;
  min-width: 16px;
  text-align: right;
  font-size: var(--app-text-xs);
  line-height: 18px;
  color: var(--td-text-color-placeholder);
  font-variant-numeric: tabular-nums;
}

.wiki-directory-load-more {
  height: 30px;
  box-sizing: border-box;
  display: flex;
  align-items: center;
  gap: 6px;
  padding-left: calc(var(--wiki-tree-depth, 0) * var(--wiki-tree-depth-indent, 14px));
  border-radius: var(--app-radius-sm);
  cursor: pointer;
  margin: 1px 0;
  color: var(--td-brand-color);
  font-size: var(--app-text-sm);

  &:hover {
    background: var(--td-brand-color-light);
  }
}

.wiki-page-item--tree {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  min-height: 34px;
  padding: 4px 10px 4px calc(var(--wiki-tree-depth, 0) * var(--wiki-tree-depth-indent, 14px) + var(--wiki-list-inset-x));
  border-radius: var(--wiki-list-row-radius);
  margin: 0;

  &.active {
    .wiki-page-file-icon {
      color: var(--td-brand-color);
    }
  }
}

.wiki-page-item--tree .wiki-page-item-title {
  font-size: var(--app-text-base);
  font-weight: 400;
  line-height: 20px;
  color: var(--td-text-color-primary);
  transition: color var(--app-motion-fast) ease;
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
