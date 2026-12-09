<template>
  <div class="wiki-browser">
    <!-- Graph view (full screen) -->
    <template v-if="view === 'graph'">
      <div class="wiki-graph">
        <div ref="graphRef" class="wiki-graph-canvas"></div>

        <div v-if="graphReady" class="graph-navigation-hint">
          {{ $t('knowledgeEditor.wikiBrowser.graphNavigationHint') }}
        </div>

        <div v-if="graphReady && graphFocusGroup" class="graph-focus-bar"
          :class="{ 'focus-bar-shifted': graphDrawerVisible }">
          <t-dropdown v-if="graphGroupMenu.length" :options="graphGroupMenu" trigger="click" placement="top"
            attach="body" :max-height="320" @click="(item: any) => focusGraphGroup(String(item.value))">
            <button type="button" class="graph-focus-name" :title="$t('knowledgeEditor.wikiBrowser.focusGroupSwitch')">
              <span>{{ $t('knowledgeEditor.wikiBrowser.focusGroupViewing', { name: graphFocusGroup.name }) }}</span>
              <t-icon name="chevron-up" />
            </button>
          </t-dropdown>
          <span v-else class="graph-focus-name" :title="graphFocusGroup.name">
            {{ $t('knowledgeEditor.wikiBrowser.focusGroupViewing', { name: graphFocusGroup.name }) }}
          </span>
          <button type="button" class="graph-focus-back" @click="exitGraphFocus">
            <t-icon name="rollback" />
            <span>{{ $t('knowledgeEditor.wikiBrowser.focusGroupBack') }}</span>
            <kbd>Esc</kbd>
          </button>
        </div>

        <!-- Graph Search Overlay -->
        <div v-if="graphControlsVisible" class="wiki-graph-search-container">
          <div class="wiki-graph-search-row">
            <WikiDocumentRecovery ref="recoveryPanel" :knowledge-base-id="knowledgeBaseId" :can-edit="canEdit"
              @open-source-doc="id => emit('open-source-doc', id)" @open-page="navigateToSlug" @retried="loadStats" />

            <div class="wiki-graph-search">
              <t-select v-model="graphSearchValue" filterable :options="graphSearchEffectiveOptions"
                :loading="graphSearchLoading" :on-search="handleGraphRemoteSearch"
                :placeholder="$t('knowledgeEditor.wikiBrowser.searchPlaceholder')" @change="handleGraphSearchSelect"
                @enter="handleGraphSearchEnter" :popup-props="{ zIndex: 100 }" class="graph-search-select">
                <template #prefixIcon><t-icon name="search" /></template>
              </t-select>
            </div>
            <t-popup trigger="click" placement="bottom-right" :show-arrow="true"
              overlay-class-name="wiki-graph-help-popup">
              <div class="wiki-graph-help-trigger" role="button" tabindex="0"
                :title="$t('knowledgeEditor.wikiBrowser.helpButtonTitle')">
                <t-icon name="help-circle" />
              </div>
              <template #content>
                <div class="wiki-graph-help">
                  <div class="help-section-title">{{ $t('knowledgeEditor.wikiBrowser.helpTitle') }}</div>
                  <div class="help-rows">
                    <div class="help-row" v-for="row in graphHelpRows" :key="row.action">
                      <span class="help-key">{{ row.action }}</span>
                      <span class="help-desc">{{ row.desc }}</span>
                    </div>
                  </div>
                </div>
              </template>
            </t-popup>
          </div>
          <div v-if="stats && stats.pending_issues > 0" class="wiki-global-issues-status graph-issues-badge"
            @click="showGlobalIssuesDrawer = true">
            <t-icon name="error-circle" style="color: var(--td-warning-color);" />
            <span class="queue-text">{{ $t('knowledgeEditor.wikiBrowser.globalIssuesCount', {
              count:
                stats.pending_issues
            })
            }}</span>
          </div>
        </div>

        <!-- Legend Overlay -->
        <div v-if="graphControlsVisible" class="wiki-graph-legend" :class="{ 'legend-shifted': graphDrawerVisible }">
          <div class="legend-items">
            <div class="legend-item clickable" :class="{ disabled: !graphFilterTypes.has('summary') }"
              @click="toggleGraphFilterType('summary')">
              <span class="legend-dot" style="background: #0052d9"></span>
              {{ $t('knowledgeEditor.wikiBrowser.filterSummary') }}
            </div>
            <div class="legend-item clickable" :class="{ disabled: !graphFilterTypes.has('entity') }"
              @click="toggleGraphFilterType('entity')">
              <span class="legend-dot" style="background: #2ba471"></span>
              {{ $t('knowledgeEditor.wikiBrowser.filterEntity') }}
            </div>
            <div class="legend-item clickable" :class="{ disabled: !graphFilterTypes.has('concept') }"
              @click="toggleGraphFilterType('concept')">
              <span class="legend-dot" style="background: #e37318"></span>
              {{ $t('knowledgeEditor.wikiBrowser.filterConcept') }}
            </div>
            <div class="legend-item clickable" :class="{ disabled: !graphFilterTypes.has('synthesis') }"
              @click="toggleGraphFilterType('synthesis')">
              <span class="legend-dot" style="background: #0594fa"></span>
              {{ $t('knowledgeEditor.wikiBrowser.filterSynthesis') }}
            </div>
            <div class="legend-item clickable" :class="{ disabled: !graphFilterTypes.has('comparison') }"
              @click="toggleGraphFilterType('comparison')">
              <span class="legend-dot" style="background: #d54941"></span>
              {{ $t('knowledgeEditor.wikiBrowser.filterComparison') }}
            </div>
            <div v-if="graphFamiliarCount > 0" class="legend-item">
              <span class="legend-familiar-ring"></span>
              {{ $t('knowledgeEditor.wikiBrowser.legendFamiliar') }}
            </div>
            <template v-if="masteryEnabled">
              <div class="legend-divider legend-divider--inline"></div>
              <div class="legend-item clickable" :class="{ active: masteryTierFilter === 'touch' }"
                @click="setMasteryTier('touch')">
                <span class="legend-dot" style="background: #EDF4FA; box-shadow: inset 0 0 0 1px #C9D3DD"></span>
                {{ $t('knowledgeEditor.wikiBrowser.tierTouch') || '接触' }}
              </div>
              <div class="legend-item clickable" :class="{ active: masteryTierFilter === 'familiar' }"
                @click="setMasteryTier('familiar')">
                <span class="legend-dot" style="background: #5FAEC8"></span>
                {{ $t('knowledgeEditor.wikiBrowser.tierFamiliar') || '熟悉' }}
              </div>
              <div class="legend-item clickable" :class="{ active: masteryTierFilter === 'mastered' }"
                @click="setMasteryTier('mastered')">
                <span class="legend-dot" style="background: #D9A93F"></span>
                {{ $t('knowledgeEditor.wikiBrowser.tierMastered') || '掌握' }}
              </div>
              <div class="legend-item clickable" :class="{ active: masteryTierFilter === 'all' }"
                @click="setMasteryTier('all')">
                <span class="legend-dot legend-dot--all"></span>
                {{ $t('knowledgeEditor.wikiBrowser.tierAll') || '全部' }}
              </div>
            </template>
          </div>
          <div class="legend-divider"></div>
          <div class="legend-actions">
            <button v-if="graphUnlinkedSlugs.size > 0" type="button" class="legend-action graph-unlinked-toggle"
              :aria-pressed="showUnlinkedNodes" @click="toggleUnlinkedNodes">
              <span class="legend-action-icon"><t-icon :name="showUnlinkedNodes ? 'browse-off' : 'browse'" /></span>
              <span>{{ $t(showUnlinkedNodes ? 'knowledgeEditor.wikiBrowser.hideUnlinked' : 'knowledgeEditor.wikiBrowser.showUnlinked', { count: graphUnlinkedSlugs.size }) }}</span>
            </button>
            <div class="legend-action" :class="{ active: masteryEnabled }" @click="toggleMastery"
              :title="$t('knowledgeEditor.wikiBrowser.masteryToggleTitle') || '切换到知识引导视图'">
              <span class="legend-action-icon"><t-icon name="chart-line" /></span>
              <span>{{ masteryEnabled ? ($t('knowledgeEditor.wikiBrowser.exitMastery') || '退出引导') :
                ($t('knowledgeEditor.wikiBrowser.masteryToggle') || '知识引导') }}</span>
            </div>
            <div v-if="masteryEnabled" class="legend-action" @click="openMasteryProfile"
              :title="$t('knowledgeEditor.wikiBrowser.profileTitle') || '个人知识画像'">
              <span class="legend-action-icon"><t-icon name="user-circle" /></span>
              <span>{{ $t('knowledgeEditor.wikiBrowser.profileEntry') || '个人画像' }}</span>
            </div>
            <div class="legend-action" @click="fitGraphToView" title="Fit to View">
              <span class="legend-action-icon"><t-icon name="focus" /></span>
              <span>{{ $t('knowledgeEditor.wikiBrowser.fitView') || '适应屏幕' }}</span>
            </div>
            <div class="legend-action" @click="toggleArrows">
              <span class="legend-action-icon"><t-icon :name="showArrows ? 'browse-off' : 'browse'" /></span>
              <span>{{ showArrows ? $t('knowledgeEditor.wikiBrowser.hideArrows') :
                $t('knowledgeEditor.wikiBrowser.showArrows')
              }}</span>
            </div>
            <div v-if="graphMode === 'ego' && graphFrontierCount > 0" class="legend-action" @click="growFrontier"
              :title="$t('knowledgeEditor.wikiBrowser.growFrontierTitle', { count: graphFrontierCount })">
              <span class="legend-action-icon"><t-icon name="chart-bubble" /></span>
              <span>{{ $t('knowledgeEditor.wikiBrowser.growFrontier', { count: graphFrontierCount }) }}</span>
            </div>
            <div v-if="graphMode === 'ego'" class="legend-action" @click="loadGraph">
              <span class="legend-action-icon"><t-icon name="rollback" /></span>
              <span>{{ $t('knowledgeEditor.wikiBrowser.backToOverview') }}</span>
            </div>
          </div>
          <div v-if="graphMode === 'overview'" class="legend-detail">
            <div class="legend-detail-label">
              <span>{{ $t('knowledgeEditor.wikiBrowser.graphDetailLevel') }}</span>
              <span class="legend-detail-value">{{ graphDetailLabel }}</span>
            </div>
            <t-slider v-model="graphDetailLevel" :min="0" :max="GRAPH_DETAIL_MAX" :step="1"
              :marks="graphDetailMarks" :label="graphDetailLabel" />
            <div class="legend-detail-hint">{{ $t('knowledgeEditor.wikiBrowser.graphDetailHint') }}</div>
          </div>
          <template v-if="graphStatusCard">
            <div class="wiki-graph-status-card">
              <div class="status-card-header">
                <t-icon :name="graphStatusCard.icon" />
                <span class="status-card-title">{{ graphStatusCard.title }}</span>
              </div>
              <div class="status-card-primary" :title="graphStatusCard.primary">
                {{ graphStatusCard.primary }}
              </div>
              <div v-if="graphStatusCard.secondary" class="status-card-secondary">
                {{ graphStatusCard.secondary }}
              </div>
            </div>
          </template>
        </div>

        <div v-if="!graphReady" class="wiki-reader-empty wiki-graph-empty">
          <t-loading v-if="graphLoading" />
          <div v-else class="wiki-empty-icon">
            <t-icon name="chart-bubble" size="48px" />
          </div>
          <p class="wiki-empty-desc">{{ graphLoading ? $t('knowledgeEditor.wikiBrowser.graphEmpty') :
            $t('knowledgeEditor.wikiBrowser.graphNoData') }}</p>
        </div>

        <!-- Graph page detail drawer -->
        <t-drawer v-model:visible="graphDrawerVisible" :header="graphDrawerPage?.title || ''" size="480px"
          :footer="false" placement="right" :show-overlay="false" :close-btn="true" destroy-on-close
          class="wiki-graph-drawer">
          <template v-if="graphDrawerPage">
            <div class="wiki-reader-meta" style="margin-bottom: 8px;">
              <t-tag size="small" :theme="getTypeTheme(graphDrawerPage.page_type)" variant="light-outline">
                {{ getTypeLabel(graphDrawerPage.page_type) }}
              </t-tag>
              <span class="wiki-reader-meta-text">{{ $t('knowledgeEditor.wikiBrowser.version', {
                ver:
                  graphDrawerPage.version
              }) }}</span>
              <span v-if="masteryEnabled && drawerActiveSeconds > 0" class="wiki-reader-meta-text">
                · 本次阅读 {{ formatViewSeconds(drawerActiveSeconds) }}
                <template v-if="drawerActiveSeconds > PAGE_VIEW_MAX_SECONDS">
                  （计分按 {{ formatViewSeconds(PAGE_VIEW_MAX_SECONDS) }} 封顶）
                </template>
              </span>
              <t-button v-if="graphMode === 'ego' && graphCenter !== graphDrawerPage.slug" size="small"
                variant="outline" theme="default" style="margin-left: auto;" :disabled="!graphDrawerCanBloom"
                @click="loadBloomNeighbors(graphDrawerPage.slug)">
                {{ $t('knowledgeEditor.wikiBrowser.bloomNeighbors') }}
              </t-button>
              <t-button v-if="graphMode !== 'ego' || graphCenter !== graphDrawerPage.slug" size="small"
                variant="outline" theme="primary"
                :style="graphMode === 'ego' && graphCenter !== graphDrawerPage.slug ? '' : 'margin-left: auto;'"
                @click="loadEgoGraph(graphDrawerPage.slug)">
                {{ $t('knowledgeEditor.wikiBrowser.expandNeighbors') }}
              </t-button>
            </div>
            <div v-if="graphDrawerNeighborHint" class="wiki-drawer-neighbor-hint" style="margin-bottom: 16px;">
              {{ graphDrawerNeighborHint }}
            </div>
            <div v-if="masteryEnabled && graphRecommendations.length > 0" class="wiki-drawer-recommendations" style="margin-bottom: 16px;">
              <div class="wiki-drawer-recommendations-title">
                {{ $t('knowledgeEditor.wikiBrowser.recommendNext') || '继续探索' }}
              </div>
              <div class="wiki-drawer-recommendations-list">
                <button
                  v-for="(rec, idx) in graphRecommendations"
                  :key="rec.slug"
                  type="button"
                  class="wiki-recommendation-item"
                  @click="handleGraphSearchSelect(rec.slug)"
                >
                  <span class="wiki-recommendation-rank">{{ idx + 1 }}</span>
                  <span class="wiki-recommendation-title">{{ rec.title }}</span>
                </button>
              </div>
            </div>
            <div ref="drawerBodyRef" class="wiki-reader-body" v-html="graphDrawerContent"
              @click="handleGraphDrawerClick"></div>
          </template>
        </t-drawer>

        <!-- 个人知识画像：查看 / 导出 / 删除 -->
        <t-dialog v-model:visible="showProfileDialog"
          :header="$t('knowledgeEditor.wikiBrowser.profileTitle') || '个人知识画像'" width="680px" :footer="false"
          class="mastery-profile-dialog">
          <div v-if="profileLoading" class="mp-loading"><t-loading /></div>
          <template v-else>
            <div class="mp-overview">
              <div class="mp-card mp-mastered">
                <div class="mp-num">{{ profileTierCount.mastered }}</div>
                <div class="mp-lbl">{{ $t('knowledgeEditor.wikiBrowser.tierMastered') || '掌握' }}</div>
              </div>
              <div class="mp-card mp-familiar">
                <div class="mp-num">{{ profileTierCount.familiar }}</div>
                <div class="mp-lbl">{{ $t('knowledgeEditor.wikiBrowser.tierFamiliar') || '熟悉' }}</div>
              </div>
              <div class="mp-card mp-touch">
                <div class="mp-num">{{ profileTierCount.touch }}</div>
                <div class="mp-lbl">{{ $t('knowledgeEditor.wikiBrowser.tierTouch') || '接触' }}</div>
              </div>
              <div class="mp-card mp-none">
                <div class="mp-num">{{ profileTierCount.none }}</div>
                <div class="mp-lbl">{{ $t('knowledgeEditor.wikiBrowser.tierNone') || '不了解' }}</div>
              </div>
            </div>
            <div class="mp-hint">
              {{ $t('knowledgeEditor.wikiBrowser.profileHint') || '水位高度表示十档掌握程度，颜色表示状态区间。删除画像只清空你的个人知识状态，不影响知识库内容与其他用户。' }}
            </div>
            <div v-if="profileRows.length === 0" class="mp-empty">
              {{ $t('knowledgeEditor.wikiBrowser.profileEmpty') || '暂无行为证据。浏览、引用或点赞后，这里会生成你的知识画像。' }}
            </div>
            <div v-else class="mp-list">
              <div v-for="row in profileRows" :key="row.slug" class="mp-row">
                <span class="mp-name" :title="row.title || row.slug">{{ row.title || row.slug }}</span>
                <span class="mp-tier" :class="'mp-tier-' + row.tier">{{ tierLabel(row.tier) }}</span>
                <span class="mp-level">{{ row.level }}%</span>
              </div>
            </div>
            <div class="mp-actions">
              <t-button variant="outline" :loading="profileExporting" @click="handleExportProfile">
                <template #icon><t-icon name="download" /></template>
                {{ $t('knowledgeEditor.wikiBrowser.profileExport') || '导出 HTML' }}
              </t-button>
              <t-popconfirm theme="danger"
                :content="$t('knowledgeEditor.wikiBrowser.profileDeleteConfirm') || '将清空你的全部个人知识状态，图谱回到初始灰色；不影响知识库内容、其他用户与检索个性化。此操作不可撤销，确定删除？'"
                @confirm="handleDeleteProfile">
                <t-button theme="danger" variant="outline" :loading="profileDeleting">
                  <template #icon><t-icon name="delete" /></template>
                  {{ $t('knowledgeEditor.wikiBrowser.profileDelete') || '删除画像' }}
                </t-button>
              </t-popconfirm>
            </div>
          </template>
        </t-dialog>
      </div>
    </template>

    <!-- Browser view (left list + right reader) -->
    <template v-else>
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
            <div v-if="searchResults.length === 0 && !loading" class="wiki-empty-state">
              <p class="wiki-empty-desc">{{ $t('knowledgeEditor.wikiBrowser.searchNoResults') || '没有找到匹配的页面' }}</p>
            </div>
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
            <div v-if="!hasContentPages && !loading" class="wiki-empty-state">
              <div class="wiki-empty-icon">
                <t-icon name="file-unknown" size="36px" />
              </div>
              <p class="wiki-empty-title">{{ $t('knowledgeEditor.wikiBrowser.emptyTitle') }}</p>
              <p class="wiki-empty-desc">{{ $t('knowledgeEditor.wikiBrowser.emptyDesc') }}</p>
            </div>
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
              <div v-if="!editingPage" ref="readerBodyRef" class="wiki-reader-body" v-html="renderedContent"
                @click="handleContentClick">
              </div>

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
                 body are handled by handleContentClick just like a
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
              <div v-if="indexLoading && !indexMarkdown" class="wiki-reader-empty">
                <p class="wiki-empty-title">{{ $t('knowledgeEditor.wikiBrowser.loading') }}</p>
              </div>
              <template v-else-if="indexMarkdown">
                <div ref="indexBodyRef" class="wiki-reader-body wiki-index-body" v-html="renderedIndexMarkdown"
                  @click="handleContentClick"></div>
                <div v-if="indexHasMore" ref="indexSentinelRef" class="wiki-index-sentinel">
                  <span v-if="indexLoading" class="wiki-index-loading">
                    {{ $t('knowledgeEditor.wikiBrowser.loading') }}
                  </span>
                </div>
              </template>
              <div v-else-if="!indexLoading" class="wiki-reader-empty">
                <p class="wiki-empty-title">{{ $t('knowledgeEditor.wikiBrowser.indexEmpty') }}</p>
              </div>
            </template>

            <!-- No page selected -->
            <div v-else class="wiki-reader-empty">
              <div class="wiki-empty-icon">
                <t-icon name="browse" size="48px" />
              </div>
              <p class="wiki-empty-title" v-if="hasContentPages">{{ $t('knowledgeEditor.wikiBrowser.selectPageHint') }}
              </p>
              <template v-else>
                <p class="wiki-empty-title">{{ $t('knowledgeEditor.wikiBrowser.emptyTitle') }}</p>
                <p class="wiki-empty-desc">{{ $t('knowledgeEditor.wikiBrowser.emptyDesc') }}</p>
              </template>
            </div>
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
import { ref, computed, reactive, shallowRef, onMounted, onUnmounted, watch, nextTick } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useSettingsStore } from '@/stores/settings'
import { useI18n } from 'vue-i18n'
import { marked, Renderer, type Tokens } from 'marked'
import { ensureLiteralSingleTildeOnGlobalMarked } from '@/utils/markedLiteralTilde'
import { MessagePlugin } from 'tdesign-vue-next'
import WikiDocumentRecovery from './WikiDocumentRecovery.vue'
import { RecycleScroller } from 'vue-virtual-scroller'
import { hydrateProtectedFileImages, sanitizeMarkdownHTML } from '@/utils/security'
import type { ProtectedFileAccessContext } from '@/utils/protectedFileAccess'
import picturePreview from '@/components/picture-preview.vue'
import WikiFolderActions from './WikiFolderActions.vue'
import WikiRevisionDrawer from './WikiRevisionDrawer.vue'
import {
  expandedWikiDirectoryPaths,
  expandWikiDirectoryPath,
} from './wikiDirectoryState'
import { resolveWikiBacklinkTitle } from './wikiBacklinkTitles'
import { createWikiMarkdownRenderer, renderWikiMermaid } from './wikiMermaid'
import { buildGraphLayout, graphNodeRadius, stepGraphLayout, visibleGraphLabels, graphPointBounds, initialGraphViewport, graphClusterOutline, graphLandmarkTitle, graphDetailSlugs, graphDetailLevelForSlug, GRAPH_DETAIL_MAX, type GraphBounds, type GraphCluster, type LayoutPlacement } from './wikiGraphLayout'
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
  getWikiGraph,
  getWikiStats,
  searchWikiPages,
  listWikiIssues,
  updateWikiIssueStatus,
  type WikiPage,
  type WikiFolderNode,
  type WikiGraphData,
  type WikiStats,
  type WikiPageIssue,
  type WikiIndexGroup,
  type WikiIndexEntryDTO,
} from '@/api/wiki'
import { recordPageView, recordExposure, markExposureClicked, getMasteryProfile, deleteMasteryProfile, exportMasteryProfile, type MasteryNodeDetail } from '@/api/memory'

const router = useRouter()
const route = useRoute()
const assistant = useAssistantStore()
const settingsStore = useSettingsStore()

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

// Wiki content can reference objects owned by the KB's source tenant (shared
// KBs), which the tenant-scoped /files proxy rejects as cross-tenant.
const kbFileAccess = computed<ProtectedFileAccessContext>(() => ({
  mode: 'knowledgeBase',
  kbId: props.knowledgeBaseId,
}))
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
// handleContentClick as regular page bodies.
const indexMarkdown = ref('')
const indexLoading = ref(false)
const indexAvailable = ref(false)
// Per-section pagination cursor. Empty string = not yet loaded; empty
// cursor AFTER a load = that section is exhausted. `indexSectionIdx`
// tracks which section in INDEX_SECTION_ORDER is "next to load" — we
// advance to the following section only when the current one runs out.
const indexSections = ref<Record<string, { loaded: boolean; cursor: string; total: number }>>({})
const indexSectionIdx = ref(0)
const indexBodyRef = ref<HTMLElement | null>(null)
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
const graphData = ref<WikiGraphData | null>(null)
const searchQuery = ref('')
const graphSearchValue = ref('')
const graphRef = ref<HTMLElement | null>(null)
const readerBodyRef = ref<HTMLElement | null>(null)
const drawerBodyRef = ref<HTMLElement | null>(null)
const loading = ref(false)
const graphLoading = ref(false)
const graphReady = ref(false)
// Search and type filters must survive an empty or failed render, otherwise
// the user has no way to leave that state.
const graphControlsVisible = computed(() => graphReady.value || (!graphLoading.value && graphData.value !== null))
const showArrows = ref(true)
const showUnlinkedNodes = ref(true)
const graphUnlinkedSlugs = computed(() => {
  const data = graphData.value
  const endpoints = new Set((data?.edges ?? []).flatMap(e => [e.source, e.target]))
  return new Set((data?.nodes ?? []).filter(n => n.link_count === 0 && !endpoints.has(n.slug)).map(n => n.slug))
})
function toggleUnlinkedNodes() {
  showUnlinkedNodes.value = !showUnlinkedNodes.value
  if (showUnlinkedNodes.value && graphMode.value === 'overview' && graphDetailLevel.value < GRAPH_DETAIL_MAX) {
    // Shelf pages require full detail; the synchronous watcher renders them.
    graphDetailLevel.value = GRAPH_DETAIL_MAX
    return
  }
  if (!showUnlinkedNodes.value && graphSelectedSlug.value && graphUnlinkedSlugs.value.has(graphSelectedSlug.value)) {
    graphSelectedSlug.value = null
    graphHighlightSlug.value = null
    graphDrawerVisible.value = false
  }
  renderGraph()
}

// 知识引导视图开关：开启后节点按掌握状态水位着色，并显示边界涟漪。
// 持久化到 localStorage（与 stores/ui.ts 的 sidebar_collapsed 同一写法），
// 避免用户每次进 Wiki 都要重新关一次——那本身就是设计文档 §十一.3 要避免的打扰。
// 注意：「关闭」只是不显示，并不删除画像数据（对应 §十二 的独立删除入口）。
const MASTERY_ENABLED_KEY = 'weknora_mastery_enabled'
const masteryEnabled = ref(localStorage.getItem(MASTERY_ENABLED_KEY) === 'true')
// 状态档筛选：'all' 不过滤，'touch'/'familiar'/'mastered' 只看对应掌握档的节点。
const masteryTierFilter = ref<'all' | 'touch' | 'familiar' | 'mastered'>('all')
// 点击中心节点后生成的「下一步推荐」（最多 3 个一跳边界候选），供抽屉展示，
// 与地图涟漪共用同一批候选。
const graphRecommendations = ref<{ slug: string; title: string; type: string }[]>([])

// ─── 个人知识画像：查看 / 导出 / 删除 ───
const showProfileDialog = ref(false)
const profileLoading = ref(false)
const profileExporting = ref(false)
const profileDeleting = ref(false)
const profileRows = ref<MasteryNodeDetail[]>([])

const MASTERY_TIER_LABEL: Record<string, string> = {
  mastered: '掌握',
  familiar: '熟悉',
  touch: '接触',
  none: '不了解',
}
function tierLabel(tier: string): string {
  return MASTERY_TIER_LABEL[tier] || tier
}

const profileTierCount = computed(() => {
  const c = { mastered: 0, familiar: 0, touch: 0, none: 0 }
  for (const r of profileRows.value) {
    if (r.tier in c) c[r.tier as keyof typeof c]++
  }
  return c
})

// openMasteryProfile 拉取画像明细并按水位降序展示。
async function openMasteryProfile() {
  showProfileDialog.value = true
  profileLoading.value = true
  try {
    const res = (await getMasteryProfile(props.knowledgeBaseId)) as
      | { data?: MasteryNodeDetail[] }
      | MasteryNodeDetail[]
    const rows = (Array.isArray(res) ? res : res?.data ?? []) as MasteryNodeDetail[]
    profileRows.value = [...rows].sort(
      (a, b) => b.level - a.level || (a.title || a.slug).localeCompare(b.title || b.slug),
    )
  } catch (e) {
    console.error('Failed to load mastery profile:', e)
    profileRows.value = []
    MessagePlugin.error(t('knowledgeEditor.wikiBrowser.profileLoadFailed') || '加载个人画像失败')
  } finally {
    profileLoading.value = false
  }
}

// handleExportProfile 下载后端渲染的 HTML 报告（带鉴权，走 blob）。
async function handleExportProfile() {
  profileExporting.value = true
  try {
    const blob = await exportMasteryProfile(props.knowledgeBaseId)
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = 'mastery-profile.html'
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
    URL.revokeObjectURL(url)
    MessagePlugin.success(t('knowledgeEditor.wikiBrowser.profileExportSuccess') || '画像已导出')
  } catch (e) {
    console.error('Failed to export mastery profile:', e)
    MessagePlugin.error(t('knowledgeEditor.wikiBrowser.profileExportFailed') || '导出失败')
  } finally {
    profileExporting.value = false
  }
}

// handleDeleteProfile 清空个人知识画像，成功后重拉图谱让水位归零。
async function handleDeleteProfile() {
  profileDeleting.value = true
  try {
    await deleteMasteryProfile()
    profileRows.value = []
    MessagePlugin.success(t('knowledgeEditor.wikiBrowser.profileDeleteSuccess') || '画像已删除')
    showProfileDialog.value = false
    if (masteryEnabled.value && props.view === 'graph') {
      loadGraph()
    }
  } catch (e) {
    console.error('Failed to delete mastery profile:', e)
    MessagePlugin.error(t('knowledgeEditor.wikiBrowser.profileDeleteFailed') || '删除失败')
  } finally {
    profileDeleting.value = false
  }
}

// 掌握水位 → 状态档区间（左闭右开），与后端 Level 的十档划分一致。
const MASTERY_TIER_RANGE: Record<'touch' | 'familiar' | 'mastered', [number, number]> = {
  touch: [10, 40],
  familiar: [40, 70],
  mastered: [70, 101],
}

// Graph filtering
const graphFilterTypes = ref<Set<string>>(new Set(['summary', 'entity', 'concept', 'synthesis', 'comparison', 'index']))

// Graph slicing state. The backend caps an overview fetch at 500 nodes —
// tens-of-thousands-page wikis would otherwise crash the browser trying to
// render 100k SVG elements. `graphMode` tracks whether we're on the
// overview landing or drilled into an ego neighborhood so the UI can offer
// "back to overview" and show the truncation hint.
const graphMode = ref<'overview' | 'ego'>('overview')
const graphCenter = ref<string>('')
// Start with every fetched page. The user can reduce detail to landmarks or
// their nearby pages. Ego hides the control and keeps every returned node.
const graphDetailLevel = ref(GRAPH_DETAIL_MAX)
const graphDetailMarks = computed<Record<number, string>>(() => ({
  0: t('knowledgeEditor.wikiBrowser.graphDetailOverview'),
  1: t('knowledgeEditor.wikiBrowser.graphDetailOneHop'),
  2: t('knowledgeEditor.wikiBrowser.graphDetailTwoHops'),
  [GRAPH_DETAIL_MAX]: t('knowledgeEditor.wikiBrowser.graphDetailAll'),
}))
const graphDetailLabel = computed(() => graphDetailMarks.value[graphDetailLevel.value])
const graphDetailClusters = shallowRef<GraphCluster[]>([])
const graphDetailPlacements = shallowRef(new Map<string, LayoutPlacement>())
const GRAPH_OVERVIEW_LIMIT = 500
const GRAPH_EGO_LIMIT = 500
const GRAPH_EGO_DEFAULT_DEPTH = 1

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
    handleGraphSearchSelect(slug)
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

// toggleGraphFilterType flips a page_type in the active allow-list and
// refetches the graph from the server. Client-side DOM hiding used to
// suffice when the canvas contained every page, but once we cap the
// overview at top-500 by link_count, hiding the "summary" type just
// blanks out most of the canvas without surfacing the next 500 nodes
// that would qualify under the narrowed filter. Re-asking the server
// keeps the top-N always relevant to what the user said they wanted to
// see, at the cost of one network round-trip per toggle.
async function toggleGraphFilterType(type: string) {
  const newSet = new Set(graphFilterTypes.value)
  if (newSet.has(type)) {
    newSet.delete(type)
  } else {
    newSet.add(type)
  }
  graphFilterTypes.value = newSet

  // Dismiss any highlight/drawer that no longer matches the new filter
  // before we repaint, otherwise the old selection can linger against
  // freshly-rendered elements that were never built for it.
  graphHighlightSlug.value = null
  if (graphSelectedSlug.value && !newSet.has(
    graphData.value?.nodes.find(n => n.slug === graphSelectedSlug.value)?.page_type || ''
  )) {
    graphSelectedSlug.value = null
    graphDrawerVisible.value = false
  }

  if (graphMode.value === 'ego' && graphCenter.value) {
    await loadEgoGraph(graphCenter.value)
  } else {
    await loadGraph()
  }
}

// applyGraphFilters is retained as a no-op for compatibility with a
// handful of callers that used to nudge the client-side hide/show state
// (e.g. handleGraphSearchSelect re-enabling a filtered-out type before
// centering on it). With server-side filtering the allow-list change
// itself triggers a refetch via the watcher in toggleGraphFilterType,
// so this function no longer has to do anything.
function applyGraphFilters() {
  // Intentionally empty: server-side filtering handles the actual
  // node/edge membership when the allow-list changes.
}

// Group focus is entered from a landmark caption. Leaving it restores the
// viewport the user had before the first focus, not a fit-to-view.
const graphFocusGroup = ref<{ key: string; name: string } | null>(null)
let graphFocusReturnViewport: { scale: number; x: number; y: number } | null = null
// Every focusable group, so the focus bar can switch to groups off screen.
const graphGroups = ref<{ key: string; name: string; count: number }[]>([])
let graphGroupFocusers = new Map<string, () => void>()
const graphGroupMenu = computed(() => graphGroups.value
  .filter(group => group.key !== graphFocusGroup.value?.key)
  .map(group => ({ value: group.key, content: `${group.name} · ${group.count}` })))

function focusGraphGroup(key: string) {
  graphGroupFocusers.get(key)?.()
}

function exitGraphFocus() {
  if (!graphFocusGroup.value) return
  graphFocusedSlugs.clear()
  graphGroupMembersDirty = true
  graphFocusGroup.value = null
  const back = graphFocusReturnViewport
  graphFocusReturnViewport = null
  clearHighlight(graphNodeElsRef, graphEdgeElsRef)
  if (back && graphPanZoomRef) graphPanZoomRef.flyTo(back.x, back.y, back.scale, 500)
}

// Fit graph to view
function fitGraphToView() {
  graphFocusedSlugs.clear()
  graphGroupMembersDirty = true
  graphFocusGroup.value = null
  graphFocusReturnViewport = null
  if (!graphReady.value || !graphPanZoomRef || !graphRef.value || graphNodes.length === 0) return
  clearHighlight(graphNodeElsRef, graphEdgeElsRef)

  const container = graphRef.value
  const width = container.clientWidth
  const height = container.clientHeight

  // Find bounding box of all VISIBLE nodes
  let minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity
  let visibleCount = 0

  for (const node of graphNodes) {
    // Every node in graphNodes is a visible candidate now that filtering
    // is server-side — no need to recheck the client-side allow-list.
    minX = Math.min(minX, node.x)
    minY = Math.min(minY, node.y)
    maxX = Math.max(maxX, node.x)
    maxY = Math.max(maxY, node.y)
    visibleCount++
  }

  if (visibleCount === 0) return // No visible nodes

  // Include the separate shelves as well as the live node coordinates.
  if (graphLayoutBounds) {
    minX = Math.min(minX, graphLayoutBounds.left)
    minY = Math.min(minY, graphLayoutBounds.top)
    maxX = Math.max(maxX, graphLayoutBounds.right)
    maxY = Math.max(maxY, graphLayoutBounds.bottom)
  }

  // Calculate center of the bounding box
  const cx = (minX + maxX) / 2
  const cy = (minY + maxY) / 2

  // Calculate scale to fit the bounding box (with some padding)
  const padding = 100
  const boxWidth = Math.max(maxX - minX, 100)
  const boxHeight = Math.max(maxY - minY, 100)

  // Reserve room for the legend or page drawer instead of fitting nodes
  // underneath them. The canvas still pans freely into the reserved space.
  const sidebarWidth = graphDrawerVisible.value ? 480 : Math.min(240, width * 0.25)
  const availableWidth = Math.max(160, width - sidebarWidth)
  const scaleX = Math.max(100, availableWidth - padding * 2) / boxWidth
  const scaleY = Math.max(100, height - padding * 2) / boxHeight
  const targetScale = Math.max(0.005, Math.min(2, Math.min(scaleX, scaleY)))

  // Offset center if drawer is open
  const targetCx = availableWidth / 2
  const targetCy = height / 2

  // Target translation
  const targetTx = targetCx - cx * targetScale
  const targetTy = targetCy - cy * targetScale

  graphPanZoomRef.flyTo(targetTx, targetTy, targetScale, 600)
}

const graphDrawerVisible = ref(false)
const graphDrawerPage = ref<WikiPage | null>(null)
// 浏览埋点：drawer 打开时按活跃秒数计时（失焦暂停），关闭时结算上报。
const drawerActiveSeconds = ref(0)
let drawerOpenSlug = ''
let drawerTimer: number | null = null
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

// Rendered content for graph drawer
const graphDrawerContent = computed(() => {
  if (!graphDrawerPage.value) return ''
  return renderMarkdown(graphDrawerPage.value.content)
})

// graphDrawerNeighborStatus describes, for the currently open drawer page,
// how the canvas relates to the KB-wide neighborhood of the node. The
// accounting is subtler than a simple "shown vs link_count" because three
// different situations produce different interpretations of a gap:
//
//   ego center — the backend already returned every neighbor reachable
//     through BFS at depth 1+. Any difference between `link_count` and
//     the visible degree is pages that couldn't be traversed (dead refs,
//     type-filtered pages, soft-deleted neighbors), NOT pages we can
//     still fetch. Expanding or blooming from the center does nothing
//     useful, so we flag it as fullyExplored and disable the buttons.
//
//   ego non-center — difference IS "neighbors not yet loaded". The user
//     can bloom to pull them in. This is the main signal for the dashed
//     expansion ring.
//
//   overview — difference is "neighbors that didn't make top-500", and
//     the fix isn't bloom (overview doesn't bloom) but pivoting to ego.
//     We still disable Bloom (it's an ego-only op) but leave Expand
//     enabled so the user can drill down.
const graphDrawerNeighborStatus = computed(() => {
  const page = graphDrawerPage.value
  if (!page) return null
  const data = graphData.value
  if (!data) return null
  const node = data.nodes.find(n => n.slug === page.slug)
  if (!node) {
    // Drawer is open on a page that isn't currently on the canvas (e.g.
    // the user just clicked a wiki-link that triggered an ego pivot and
    // we're between data update and re-render). Treat as unknown so the
    // button stays enabled — the pivot will populate neighbors shortly.
    return null
  }
  // Undirected degree within the current subgraph. Both incoming and
  // outgoing edges count toward a visible neighbor, matching how
  // link_count is computed server-side (in+out).
  const neighbors = new Set<string>()
  for (const e of data.edges) {
    if (e.source === page.slug) neighbors.add(e.target)
    else if (e.target === page.slug) neighbors.add(e.source)
  }
  const visible = neighbors.size
  const total = node.link_count || 0
  // hidden can go negative in a rare corner case — a neighbor might be
  // visible via an edge that the link_count counter didn't know about
  // (e.g. a broken-link cleanup happened after the snapshot). Clamp.
  const hidden = Math.max(0, total - visible)
  const isEgoCenter = data.meta?.mode === 'ego' && data.meta.center === page.slug
  const isOverview = data.meta?.mode === 'overview'
  return {
    visible,
    total,
    hidden,
    isEgoCenter,
    isOverview,
    // fullyExplored drives the disabled state of the expand/bloom buttons.
    // True when either there's genuinely nothing to load, or when we're
    // on the ego center and any remaining gap is unreachable (dead refs
    // / filtered out).
    fullyExplored: total === 0 || visible >= total || isEgoCenter,
  }
})

const graphDrawerNeighborHint = computed(() => {
  const status = graphDrawerNeighborStatus.value
  if (!status) return ''
  if (status.total === 0) {
    return t('knowledgeEditor.wikiBrowser.neighborsNone')
  }
  if (status.visible >= status.total) {
    // All neighbors already visible. Expand still does something useful
    // though — it pivots the canvas to just this node's neighborhood,
    // giving the user a focused N-node view instead of wading through
    // the 500-node overview. Say so rather than sounding like a dead end.
    return t('knowledgeEditor.wikiBrowser.neighborsAllShown', { total: status.total })
  }
  if (status.isEgoCenter) {
    // hidden > 0 but can't be loaded — distinguish from "未加载".
    return t('knowledgeEditor.wikiBrowser.neighborsCenterUnreachable', {
      visible: status.visible,
      total: status.total,
      hidden: status.hidden,
    })
  }
  if (status.isOverview) {
    // hidden means "not in the top-500 subgraph"; bloom doesn't help
    // here, expand/pivot does.
    return t('knowledgeEditor.wikiBrowser.neighborsOverviewHidden', {
      visible: status.visible,
      total: status.total,
      hidden: status.hidden,
    })
  }
  return t('knowledgeEditor.wikiBrowser.neighborsProgress', {
    visible: status.visible,
    total: status.total,
    hidden: status.hidden,
  })
})

// graphDrawerCanBloom is true when clicking Bloom would actually add
// new nodes to the canvas. Bloom is additive so we only disable it when
// there's nothing to add: either the node is the ego center (BFS already
// gave us everything reachable) or every one of its neighbors is already
// on screen.
const graphDrawerCanBloom = computed(() => {
  const status = graphDrawerNeighborStatus.value
  if (!status) return true
  if (status.isEgoCenter) return false
  return status.hidden > 0
})

// graphFrontierCount powers the legend's "Grow frontier (N)" button. It
// counts nodes on the current ego canvas that the user can still expand
// outward from — matches the filter used by growFrontier() itself so
// the button count can never disagree with what the click actually
// expands. Hidden when 0 so the button disappears once the local
// neighborhood is fully explored (or only Index/Log super-nodes remain).
const graphFrontierCount = computed(() => {
  const data = graphData.value
  if (!data || data.meta?.mode !== 'ego') return 0
  const visibleDegree = new Map<string, number>()
  for (const e of data.edges) {
    visibleDegree.set(e.source, (visibleDegree.get(e.source) ?? 0) + 1)
    visibleDegree.set(e.target, (visibleDegree.get(e.target) ?? 0) + 1)
  }
  let count = 0
  const centerSlug = data.meta?.center || ''
  for (const n of data.nodes) {
    if (isFrontierCandidate(n, centerSlug, visibleDegree.get(n.slug) ?? 0)) {
      count += 1
    }
  }
  return count
})

const graphFamiliarCount = computed(() => graphData.value?.meta?.familiar_count || 0)

// graphStatusCard drives the little summary panel below the legend.
//
// The old design ("以 A 为中心 · 1 跳 · 7 个节点" / "showing 500 / 40000,
// click a node to expand neighbors") crammed four pieces of info into a
// single line of running prose — the most important bit (what page the
// user is focused on) got lost between the jargon ("1 跳") and the
// imperative tail ("click a node...").
//
// The card version separates the three jobs into visible slots:
//   header  → icon + short mode name, tells the user "am I looking at
//             the whole wiki or at one page's neighborhood"
//   primary → the noun that identifies the current view (page title in
//             ego mode, "X / Y 个节点" in overview)
//   secondary → optional subline with type badge / hint / progress
//
// We also resolve `meta.center` (a slug) to the actual page title via
// graphData.nodes so users see "北京市昌职…" instead of "entity/beijing-..."
// — a common complaint with the old hint.
// graphHelpRows is the content of the ? popup. Keeping it in a computed
// rather than the template lets us i18n each action/description in one
// place and also makes it trivially extensible — new shortcuts land as
// one row addition each rather than a full template rewrite. The order
// below is "most common → rarest"; users don't typically read past the
// first few rows.
const graphHelpRows = computed(() => [
  { action: t('knowledgeEditor.wikiBrowser.helpClickAction'), desc: t('knowledgeEditor.wikiBrowser.helpClickDesc') },
  { action: t('knowledgeEditor.wikiBrowser.helpDblClickAction'), desc: t('knowledgeEditor.wikiBrowser.helpDblClickDesc') },
  { action: t('knowledgeEditor.wikiBrowser.helpShiftClickAction'), desc: t('knowledgeEditor.wikiBrowser.helpShiftClickDesc') },
  { action: t('knowledgeEditor.wikiBrowser.helpHoverPlusAction'), desc: t('knowledgeEditor.wikiBrowser.helpHoverPlusDesc') },
  { action: t('knowledgeEditor.wikiBrowser.helpDragAction'), desc: t('knowledgeEditor.wikiBrowser.helpDragDesc') },
  { action: t('knowledgeEditor.wikiBrowser.helpPanAction'), desc: t('knowledgeEditor.wikiBrowser.helpPanDesc') },
  { action: t('knowledgeEditor.wikiBrowser.helpZoomAction'), desc: t('knowledgeEditor.wikiBrowser.helpZoomDesc') },
])

const graphStatusCard = computed((): { icon: string; title: string; primary: string; secondary: string } | null => {
  const data = graphData.value
  if (!data?.meta) return null
  const meta = data.meta
  if (meta.mode === 'ego' && meta.center) {
    const centerNode = data.nodes.find(n => n.slug === meta.center)
    const centerTitle = centerNode?.title || meta.center
    const typeLabel = centerNode ? getTypeLabel(centerNode.page_type) : ''
    // Subtract 1 so the count means "related nodes" (excluding the
    // center itself) — matches how users count "connections". If the
    // count is 0 the center is an isolated page.
    const relatedCount = Math.max(0, meta.returned - 1)
    const secondaryParts: string[] = []
    if (typeLabel) secondaryParts.push(typeLabel)
    secondaryParts.push(t('knowledgeEditor.wikiBrowser.cardRelatedNodes', { count: relatedCount }))
    return {
      icon: 'focus',
      title: t('knowledgeEditor.wikiBrowser.cardEgoTitle'),
      primary: centerTitle,
      secondary: secondaryParts.join(' · '),
    }
  }
  if (meta.mode === 'overview') {
    if (graphDetailLevel.value < GRAPH_DETAIL_MAX) {
      return {
        icon: 'chart-bubble',
        title: t('knowledgeEditor.wikiBrowser.cardOverviewTitle'),
        primary: t('knowledgeEditor.wikiBrowser.cardOverviewPrimary', {
          returned: graphDetailSlugs(
            graphDetailClusters.value,
            graphDetailPlacements.value,
            graphDetailLevel.value,
          ).size,
          total: meta.total,
        }),
        secondary: t('knowledgeEditor.wikiBrowser.cardOverviewDetailHint'),
      }
    }
    const hiddenCount = showUnlinkedNodes.value ? 0 : graphUnlinkedSlugs.value.size
    const secondary = hiddenCount > 0
      ? t('knowledgeEditor.wikiBrowser.unlinkedHidden', { count: hiddenCount })
      : meta.truncated
      ? t('knowledgeEditor.wikiBrowser.cardOverviewHintTruncated')
      : t('knowledgeEditor.wikiBrowser.cardOverviewHintFull')
    return {
      icon: 'chart-bubble',
      title: t('knowledgeEditor.wikiBrowser.cardOverviewTitle'),
      primary: t('knowledgeEditor.wikiBrowser.cardOverviewPrimary', {
        returned: data.nodes.length - hiddenCount,
        total: meta.total,
      }),
      secondary,
    }
  }
  return null
})

const imagePreviewVisible = ref(false)
const imagePreviewUrl = ref('')

function closeImagePreview() {
  imagePreviewVisible.value = false
  imagePreviewUrl.value = ''
}

watch(graphDrawerContent, async () => {
  await nextTick()
  if (drawerBodyRef.value) {
    await hydrateProtectedFileImages(drawerBodyRef.value, kbFileAccess.value)
    await renderWikiMermaid(drawerBodyRef.value)
  }
})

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

async function openGraphDrawer(slug: string) {
  try {
    const res = await getWikiPage(props.knowledgeBaseId, slug)
    graphDrawerPage.value = (res as any).data || res as any
    // 抽屉内连续换页（推荐/内容链接）时先结算上一页，时长不被覆盖丢弃。
    flushPageView()
    startPageViewTimer(slug)
    graphDrawerVisible.value = true
  } catch (e) {
    console.error(`Failed to load page ${slug}:`, e)
  }
}

// 有效浏览的最短时长（秒），低于此值视为误触/扫视，不上报。
const PAGE_VIEW_MIN_SECONDS = 5
// 单次有效浏览的计分上限（秒），只约束「上报与计分」，不约束计时显示。
// 取 300 而非更长：单次满分 = 浏览 2 分 + 时长 300/60 = 5 分，共 7 分，
// 低于饱和阈值 12 分（mastery.SatScore），因此「掌握」只能来自多次回访，
// 一次长时间挂机无法把水位直接顶到 100。
// 改动时必须与后端 types.MasteryMaxPageViewSeconds 同步（服务端会再次钳制）。
const PAGE_VIEW_MAX_SECONDS = 300

// 启动活跃计时：失焦或标签页隐藏时暂停，只累计真正停留在页面上的秒数。
//
// 计时器不会因到达计分上限而停止：上限只决定「这一次能记多少分」（结算时取
// min(实际, 上限)），而用户有权利看到自己到底读了多久。读到第 6 分钟就冻在
// 5:00 会让人以为计时坏了，也让「计分封顶」这件事变得不可见。
function startPageViewTimer(slug: string) {
  drawerActiveSeconds.value = 0
  drawerOpenSlug = slug
  stopPageViewTimer()
  drawerTimer = window.setInterval(() => {
    if (document.visibilityState === 'visible') {
      drawerActiveSeconds.value++
    }
  }, 1000)
}

function stopPageViewTimer() {
  if (drawerTimer !== null) {
    clearInterval(drawerTimer)
    drawerTimer = null
  }
}

// formatViewSeconds 把本次阅读秒数格式化为 m:ss，展示在抽屉 meta 区。
function formatViewSeconds(total: number): string {
  const m = Math.floor(total / 60)
  const s = total % 60
  return `${m}:${String(s).padStart(2, '0')}`
}

// 上报一次有效浏览：阅读框（图谱抽屉 / 普通阅读器）关闭或换页时结算，
// 满足最短时长才写入埋点。同步读取计时状态后再 await 网络请求，因此
// 「先 flush 旧页、再 startPageViewTimer 新页」的调用顺序是安全的。
// 返回 Promise：切回图谱前可 await 它，确保先写完证据再拉图，避免竞态。
async function flushPageView(): Promise<void> {
  if (!drawerOpenSlug) return
  const slug = drawerOpenSlug
  const seconds = Math.min(drawerActiveSeconds.value, PAGE_VIEW_MAX_SECONDS)
  drawerOpenSlug = ''
  drawerActiveSeconds.value = 0
  stopPageViewTimer()
  if (seconds < PAGE_VIEW_MIN_SECONDS) return
  try {
    const res = await recordPageView({
      knowledge_base_id: props.knowledgeBaseId,
      slug,
      duration: seconds,
    })
    const body = (res as any)?.data ?? res
    applyFreshMastery(slug, body?.mastery, body?.recently_active)
    // 被读页面的一跳邻居也在这次上报里拿到了预热（后端已写入），但响应只回传
    // 本页状态，邻居的水位仍停在旧值——不补这一次刷新，用户读完关掉抽屉看到的
    // 就是「邻居毫无变化」。故意不 await：结算不该被这次刷新拖慢。
    void refreshGraphMastery()
  } catch (e) {
    console.error('Failed to record page view:', e)
  }
}

// applyFreshMastery 把后端回传的最新水位写回节点，并就地刷新水体几何。
// 结构无法就地切换时（无水→有水、满格↔非满格）退化为保留布局的局部重绘。
// 图谱不可见（正在 browser 视图阅读）时不重绘：节点数据已更新，切回图谱
// 时 loadGraph 会拉到同一份最新状态，避免在隐藏画布上做无谓的全量重排。
function applyFreshMastery(slug: string, mastery?: number, recentlyActive?: boolean) {
  if (mastery === undefined) return
  const node = graphNodes.find((n) => n.slug === slug)
  const changed = !!node && (node.mastery !== mastery || node.recentlyActive !== !!recentlyActive)
  patchMasteryData(slug, mastery, !!recentlyActive)
  if (!changed) return
  if (props.view !== 'graph') return
  redrawMasteryNodes([slug])
}

// patchMasteryData 只写水位数据，不碰画布。
// 同步回源数据：档位筛选读的是 graphData.nodes，只更新渲染层 graphNodes
// 会让「刚涨了水位的节点」在按档位筛选时仍被当成 0 档而消失。
function patchMasteryData(slug: string, mastery: number, recentlyActive: boolean) {
  const src = graphData.value?.nodes?.find((n) => n.slug === slug)
  if (src) {
    src.mastery = mastery
    src.recently_active = recentlyActive
  }
  const node = graphNodes.find((n) => n.slug === slug)
  if (node) {
    node.mastery = mastery
    node.recentlyActive = recentlyActive
    node.lastActive = Date.now()
  }
}

// redrawMasteryNodes 批量刷新水体：能就地改渐变与几何的逐个刷；一旦出现
// 「无水↔有水」「满格↔非满格」这类结构变化，就用 preserveLayout 整体重绘一次
// ——布局不重排，画面不跳。
function redrawMasteryNodes(slugs: string[]) {
  let needsFullRedraw = false
  for (const slug of slugs) {
    const node = graphNodes.find((n) => n.slug === slug)
    if (!node) continue
    if (!refreshNodeWater(node)) {
      needsFullRedraw = true
      break
    }
  }
  if (needsFullRedraw) renderGraph({ preserveLayout: true })
  grantWaterAnimation()
}

// refreshGraphMastery 重拉当前视图，把已有节点的水位与最近活跃同步过来。
//
// 为什么需要：读一个页面会给它的一跳邻居记「预热」（设计文档 §16.2），但
// recordPageView 的响应只回传被读页面自己的状态。少了这一次刷新，用户读完
// 关掉抽屉看到的就是「邻居毫无变化」——而此刻邻居其实已经从 0% 涨到 10%。
//
// 只改水位、不替换节点集合：视图结构（模式、中心、bloom 出来的节点）由用户的
// 操作决定，水位更新不该动它。ego 视图按当前中心与默认深度重拉，因此够不到的
// 只是更远的 bloom 节点——它们的旧值留在原地，下次整图加载会纠正。
let masteryRefreshInFlight = false

async function refreshGraphMastery(): Promise<void> {
  // 连续换页会连着触发结算，同一时刻只允许一次重拉。
  if (masteryRefreshInFlight) return
  if (!masteryEnabled.value || !graphReady.value || graphLoading.value) return
  if (props.view !== 'graph') return
  masteryRefreshInFlight = true
  try {
    let fresh: any
    if (graphMode.value === 'ego' && graphCenter.value) {
      const res = await getWikiGraph(props.knowledgeBaseId, {
        mode: 'ego',
        center: graphCenter.value,
        depth: GRAPH_EGO_DEFAULT_DEPTH,
        limit: GRAPH_EGO_LIMIT,
        types: graphFilterTypesToArray(),
        mastery: true,
      })
      fresh = (res as any)?.data ?? res
    } else {
      const res = await getWikiGraph(props.knowledgeBaseId, {
        mode: 'overview',
        limit: GRAPH_OVERVIEW_LIMIT,
        types: graphFilterTypesToArray(),
        mastery: true,
      })
      fresh = (res as any)?.data ?? res
    }
    const changed: string[] = []
    for (const n of (fresh?.nodes ?? []) as Array<{ slug: string; mastery?: number; recently_active?: boolean }>) {
      const node = graphNodes.find((x) => x.slug === n.slug)
      if (!node) continue
      if (node.mastery === (n.mastery ?? 0) && node.recentlyActive === !!n.recently_active) continue
      patchMasteryData(n.slug, n.mastery ?? 0, !!n.recently_active)
      changed.push(n.slug)
    }
    if (changed.length === 0) return
    redrawMasteryNodes(changed)
  } catch (e) {
    console.error('Failed to refresh graph mastery:', e)
  } finally {
    masteryRefreshInFlight = false
  }
}

// refreshNodeWater 就地刷新一个节点的水体（渐变 + 水位几何）。返回 false 表示
// 需要结构级重绘（该球原本无水，或满格与非满格之间切换）。
function refreshNodeWater(node: GNode): boolean {
  const w = waterEls.get(node.slug)
  if (!w) return false
  const geo = waterGeometry(w.radius, node.mastery)
  const tone = waterTone(node.mastery)
  if (geo.full !== !!w.fullCircle) return false
  w.level = node.mastery
  const grad = `url(#${tone.gradId})`
  if (w.fullCircle) {
    w.fullCircle.setAttribute('fill', grad)
    return true
  }
  if (w.body) w.body.setAttribute('fill', grad)
  updateWaterGeometry(node.slug, w.radius)
  return true
}

// drawer 关闭时结算浏览时长并上报。
watch(graphDrawerVisible, (visible) => {
  if (!visible) flushPageView()
})

function handleGraphDrawerClick(e: MouseEvent) {
  const target = e.target as HTMLElement
  if (target.classList.contains('wiki-content-link')) {
    e.preventDefault()
    const slug = target.getAttribute('data-slug')
    if (slug) handleGraphSearchSelect(slug)
  } else if (target.tagName.toLowerCase() === 'img') {
    e.preventDefault()
    imagePreviewUrl.value = target.getAttribute('src') || ''
    if (imagePreviewUrl.value) {
      imagePreviewVisible.value = true
    }
  }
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

function getTypeTheme(type: string): string {
  const map: Record<string, string> = {
    summary: 'primary', entity: 'success', concept: 'warning',
    synthesis: 'primary', comparison: 'danger', index: 'default',
  }
  return map[type] || 'default'
}

function getTypeLabel(type: string): string {
  const map: Record<string, string> = {
    knowledge: t('knowledgeEditor.wikiBrowser.filterKnowledge'),
    summary: t('knowledgeEditor.wikiBrowser.filterSummary'),
    entity: t('knowledgeEditor.wikiBrowser.filterEntity'),
    concept: t('knowledgeEditor.wikiBrowser.filterConcept'),
    synthesis: t('knowledgeEditor.wikiBrowser.filterSynthesis'),
    comparison: t('knowledgeEditor.wikiBrowser.filterComparison'),
    index: 'Index',
  }
  return map[type] || type
}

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

async function refreshReaderBody() {
  await nextTick()
  if (readerBodyRef.value) {
    await hydrateProtectedFileImages(readerBodyRef.value, kbFileAccess.value)
    await renderWikiMermaid(readerBodyRef.value)
  }
}

watch(renderedContent, refreshReaderBody)

// Index body may contain image markdown from an LLM-generated intro;
// hydrate the same way as regular page content so protected URLs
// resolve. Also re-applied after every loadMore append.
watch(renderedIndexMarkdown, async () => {
  await nextTick()
  if (indexBodyRef.value) {
    await hydrateProtectedFileImages(indexBodyRef.value, kbFileAccess.value)
    await renderWikiMermaid(indexBodyRef.value)
  }
})

function handleContentClick(e: MouseEvent) {
  const target = e.target as HTMLElement
  if (target.classList.contains('wiki-content-link')) {
    e.preventDefault()
    const slug = target.getAttribute('data-slug')
    if (slug) navigateToSlug(slug)
  } else if (target.tagName.toLowerCase() === 'img') {
    e.preventDefault()
    imagePreviewUrl.value = target.getAttribute('src') || ''
    if (imagePreviewUrl.value) {
      imagePreviewVisible.value = true
    }
  }
}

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
  // 离开页面阅读进入 Index 概览 → 结算本次有效浏览。
  flushPageView()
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
// through handleContentClick just like every other page body. Entries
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
        loadGraph()
      }
    }
  } catch (e) { /* ignore */ }
}

// --- Manual page editing / version management ---------------------------

const editingPage = ref(false)

// The reader body is `v-if="!editingPage"`, so saving or cancelling an edit
// mounts a fresh element whose protected images and diagrams are pending again;
// renderedContent may not change (cancel), so refresh the body when editing ends.
watch(editingPage, (editing) => {
  if (!editing) refreshReaderBody()
})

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

// graphFilterTypesToArray returns the active allow-list as an array, or
// `undefined` when every known type is selected (in which case we want
// the backend to rank over the full page population, not a subset).
// Callers must check for "no types selected at all" separately and avoid
// the fetch — passing an empty string list to the backend is ambiguous
// there (empty == no filter == return everything, the opposite of what
// the user meant).
function graphFilterTypesToArray(): string[] | undefined {
  const all = ['summary', 'entity', 'concept', 'synthesis', 'comparison', 'index']
  if (all.every(t => graphFilterTypes.value.has(t))) {
    return undefined
  }
  return Array.from(graphFilterTypes.value)
}

function graphFilterSelectsNothing(): boolean {
  return graphFilterTypes.value.size === 0
}

async function loadGraph() {
  graphLoading.value = true
  graphReady.value = false
  graphMode.value = 'overview'
  graphCenter.value = ''
  if (graphFilterSelectsNothing()) {
    // User has deselected every type — render an empty canvas without
    // hitting the backend.
    graphData.value = { nodes: [], edges: [], meta: { mode: 'overview', total: 0, returned: 0, truncated: false } }
    await nextTick()
    renderGraph()
    graphLoading.value = false
    return
  }
  try {
    const res = await getWikiGraph(props.knowledgeBaseId, {
      mode: 'overview',
      limit: GRAPH_OVERVIEW_LIMIT,
      types: graphFilterTypesToArray(),
      mastery: masteryEnabled.value,
    })
    graphData.value = (res as any).data || res as any
    // Seed the search dropdown's empty-state with this overview snapshot
    // so opening the select without typing shows the top-500 by link_count
    // — matching what the old client-filter dropdown used to surface.
    // We re-seed on every overview load so filter toggles / KB changes
    // propagate; ego loads intentionally skip seeding so drilling into a
    // neighborhood doesn't shrink the default dropdown to a 20-node subgraph.
    setGraphSearchDefaultFromNodes(graphData.value?.nodes)
    // Returning to overview clears accumulated bloom state; the next ego
    // dive should start fresh rather than inherit an orphan generation map.
    resetBloomGenerations(graphData.value?.nodes)
    await nextTick()
    renderGraph()
    if (route.query.slug && typeof route.query.slug === 'string') {
      graphSelectedSlug.value = null // reset first to ensure watch triggers
      setTimeout(() => {
        handleGraphSearchSelect(route.query.slug as string)
      }, 300)
    }
  } catch (e) {
    console.error('Failed to load graph:', e)
  } finally {
    graphLoading.value = false
  }
}

// loadEgoGraph fetches the neighborhood around a center slug and re-renders
// the canvas. Invoked when the user clicks "expand neighbors" in the drawer
// so they can drill into a page on a 4万+ wiki without ever having to
// download the full graph. Returning to the global top-N view is handled by
// loadGraph() again.
async function loadEgoGraph(slug: string, depth = GRAPH_EGO_DEFAULT_DEPTH) {
  if (!slug) return
  showUnlinkedNodes.value = true
  graphLoading.value = true
  graphReady.value = false
  if (graphFilterSelectsNothing()) {
    graphData.value = { nodes: [], edges: [], meta: { mode: 'ego', total: 0, returned: 0, truncated: false, center: slug, depth } }
    graphMode.value = 'ego'
    graphCenter.value = slug
    resetBloomGenerations(graphData.value.nodes)
    await nextTick()
    renderGraph()
    graphLoading.value = false
    return
  }
  try {
    const res = await getWikiGraph(props.knowledgeBaseId, {
      mode: 'ego',
      center: slug,
      depth,
      limit: GRAPH_EGO_LIMIT,
      types: graphFilterTypesToArray(),
      mastery: masteryEnabled.value,
    })
    graphData.value = (res as any).data || res as any
    graphMode.value = 'ego'
    graphCenter.value = slug
    // Entering (or re-entering) a fresh ego view resets the bloom
    // generation counter — we're no longer accumulating on top of the
    // previous canvas, so every node belongs to generation 0.
    resetBloomGenerations(graphData.value?.nodes)
    // Select before rendering so the new center also receives its highlight.
    graphSelectedSlug.value = slug
    graphHighlightSlug.value = null
    await nextTick()
    renderGraph()
  } catch (e) {
    console.error(`Failed to load ego graph for ${slug}:`, e)
    // Keep showing the previous graph; the caller still opens the page.
    await nextTick()
    renderGraph()
  } finally {
    graphLoading.value = false
  }
}

// ─── Bloom: additive neighbor expansion ──────────────────────────────────
//
// While loadEgoGraph replaces the canvas with a fresh ego view, bloom lets
// the user add a second (or Nth) ego around a neighbor WITHOUT losing the
// nodes already on screen. This matches how humans explore a knowledge
// graph interactively — "show me what's around A", "now also show me
// what's around B, but keep A visible for context".
//
// Three pieces of state cooperate:
//   - bloomGenerations: slug -> generation number. Generation 0 is the
//     initial ego view; each bloom increments a counter and tags the
//     newly arrived nodes with that generation. LRU eviction walks by
//     generation, oldest first.
//   - BLOOM_MAX_NODES: hard cap on rendered nodes. Past this point each
//     bloom triggers LRU eviction to keep the force simulation responsive.
//   - We reuse the existing graphData.value as the accumulator — new ego
//     responses are merged into it in place, then handed back to renderGraph
//     in preserveLayout mode.
const BLOOM_MAX_NODES = 1500
const bloomGenerations = new Map<string, number>()
let bloomCurrentGeneration = 0

function resetBloomGenerations(nodes: { slug: string }[] | undefined) {
  bloomGenerations.clear()
  bloomCurrentGeneration = 0
  if (!nodes) return
  for (const n of nodes) {
    bloomGenerations.set(n.slug, 0)
  }
}

async function loadBloomNeighbors(anchorSlug: string, depth = GRAPH_EGO_DEFAULT_DEPTH) {
  if (!anchorSlug) return
  if (!graphData.value) return
  if (graphMode.value !== 'ego') {
    // Bloom only makes sense on top of an ego view. If we're still on the
    // overview, reuse loadEgoGraph to pivot cleanly — that's a less
    // surprising outcome than no-oping.
    await loadEgoGraph(anchorSlug, depth)
    return
  }
  graphLoading.value = true
  try {
    const res = await getWikiGraph(props.knowledgeBaseId, {
      mode: 'ego',
      center: anchorSlug,
      depth,
      limit: GRAPH_EGO_LIMIT,
      types: graphFilterTypesToArray(),
      mastery: masteryEnabled.value,
    })
    const incoming = (res as any).data || res as any
    if (!incoming || !Array.isArray(incoming.nodes)) return

    bloomCurrentGeneration += 1
    const merged = mergeGraphData(graphData.value, incoming, bloomCurrentGeneration)
    // Evict the oldest bloom generations if we've blown through the cap.
    // We never evict the ego center (the original anchor of the session),
    // the most recent bloom anchor, or the currently selected node — the
    // user's mental anchors must stay on screen.
    const protect = new Set<string>([
      graphCenter.value,
      anchorSlug,
      graphSelectedSlug.value || '',
    ].filter(Boolean))
    evictBloomOverflow(merged, protect)

    graphData.value = merged
    await nextTick()
    renderGraph({ preserveLayout: true })
  } catch (e) {
    console.error(`Failed to bloom neighbors for ${anchorSlug}:`, e)
  } finally {
    graphLoading.value = false
  }
}

// mergeGraphData folds `incoming` into `base` in-place-style (returns a
// new object for Vue reactivity but shares page node shape). Dedupes
// nodes by slug and edges by (source, target). New node slugs are tagged
// with `gen` so LRU knows which generation they belong to.
function mergeGraphData(
  base: WikiGraphData,
  incoming: WikiGraphData,
  gen: number,
): WikiGraphData {
  const nodeBySlug = new Map<string, WikiGraphData['nodes'][number]>()
  for (const n of base.nodes) nodeBySlug.set(n.slug, n)
  for (const n of incoming.nodes) {
    const existing = nodeBySlug.get(n.slug)
    if (!existing) {
      nodeBySlug.set(n.slug, n)
      bloomGenerations.set(n.slug, gen)
    } else {
      if (n.familiar) existing.familiar = true
      if (n.mastery !== undefined) existing.mastery = n.mastery
      if (n.boundary) existing.boundary = true
    }
  }
  const edgeKey = (e: { source: string; target: string }) => `${e.source}→${e.target}`
  const edgeSeen = new Set<string>()
  const edges: WikiGraphData['edges'] = []
  for (const e of base.edges) {
    const k = edgeKey(e)
    if (!edgeSeen.has(k)) { edgeSeen.add(k); edges.push(e) }
  }
  for (const e of incoming.edges) {
    const k = edgeKey(e)
    if (!edgeSeen.has(k)) { edgeSeen.add(k); edges.push(e) }
  }
  const nodes = Array.from(nodeBySlug.values())
  const familiarCount = nodes.filter((n) => n.familiar).length
  return {
    nodes,
    edges,
    meta: {
      // Meta from the latest ego response describes the most recent
      // bloom, but we keep the overview denominator so the truncation
      // hint still reflects the KB-wide total.
      ...incoming.meta,
      returned: nodes.length,
      familiar_count: familiarCount || undefined,
    },
  }
}

// evictBloomOverflow walks generations oldest-first and drops nodes
// (plus their incident edges) until the total fits under BLOOM_MAX_NODES.
// `protect` holds slugs that must never be evicted (current center, most
// recent bloom anchor, current selection). Generation-0 nodes are
// protected too — those are the original ego view the user started with.
function evictBloomOverflow(data: WikiGraphData, protect: Set<string>) {
  if (data.nodes.length <= BLOOM_MAX_NODES) return

  // Group slugs by generation descending-safe: we only evict gen >= 1.
  const byGen = new Map<number, string[]>()
  for (const n of data.nodes) {
    const g = bloomGenerations.get(n.slug) ?? 0
    if (g === 0) continue
    if (protect.has(n.slug)) continue
    if (!byGen.has(g)) byGen.set(g, [])
    byGen.get(g)!.push(n.slug)
  }
  const gens = Array.from(byGen.keys()).sort((a, b) => a - b)

  const toRemove = new Set<string>()
  let remaining = data.nodes.length
  for (const g of gens) {
    if (remaining <= BLOOM_MAX_NODES) break
    for (const slug of byGen.get(g)!) {
      if (remaining <= BLOOM_MAX_NODES) break
      toRemove.add(slug)
      remaining -= 1
    }
  }
  if (toRemove.size === 0) return

  data.nodes = data.nodes.filter(n => !toRemove.has(n.slug))
  data.edges = data.edges.filter(e => !toRemove.has(e.source) && !toRemove.has(e.target))
  for (const slug of toRemove) bloomGenerations.delete(slug)
}

// GROW_FRONTIER_CONCURRENCY is the number of parallel ego fetches we
// allow when the user asks us to expand the whole frontier at once. A
// 4万-page wiki can have ~100 frontier nodes; firing all 100 requests in
// parallel would hammer the backend and most responses would compete for
// the same DB connection pool anyway. 6 is chosen empirically: it keeps
// latency for the "whole frontier" op under ~2s for typical frontiers
// without spiking DB CPU.
const GROW_FRONTIER_CONCURRENCY = 6

// GRAPH_SYSTEM_PAGE_TYPES are wiki page types that act as index-of-the-
// whole-KB rather than content nodes. They link out to every document
// page by design, so treating them as part of the frontier would cause
// one "Grow frontier" click to dump the entire wiki onto the canvas —
// exactly the opposite of what the user asked for ("show me more of the
// interesting neighborhood"). We keep them visible and individually
// expandable (double-click / shift-click / ⊕ all still work), but they
// don't participate in batch expansion.
const GRAPH_SYSTEM_PAGE_TYPES = new Set(['index'])

function isFrontierCandidate(
  node: { slug: string; page_type: string; link_count: number },
  centerSlug: string,
  visibleDegree: number,
): boolean {
  if (node.slug === centerSlug) return false
  if (GRAPH_SYSTEM_PAGE_TYPES.has(node.page_type)) return false
  return (node.link_count || 0) > visibleDegree
}

// growFrontier is the "one-click expand everything" operator. It finds
// every visible node that currently has an expansion ring (visible < link_count,
// not the ego center, not an Index/Log super-node), fires parallel ego
// fetches for them, merges all responses together and repaints the canvas
// preserving layout. This is the batch cousin of loadBloomNeighbors —
// one click grows the canvas along every branch instead of 100 individual
// click-by-click iterations.
async function growFrontier() {
  if (!graphData.value) return
  if (graphMode.value !== 'ego') {
    // Frontier expansion only makes sense on top of an ego layout.
    // Overview has its own pivot mechanism (expand a single node).
    return
  }
  if (graphFilterSelectsNothing()) return

  // Collect frontier nodes: visible degree < link_count AND not the ego
  // center AND not a system super-node. We compute visible degree inline
  // from edges so we don't depend on the stale adjacency snapshot from
  // the last render.
  const visibleDegree = new Map<string, number>()
  for (const e of graphData.value.edges) {
    visibleDegree.set(e.source, (visibleDegree.get(e.source) ?? 0) + 1)
    visibleDegree.set(e.target, (visibleDegree.get(e.target) ?? 0) + 1)
  }
  const frontier: string[] = []
  for (const n of graphData.value.nodes) {
    if (isFrontierCandidate(n, graphCenter.value, visibleDegree.get(n.slug) ?? 0)) {
      frontier.push(n.slug)
    }
  }
  if (frontier.length === 0) return

  graphLoading.value = true
  try {
    // Concurrency-limited fan-out. We collect responses in order of
    // completion (doesn't matter — merge is commutative on the edge /
    // node sets) and ignore individual failures so one slow/broken node
    // doesn't sink the whole batch.
    const responses: WikiGraphData[] = []
    let cursor = 0
    async function worker() {
      while (cursor < frontier.length) {
        const idx = cursor++
        const slug = frontier[idx]
        try {
          const res = await getWikiGraph(props.knowledgeBaseId, {
            mode: 'ego',
            center: slug,
            depth: GRAPH_EGO_DEFAULT_DEPTH,
            limit: GRAPH_EGO_LIMIT,
            types: graphFilterTypesToArray(),
            mastery: masteryEnabled.value,
          })
          const data = (res as any).data || res as any
          if (data?.nodes) responses.push(data)
        } catch (e) {
          console.error(`growFrontier: ego fetch failed for ${slug}:`, e)
        }
      }
    }
    const workers: Promise<void>[] = []
    const workerCount = Math.min(GROW_FRONTIER_CONCURRENCY, frontier.length)
    for (let i = 0; i < workerCount; i++) workers.push(worker())
    await Promise.all(workers)

    if (responses.length === 0) return

    // All new arrivals belong to a single bloom generation — the user
    // performed one logical action, so LRU should evict them together.
    bloomCurrentGeneration += 1
    const gen = bloomCurrentGeneration
    let merged = graphData.value
    for (const incoming of responses) {
      merged = mergeGraphData(merged, incoming, gen)
    }
    const protect = new Set<string>([
      graphCenter.value,
      graphSelectedSlug.value || '',
    ].filter(Boolean))
    evictBloomOverflow(merged, protect)

    graphData.value = merged
    await nextTick()
    // Place each new node near an existing neighbor, retaining the old layout.
    renderGraph({ preserveLayout: true })
  } finally {
    graphLoading.value = false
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
    const samePage = selectedPage.value?.slug === page.slug
    const res = await getWikiPage(props.knowledgeBaseId, page.slug)
    selectedPage.value = (res as any).data || res as any
    await loadPageIssues(page.slug)
    // 阅读埋点：换页才结算并重新计时；重复点当前页不打断已累计的时长。
    if (!samePage) {
      flushPageView()
      startPageViewTimer(page.slug)
    }
  } catch (e) {
    console.error('Failed to load wiki page:', e)
  }
}

async function navigateToSlug(slug: string) {
  try {
    const samePage = selectedPage.value?.slug === slug
    if (selectedPage.value && !samePage) {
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
    // 阅读埋点：站内链接跳转同样结算上一页、开始本页计时。
    if (!samePage) {
      flushPageView()
      startPageViewTimer(slug)
    }
  } catch (e) {
    console.error(`Failed to navigate to ${slug}:`, e)
  }
}

function goBack() {
  const prev = navHistory.value.pop()
  if (prev) {
    // 阅读埋点：结算当前页，回到上一页后重新计时。
    flushPageView()
    startPageViewTimer(prev.slug)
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

function toggleArrows() {
  showArrows.value = !showArrows.value
  for (const e of graphEdgeElsRef) {
    const highlighted = graphHighlightState?.edges.get(e.line)?.startsWith('hl:') ?? false
    if (showArrows.value) {
      setEdgeMarkers(e, highlighted ? '-hl' : '')
    } else {
      e.line.removeAttribute('marker-end')
      e.line.removeAttribute('marker-start')
    }
  }
  refreshGraphLabels()
}

// 切换知识引导视图：重新拉取图数据（带 mastery 参数），节点按掌握状态着色。
function toggleMastery() {
  masteryEnabled.value = !masteryEnabled.value
  // 记住用户的选择，下次进 Wiki 不用再关一次。
  localStorage.setItem(MASTERY_ENABLED_KEY, String(masteryEnabled.value))
  // 切换视图时重置状态档筛选，避免带着旧筛选进入/退出引导视图。
  masteryTierFilter.value = 'all'
  loadGraph()
}

// 切换状态档筛选：前端按掌握水位过滤，无需重新请求后端。
function setMasteryTier(tier: 'all' | 'touch' | 'familiar' | 'mastered') {
  masteryTierFilter.value = tier
  if (graphReady.value) nextTick(() => renderGraph({ preserveLayout: true }))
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

// ─── Graph Rendering (interactive SVG force-directed graph) ───
// Features: drag nodes, pan canvas, zoom, hover highlight, click to open drawer, legend

interface GNode {
  x: number; y: number; vx: number; vy: number
  slug: string; title: string; type: string
  linkCount: number; pinned: boolean
  familiar: boolean
  labelWidth: number
  mastery: number
  boundary: boolean
  boundaryScore: number
  recentlyActive: boolean
  lastActive?: number
}
interface GraphNodeElement {
  g: SVGGElement
  circle: SVGCircleElement
  text: SVGTextElement
  activeRing: SVGCircleElement
  node: GNode
}

// Persistent graph state so it survives re-renders
let graphNodes: GNode[] = []
let graphLayoutBounds: GraphBounds | null = null
let graphClusterEls: { group: SVGGElement; cluster: GraphCluster; anchorSlug: string; labelWidth: number; priority: number }[] = []
let graphContourEls: { path: SVGPathElement; cluster: GraphCluster; scale?: number; positions?: number[] }[] = []
let graphSectionEls: { text: SVGTextElement; top: number }[] = []
let graphImportantSlugs = new Set<string>()
let graphFocusedSlugs = new Set<string>()
let graphHoverSuppressedUntil = 0
let graphSvg: SVGSVGElement | null = null
let graphAnimFrame = 0
let refreshGraphLabels = () => {}
let graphEdgeMarkersVisible = true
type GraphHighlightState = 'primary' | 'neighbor' | 'dimmed'
type GraphHighlightSnapshot = {
  nodes: Map<string, GraphHighlightState>
  rings: Map<string, 'shown' | 'hidden'>
  edges: Map<SVGLineElement, string>
}
let graphHighlightState: GraphHighlightSnapshot | null = null
let graphGroupMembersDirty = false
let disposeGraphPanZoom = () => {}
// Shared timer for debouncing node mouseleave -> mouseenter transitions.
// Prevents flickering when the pointer quickly moves between adjacent nodes.
let graphHoverLeaveTimer: ReturnType<typeof setTimeout> | null = null

// Used for graph search centering interaction
let graphPanZoomRef: {
  setScale: (s: number) => void,
  setTranslate: (x: number, y: number) => void,
  apply: () => void,
  flyTo: (x: number, y: number, s?: number, duration?: number) => void,
  getScale: () => number,
  getTranslate: () => { x: number; y: number }
} | null = null

const graphHighlightSlug = ref<string | null>(null)
const graphSelectedSlug = ref<string | null>(null)

// Color map for node types
const nodeColorMap: Record<string, string> = {
  summary: '#0052d9', entity: '#2ba471', concept: '#e37318',
  synthesis: '#0594fa', comparison: '#d54941', index: '#8c8c8c',
}
const graphEdgeColor = '#aeb5c0'
const graphEdgeWidth = '0.8'
const graphEdgeOpacity = '0.42'

// Incremental expansion preserves existing positions and the viewport.

// ─── 知识水位球：色板与几何 ───
// 高度表达十档水位，颜色表达状态区间，波纹表达近期活跃。
// 空球 = 无证据；白水 = 接触；蓝水 = 熟悉；金水 = 高证据活跃 / 饱和。

const WATER_EMPTY = '#D9DEE7'
const WATER_GLASS_STROKE = '#F2F5F8'

const WATER_GRAD_WHITE = 'water-grad-white'
const WATER_GRAD_BLUE = 'water-grad-blue'
const WATER_GRAD_GOLD = 'water-grad-gold'

interface WaterTone { gradId: string; top: string; bottom: string; wave: string }

// waterTone 根据水位档位返回水体渐变色板。wave 是水面线的颜色，比顶部略深，
// 让水面在浅色水上依然可见（尤其白水档）。
function waterTone(level: number): WaterTone {
  if (level >= 70) return { gradId: WATER_GRAD_GOLD, top: '#F5D978', bottom: '#C98B18', wave: '#E5C15A' }
  if (level >= 40) return { gradId: WATER_GRAD_BLUE, top: '#8DCAE0', bottom: '#3C93B6', wave: '#A9E0EC' }
  return { gradId: WATER_GRAD_WHITE, top: '#FFFFFF', bottom: '#DCE8F2', wave: '#B8CFDD' }
}

interface WaterGeometry {
  pct: number
  full: boolean
  waterTop: number   // 水面线 y（圆心为原点，向下为正）
  amp: number        // 波浪幅度（px），水位越接近球壁越小
}

// waterGeometry 由半径 + 水位算出水面高度与波幅。
function waterGeometry(r: number, mastery: number): WaterGeometry {
  const pct = Math.max(0, Math.min(1, mastery / 100))
  const waterTop = r - 2 * r * pct
  // 波幅随「水面到球壁的余量」收窄：水位极高时波峰会顶出球顶，极低时波谷
  // 会穿出球底，两侧都要留余量，否则水位球看上去像在漏水。
  const headroom = Math.max(0, Math.min(r + waterTop, r - waterTop))
  return {
    pct,
    full: pct >= 0.995,
    waterTop,
    amp: Math.max(1, Math.min(2, r * 0.06, headroom * 0.7)),
  }
}

// waterSurfacePathD 生成水面线：两端固定在水面与球体的交点上，中间用带包络
// 的正弦波起伏。包络（端点为 0）保证波形永远收回交点，不会越出球体；phase
// 让波形沿水面平移，形成真正的流动感——比旧版「超宽波浪 + clip-path 裁剪」
// 安全得多（后者一旦被合成层绕过就漏水）。
function waterSurfacePathD(r: number, waterTop: number, amp: number, phase = 0): string {
  const y = Math.max(-r, Math.min(r, waterTop))
  const dx = Math.sqrt(Math.max(0, r * r - y * y))
  if (dx <= 0.01) return `M 0,${y.toFixed(2)}`
  const segs = 24
  const span = 2 * dx
  // 疏密对齐旧版波浪：波长约 2r/3（旧版那条 4r 宽的波浪线上有 12 个凸起）。
  const k = (3 * Math.PI) / r
  const parts: string[] = []
  for (let i = 0; i <= segs; i++) {
    const x = -dx + (span * i) / segs
    const envelope = Math.sin((Math.PI * i) / segs) // 端点 0 → 中间 1
    const yy = y + amp * envelope * Math.sin(k * (x - phase))
    parts.push(`${i === 0 ? 'M' : 'L'} ${x.toFixed(2)},${yy.toFixed(2)}`)
  }
  return parts.join(' ')
}

// waterBodyPathD 生成「水体」的封闭轮廓：水面（带波浪）以下、球体以内的区域。
// 底边直接画成圆的下弧、水面两端落在圆上，所以任意水位、任意缩放下水体都恰好
// 被球体兜住，不再需要 clip-path。水面在赤道以上时下弧是大弧，需置 large-arc。
function waterBodyPathD(r: number, waterTop: number, amp: number, phase = 0): string {
  const y = Math.max(-r, Math.min(r, waterTop))
  const dx = Math.sqrt(Math.max(0, r * r - y * y))
  const largeArc = y < 0 ? 1 : 0
  return `${waterSurfacePathD(r, y, amp, phase)} A ${r.toFixed(2)},${r.toFixed(2)} 0 ${largeArc} 1 ${(-dx).toFixed(2)},${y.toFixed(2)} Z`
}

// glossArcPathD 返回顶部高光弧线（模拟玻璃容器顶光），很淡。
function glossArcPathD(r: number): string {
  const rr = Math.max(1, r - 2)
  const x = rr * 0.72
  const y = -rr * 0.55
  return `M ${-x},${y} A ${rr},${rr} 0 0 1 ${x},${y}`
}

// 每个有水节点的可同步几何引用，用于选中放大时按新半径重算。
interface WaterEls {
  body: SVGPathElement | null          // 水体轮廓，满格时为 null
  gloss: SVGPathElement                // 顶部玻璃高光
  fullCircle: SVGCircleElement | null  // 满格时使用
  level: number
  radius: number
  phase: number                        // 各球独立的波形相位，避免整屏同步起伏
}
const waterEls = new Map<string, WaterEls>()

// updateWaterGeometry 按新半径重算一个节点水体的所有几何。
function updateWaterGeometry(slug: string, r: number) {
  const w = waterEls.get(slug)
  if (!w) return
  w.radius = r
  const geo = waterGeometry(r, w.level)
  w.gloss.setAttribute('d', glossArcPathD(r))
  if (geo.full) {
    if (w.fullCircle) w.fullCircle.setAttribute('r', String(r))
    return
  }
  if (w.body) w.body.setAttribute('d', waterBodyPathD(r, geo.waterTop, geo.amp, w.phase))
}

// WATER_ANIM_MAX 是同一时刻播放水波的最大节点数，防止几百个球同时逐帧重算
// 路径拖垮渲染。超出时按「选中优先 → 邻居优先 → 最近活跃 → 水位高」录取，
// 其余保持静态水面。
const WATER_ANIM_MAX = 24

// 水波横移「一个球径」所需的秒数，越大越慢。旧版 CSS 动画是 5.5s；
// 4s 左右体感比较合适——既看得出在流动，又不显得着急。
const WATER_FLOW_SECONDS = 4

function grantWaterAnimation() {
  if (!graphSvg) return
  const candidates: { slug: string; node: GNode }[] = []
  for (const n of graphNodes) {
    // 满格（100）是实心金球、无水（0）是空球，都没有水面可晃；只有最近有过
    // 交互的节点才流动——「活水」表达近期活跃，久未触碰的球保持静止。
    if (n.mastery <= 0 || n.mastery >= 100) continue
    if (!n.recentlyActive) continue
    candidates.push({ slug: n.slug, node: n })
  }
  const selected = graphSelectedSlug.value
  const selectedNeighbors = selected ? (graphAdjacencyRef.get(selected) || new Set<string>()) : new Set<string>()
  candidates.sort((a, b) => {
    const aSel = a.slug === selected ? 1 : 0
    const bSel = b.slug === selected ? 1 : 0
    if (aSel !== bSel) return bSel - aSel
    const aNbr = selectedNeighbors.has(a.slug) ? 1 : 0
    const bNbr = selectedNeighbors.has(b.slug) ? 1 : 0
    if (aNbr !== bNbr) return bNbr - aNbr
    const aT = a.node.lastActive ?? 0
    const bT = b.node.lastActive ?? 0
    if (aT !== bT) return bT - aT
    if (a.node.mastery !== b.node.mastery) return b.node.mastery - a.node.mastery
    return a.slug.localeCompare(b.slug)
  })
  const granted = new Set(candidates.slice(0, WATER_ANIM_MAX).map((c) => c.slug))
  for (const [slug, w] of waterEls) {
    const on = granted.has(slug)
    if (w.body) w.body.classList.toggle('water-live', on)
  }
  ensureWaterFlow()
}

// ── 水面流动：按帧推进波形相位 ──
// 只重写 path 的 d（波形在弦内平移），既不移动元素也不依赖裁剪，所以水位
// 永远被球体兜住。只有拿到 water-live 的节点参与，无节点参与时自动停下。
let waterRafId = 0
let lastWaterTs = 0

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined'
    && typeof window.matchMedia === 'function'
    && window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

function tickWaterFlow(ts: number) {
  waterRafId = 0
  if (!graphSvg) {
    lastWaterTs = 0
    return
  }
  // 用时间差推进相位（而非固定步长），不同刷新率下流速一致。
  const dt = lastWaterTs ? Math.min(64, ts - lastWaterTs) : 16
  lastWaterTs = ts
  const dtSec = dt / 1000
  let active = false
  for (const w of waterEls.values()) {
    if (!w.body || !w.body.classList.contains('water-live')) continue
    active = true
    // 流速与球半径成比例：小球慢、大球快，整屏节奏才统一。
    w.phase = (w.phase + dtSec * ((2 * w.radius) / WATER_FLOW_SECONDS)) % 1e6
    const geo = waterGeometry(w.radius, w.level)
    w.body.setAttribute('d', waterBodyPathD(w.radius, geo.waterTop, geo.amp, w.phase))
  }
  // 没有节点需要动画就自然停下，避免空转。
  if (active) waterRafId = requestAnimationFrame(tickWaterFlow)
}

function ensureWaterFlow() {
  if (waterRafId || prefersReducedMotion()) return
  lastWaterTs = 0
  waterRafId = requestAnimationFrame(tickWaterFlow)
}

function stopWaterFlow() {
  if (waterRafId) {
    cancelAnimationFrame(waterRafId)
    waterRafId = 0
  }
  lastWaterTs = 0
}

interface RenderGraphOpts {
  preserveLayout?: boolean
}

function renderGraph(opts: RenderGraphOpts = {}) {
  const container = graphRef.value
  const data = graphData.value
  if (!container) return
  if (graphAnimFrame) { cancelAnimationFrame(graphAnimFrame); graphAnimFrame = 0 }
  if (graphHoverLeaveTimer) { clearTimeout(graphHoverLeaveTimer); graphHoverLeaveTimer = null }
  const previousViewport = opts.preserveLayout && graphPanZoomRef
    ? { scale: graphPanZoomRef.getScale(), ...graphPanZoomRef.getTranslate() } : undefined
  disposeGraphPanZoom()
  refreshGraphLabels = () => {}
  graphPanZoomRef = null
  graphSvg = null
  graphLayoutBounds = null
  graphClusterEls = []
  graphContourEls = []
  graphSectionEls = []
  graphFocusedSlugs.clear()
  graphFocusGroup.value = null
  graphFocusReturnViewport = null
  graphGroups.value = []
  graphGroupFocusers = new Map()
  graphReady.value = false
  graphGroupMembersDirty = false
  // The old SVG elements are about to be discarded; never trust their cached
  // highlight state when the rebuilt graph is first painted.
  graphHighlightState = null
  if (!data || !data.nodes?.length) {
    container.innerHTML = ''
    graphNodes = []
    graphNodeElsRef = []
    graphEdgeElsRef = []
    graphAdjacencyRef = new Map()
    if (graphMode.value === 'overview') {
      graphDetailClusters.value = []
      graphDetailPlacements.value = new Map()
    }
    return
  }
  let graph = showUnlinkedNodes.value ? data : {
    ...data, nodes: data.nodes.filter(n => !graphUnlinkedSlugs.value.has(n.slug)),
  }

  // 引导视图是否开启：开启时节点按掌握状态水位着色，否则按页面类型着色。
  const masteryEnabled = !!graph.meta?.mastery_enabled

  // 状态档筛选：引导视图下按掌握水位过滤节点，边随节点联动裁剪。
  if (masteryTierFilter.value !== 'all' && masteryEnabled) {
    const [lo, hi] = MASTERY_TIER_RANGE[masteryTierFilter.value]
    const keep = new Set<string>()
    for (const n of graph.nodes) {
      const lv = n.mastery ?? 0
      if (lv >= lo && lv < hi) keep.add(n.slug)
    }
    graph = {
      ...graph,
      nodes: graph.nodes.filter(n => keep.has(n.slug)),
      edges: graph.edges.filter(e => keep.has(e.source) && keep.has(e.target)),
    }
  }

  const width = container.clientWidth || 800
  const height = container.clientHeight || 600

  // Snapshot prior node coordinates before we rebuild graphNodes. Used
  // when preserveLayout is true to avoid the whole canvas jumping during
  // an incremental bloom.
  const priorCoords = new Map<string, { x: number; y: number; pinned: boolean }>()
  if (opts.preserveLayout) {
    for (const n of graphNodes) {
      priorCoords.set(n.slug, { x: n.x, y: n.y, pinned: n.pinned })
    }
  }

  // Create SVG
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
  svg.setAttribute('viewBox', `0 0 ${width} ${height}`)
  svg.style.width = '100%'
  svg.style.height = '100%'
  svg.style.cursor = 'grab'
  svg.style.userSelect = 'none'
  container.innerHTML = ''
  container.appendChild(svg)
  graphSvg = svg

  // Root group for pan/zoom transform
  const rootG = document.createElementNS('http://www.w3.org/2000/svg', 'g')
  rootG.setAttribute('class', graphFocusedSlugs.size ? 'graph-root is-group-focused' : 'graph-root')
  svg.appendChild(rootG)

  // Edge group (below nodes)
  const edgeG = document.createElementNS('http://www.w3.org/2000/svg', 'g')
  edgeG.setAttribute('pointer-events', 'none')
  rootG.appendChild(edgeG)

  // Node group (above edges)
  const nodeG = document.createElementNS('http://www.w3.org/2000/svg', 'g')
  rootG.appendChild(nodeG)

  // Overview detail needs the spanning tree and anchors. A non-empty prior
  // map clears both, so the overview always lays out the full fetched slice
  // and then overlays preserved coordinates onto the slugs that remain.
  const layoutPrior = graphMode.value === 'overview' ? new Map<string, { x: number; y: number }>() : priorCoords
  const layout = buildGraphLayout(graph.nodes, graph.edges, width, height, layoutPrior)
  const visibleSlugs = graphMode.value === 'overview'
    ? graphDetailSlugs(layout.clusters, layout.placements, graphDetailLevel.value)
    : new Set(graph.nodes.map(n => n.slug))
  if (graphMode.value === 'overview') {
    graphDetailClusters.value = layout.clusters
    graphDetailPlacements.value = layout.placements
  }
  const renderNodes = graph.nodes.filter(n => visibleSlugs.has(n.slug))
  // Ego and bloom keep every returned link. Overview draws only the level's edges.
  const renderEdges = graphMode.value === 'overview'
    ? graph.edges.filter(edge => visibleSlugs.has(edge.source) && visibleSlugs.has(edge.target))
    : graph.edges
  const showClusterChrome = graphMode.value === 'overview' && graphDetailLevel.value >= GRAPH_DETAIL_MAX

  rootG.style.setProperty('--graph-edge-color', graphEdgeColor)
  rootG.style.setProperty('--graph-edge-width', graphEdgeWidth)
  rootG.style.setProperty('--graph-edge-opacity', graphEdgeOpacity)

  // Build adjacency for highlight
  const adjacency = new Map<string, Set<string>>()
  for (const edge of renderEdges) {
    if (!adjacency.has(edge.source)) adjacency.set(edge.source, new Set())
    if (!adjacency.has(edge.target)) adjacency.set(edge.target, new Set())
    adjacency.get(edge.source)!.add(edge.target)
    adjacency.get(edge.target)!.add(edge.source)
  }

  const regions = showClusterChrome || graphMode.value !== 'overview' ? layout.sections : []
  if (regions.length) graphLayoutBounds = {
    left: Math.min(...regions.map(r => r.left)), top: Math.min(...regions.map(r => r.top)),
    right: Math.max(...regions.map(r => r.right)), bottom: Math.max(...regions.map(r => r.bottom)),
  }
  graphImportantSlugs = new Set([...renderNodes]
    .sort((a, b) => b.link_count - a.link_count)
    .slice(0, Math.max(1, Math.min(12, Math.ceil(renderNodes.length / 30))))
    .map(n => n.slug))
  // Outlines and landmark captions are the full-detail overview. Lower levels
  // draw only the hierarchy slice. Ego exploration shows nodes and links only.
  const overviewClusters = showClusterChrome ? layout.clusters : []
  for (const cluster of overviewClusters) {
    const path = document.createElementNS('http://www.w3.org/2000/svg', 'path')
    path.classList.add('graph-cluster-outline')
    path.setAttribute('fill', 'var(--td-bg-color-secondarycontainer)')
    path.setAttribute('data-cluster', cluster.representative)
    path.setAttribute('stroke', 'var(--td-component-border)')
    path.setAttribute('stroke-width', '1')
    path.setAttribute('vector-effect', 'non-scaling-stroke')
    path.setAttribute('pointer-events', 'visiblePainted')
    rootG.insertBefore(path, edgeG)
    graphContourEls.push({ path, cluster })
  }
  if (overviewClusters.length) {
    const clusterBySlug = new Map(overviewClusters.flatMap(c => c.slugs.map(slug => [slug, c.representative] as const)))
    let hoveredCluster: string | null = null
    const highlightCluster = (cluster: string | null) => {
      if (cluster === hoveredCluster) return
      hoveredCluster = cluster
      for (const { path, cluster: group } of graphContourEls) path.classList.toggle('is-hovered', group.representative === cluster)
    }
    // Delegation keeps the region highlighted while moving between its
    // background, nodes and labels. The background still accepts canvas pan.
    svg.addEventListener('mousemove', e => {
      const target = e.target as Element
      const slug = target.closest('[data-graph-node]')?.getAttribute('data-graph-node')
        ?? target.closest('[data-representative]')?.getAttribute('data-representative')
      highlightCluster(slug ? clusterBySlug.get(slug) ?? null
        : target.closest('[data-cluster]')?.getAttribute('data-cluster') ?? null)
    })
    svg.addEventListener('mouseleave', () => highlightCluster(null))
  }
  // Each landmark names its own page; no individual page is presented as
  // the title of the entire connected component.
  if (showClusterChrome) {
    const pageBySlug = new Map(graph.nodes.map(n => [n.slug, n]))
    for (const cluster of layout.clusters) {
      if (cluster.slugs.length < 5) continue
      const focus = () => {
        if (!graphPanZoomRef) return
        if (graphFocusGroup.value?.key === cluster.representative) { exitGraphFocus(); return }
        if (!graphFocusGroup.value) graphFocusReturnViewport = { scale: graphPanZoomRef.getScale(), ...graphPanZoomRef.getTranslate() }
        graphFocusGroup.value = { key: cluster.representative,
          name: graphLandmarkTitle(pageBySlug.get(cluster.anchors[0]!)!.title) }
        graphFocusedSlugs = new Set(cluster.slugs)
        graphGroupMembersDirty = true
        graphSelectedSlug.value = null
        graphHighlightSlug.value = null
        graphDrawerVisible.value = false
        graphHoverSuppressedUntil = performance.now() + 500
        clearHighlight(graphNodeElsRef, graphEdgeElsRef)
        const availableWidth = Math.max(160, width - Math.min(240, width * 0.25))
        const members = new Set(cluster.slugs)
        const bounds = graphPointBounds(graphNodes.filter(n => members.has(n.slug)))
        const scale = Math.min(1.75, Math.max(0.4, Math.min(
          (availableWidth - 160) / Math.max(100, bounds.right - bounds.left),
          (height - 180) / Math.max(100, bounds.bottom - bounds.top))))
        graphPanZoomRef.flyTo(availableWidth / 2 - (bounds.left + bounds.right) / 2 * scale,
          height / 2 - (bounds.top + bounds.bottom) / 2 * scale, scale)
      }
      const addCaption = (anchorSlug: string, rank: number) => {
        const label = graphLandmarkTitle(pageBySlug.get(anchorSlug)!.title)
        const caption = document.createElementNS('http://www.w3.org/2000/svg', 'g')
        caption.classList.add('graph-cluster-caption')
        caption.setAttribute('data-representative', anchorSlug)
        caption.setAttribute('role', 'button')
        caption.setAttribute('tabindex', '0')
        caption.setAttribute('aria-label', `${label} · ${t('knowledgeEditor.wikiBrowser.focusGroup')}`)
        const title = document.createElementNS('http://www.w3.org/2000/svg', 'text')
        title.textContent = label.length > 20 ? label.slice(0, 20) + '…' : label
        title.setAttribute('text-anchor', 'middle')
        title.setAttribute('font-size', '13')
        title.setAttribute('font-weight', '600')
        title.setAttribute('fill', 'var(--td-text-color-primary)')
        // Pill shown while another group is focused, so names read as targets.
        const pill = document.createElementNS('http://www.w3.org/2000/svg', 'rect')
        pill.classList.add('graph-caption-pill')
        caption.append(pill, title)
        rootG.appendChild(caption)
        const textWidth = title.getComputedTextLength() || title.textContent.length * 13
        pill.setAttribute('x', String(-textWidth / 2 - 12))
        pill.setAttribute('y', '-17')
        pill.setAttribute('width', String(textWidth + 24))
        pill.setAttribute('height', '24')
        pill.setAttribute('rx', '12')
        graphClusterEls.push({ group: caption, cluster, anchorSlug,
          labelWidth: textWidth + 24,
          priority: 100000 + cluster.slugs.length - rank })
        caption.addEventListener('click', e => { e.stopPropagation(); focus() })
        caption.addEventListener('keydown', e => {
          if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); e.stopPropagation(); focus() }
        })
      }
      cluster.anchors.forEach((slug, rank) => addCaption(slug, rank))
      graphGroupFocusers.set(cluster.representative, focus)
      graphGroups.value.push({ key: cluster.representative, count: cluster.slugs.length,
        name: graphLandmarkTitle(pageBySlug.get(cluster.anchors[0]!)!.title) })
    }
  }
  // Section captions describe why these pages have no visible neighbors.
  for (const section of regions) {
    const caption = document.createElementNS('http://www.w3.org/2000/svg', 'text')
    caption.setAttribute('x', String(section.left + 16))
    caption.setAttribute('y', String(section.top + 20))
    caption.setAttribute('font-size', '13')
    caption.setAttribute('fill', 'var(--td-text-color-secondary)')
    caption.setAttribute('pointer-events', 'none')
    caption.textContent = t(section.kind === 'unlinked'
      ? 'knowledgeEditor.wikiBrowser.unlinkedSection'
      : 'knowledgeEditor.wikiBrowser.offscreenSection', { count: section.count })
    rootG.insertBefore(caption, edgeG)
    graphSectionEls.push({ text: caption, top: section.top })
  }

  const nodeMap = new Map<string, GNode>()
  graphNodes = renderNodes.map(n => {
    const prior = priorCoords.get(n.slug)
    const placement = layout.placements.get(n.slug)!
    const node: GNode = {
      x: prior?.x ?? placement.x, y: prior?.y ?? placement.y, vx: 0, vy: 0,
      slug: n.slug, title: n.title, type: n.page_type,
      linkCount: n.link_count || 0, pinned: prior?.pinned ?? false,
      familiar: !!n.familiar,
      labelWidth: Math.min(n.title.length, 15) * 11,
      mastery: n.mastery ?? 0,
      boundary: !!n.boundary,
      boundaryScore: n.boundary_score ?? 0,
      recentlyActive: !!n.recently_active,
      lastActive: n.last_active ? Date.parse(n.last_active) : undefined,
    }
    nodeMap.set(n.slug, node)
    return node
  })
  const nodeRadius = (n: GNode) => graphNodeRadius(n.linkCount)

  // Define arrow markers in SVG <defs>
  const defs = document.createElementNS('http://www.w3.org/2000/svg', 'defs')

  // Single-direction arrow (at end)
  const markerEnd = document.createElementNS('http://www.w3.org/2000/svg', 'marker')
  markerEnd.setAttribute('id', 'arrow-end')
  markerEnd.setAttribute('viewBox', '0 0 10 6')
  markerEnd.setAttribute('refX', '10')
  markerEnd.setAttribute('refY', '3')
  markerEnd.setAttribute('markerWidth', '8')
  markerEnd.setAttribute('markerHeight', '6')
  markerEnd.setAttribute('orient', 'auto')
  const arrowPath = document.createElementNS('http://www.w3.org/2000/svg', 'path')
  arrowPath.setAttribute('d', 'M0,0 L10,3 L0,6 L2,3 Z')
  arrowPath.setAttribute('fill', graphEdgeColor)
  markerEnd.appendChild(arrowPath)
  defs.appendChild(markerEnd)

  // Bidirectional: arrow at start (reverse)
  const markerStart = document.createElementNS('http://www.w3.org/2000/svg', 'marker')
  markerStart.setAttribute('id', 'arrow-start')
  markerStart.setAttribute('viewBox', '0 0 10 6')
  markerStart.setAttribute('refX', '0')
  markerStart.setAttribute('refY', '3')
  markerStart.setAttribute('markerWidth', '8')
  markerStart.setAttribute('markerHeight', '6')
  markerStart.setAttribute('orient', 'auto')
  const arrowPathStart = document.createElementNS('http://www.w3.org/2000/svg', 'path')
  arrowPathStart.setAttribute('d', 'M10,0 L0,3 L10,6 L8,3 Z')
  arrowPathStart.setAttribute('fill', graphEdgeColor)
  markerStart.appendChild(arrowPathStart)
  defs.appendChild(markerStart)

  // Highlighted arrows
  for (const id of ['arrow-end-hl', 'arrow-start-hl']) {
    const m = document.createElementNS('http://www.w3.org/2000/svg', 'marker')
    m.setAttribute('id', id)
    m.setAttribute('viewBox', '0 0 10 6')
    m.setAttribute('refX', id.includes('end') ? '10' : '0')
    m.setAttribute('refY', '3')
    m.setAttribute('markerWidth', '8')
    m.setAttribute('markerHeight', '6')
    m.setAttribute('orient', 'auto')
    const p = document.createElementNS('http://www.w3.org/2000/svg', 'path')
    p.setAttribute('d', id.includes('end') ? 'M0,0 L10,3 L0,6 L2,3 Z' : 'M10,0 L0,3 L10,6 L8,3 Z')
    p.setAttribute('fill', '#0052d9')
    m.appendChild(p)
    defs.appendChild(m)
  }

  // Drop shadow filter for nodes
  const filter = document.createElementNS('http://www.w3.org/2000/svg', 'filter')
  filter.setAttribute('id', 'node-shadow')
  filter.setAttribute('x', '-20%')
  filter.setAttribute('y', '-20%')
  filter.setAttribute('width', '140%')
  filter.setAttribute('height', '140%')
  filter.innerHTML = `<feDropShadow dx="0" dy="2" stdDeviation="3" flood-color="#000" flood-opacity="0.15"/>`
  defs.appendChild(filter)

  // 水体纵向渐变（顶浅底深），白/蓝/金三段，供水位球的水体矩形与满格球引用。
  const waterGrads: [string, string, string][] = [
    [WATER_GRAD_WHITE, '#FFFFFF', '#DCE8F2'],
    [WATER_GRAD_BLUE, '#8DCAE0', '#3C93B6'],
    [WATER_GRAD_GOLD, '#F5D978', '#C98B18'],
  ]
  for (const [id, top, bottom] of waterGrads) {
    const lg = document.createElementNS('http://www.w3.org/2000/svg', 'linearGradient')
    lg.setAttribute('id', id)
    lg.setAttribute('x1', '0')
    lg.setAttribute('y1', '0')
    lg.setAttribute('x2', '0')
    lg.setAttribute('y2', '1')
    const s1 = document.createElementNS('http://www.w3.org/2000/svg', 'stop')
    s1.setAttribute('offset', '0%')
    s1.setAttribute('stop-color', top)
    const s2 = document.createElementNS('http://www.w3.org/2000/svg', 'stop')
    s2.setAttribute('offset', '100%')
    s2.setAttribute('stop-color', bottom)
    lg.appendChild(s1)
    lg.appendChild(s2)
    defs.appendChild(lg)
  }

  svg.appendChild(defs)

  // Detect bidirectional edges (A→B and B→A both exist)
  const edgePairSet = new Set<string>()
  for (const edge of renderEdges) {
    edgePairSet.add(`${edge.source}→${edge.target}`)
  }

  // Create SVG elements for edges (deduplicate bidirectional into single line with double arrows)
  type EdgeEl = { line: SVGLineElement; source: string; target: string; bidir: boolean }
  const edgeEls: EdgeEl[] = []
  const processedPairs = new Set<string>()

  for (const edge of renderEdges) {
    const pairKey = [edge.source, edge.target].sort().join('↔')
    if (processedPairs.has(pairKey)) continue
    processedPairs.add(pairKey)

    const bidir = edgePairSet.has(`${edge.target}→${edge.source}`)

    const line = document.createElementNS('http://www.w3.org/2000/svg', 'line')
    line.setAttribute('stroke', graphEdgeColor)
    line.setAttribute('stroke-width', graphEdgeWidth)
    line.setAttribute('stroke-opacity', graphEdgeOpacity)
    if (showArrows.value) line.setAttribute('marker-end', 'url(#arrow-end)')
    line.setAttribute('stroke-linecap', 'round')
    if (showArrows.value) line.setAttribute('marker-end', 'url(#arrow-end)')
    line.style.transition = 'stroke 0.2s, stroke-width 0.2s, stroke-opacity 0.2s'
    if (bidir && showArrows.value) {
      line.setAttribute('marker-start', 'url(#arrow-start)')
    }
    edgeG.appendChild(line)
    edgeEls.push({ line, source: edge.source, target: edge.target, bidir })
  }

  // Create SVG elements for nodes
  const nodeEls: GraphNodeElement[] = []
  stopWaterFlow()
  waterEls.clear()
  for (const n of graphNodes) {
    const g = document.createElementNS('http://www.w3.org/2000/svg', 'g')
    g.style.cursor = 'pointer'
    g.setAttribute('data-graph-node', n.slug)
    if (graphFocusedSlugs.has(n.slug)) g.classList.add('is-group-member')

    const r = nodeRadius(n)

    // Expansion hint ring — dashed outer circle that appears when the
    // node has neighbors the user hasn't loaded yet. Without this signal
    // users have no way to tell a fully-explored node from one that's
    // still hiding 80 more connections just out of view, so they either
    // click "bloom" on everything (wasteful) or on nothing (miss the
    // interesting pages). adjacency here is the undirected neighbor set
    // we've already built from graph.edges; link_count is the KB-wide
    // in+out degree reported by the backend. Diff > 0 means there's
    // more to fetch.
    //
    // Exception: the ego-mode center node already received every
    // reachable neighbor from the BFS expansion, so any remaining gap
    // against link_count is dead refs / filtered pages, NOT loadable
    // neighbors. Drawing a dashed ring there would mislead users into
    // thinking there's something to click.
    const visibleNeighbors = adjacency.get(n.slug)?.size ?? 0
    const hiddenNeighbors = Math.max(0, n.linkCount - visibleNeighbors)
    const isEgoCenter = graph.meta?.mode === 'ego' && graph.meta.center === n.slug
    // In the overview nearly every page has neighbors beyond the top-N
    // slice, so the ring would only add noise; it guides ego exploration.
    const showExpansionRing = graph.meta?.mode === 'ego' && hiddenNeighbors > 0 && !isEgoCenter
    const expansionRing = document.createElementNS('http://www.w3.org/2000/svg', 'circle')
    expansionRing.setAttribute('r', String(r + 3))
    expansionRing.setAttribute('fill', 'none')
    expansionRing.setAttribute('stroke', nodeColorMap[n.type] || '#8c8c8c')
    expansionRing.setAttribute('stroke-width', '1.5')
    expansionRing.setAttribute('stroke-dasharray', '3 3')
    expansionRing.setAttribute('pointer-events', 'none')
    expansionRing.style.opacity = showExpansionRing ? '0.55' : '0'
    expansionRing.style.transition = 'opacity 0.2s'
    expansionRing.classList.add('node-expansion-ring')
    g.appendChild(expansionRing)

    // Solid outer ring: this page was built from a document the current
    // person keeps citing. Distinct from the dashed expansion ring so
    // "I use this" and "there are more neighbors" do not look the same.
    if (n.familiar) {
      const familiarRing = document.createElementNS('http://www.w3.org/2000/svg', 'circle')
      familiarRing.setAttribute('r', String(r + 7))
      familiarRing.setAttribute('fill', 'none')
      familiarRing.setAttribute('stroke', '#0052d9')
      familiarRing.setAttribute('stroke-width', '2')
      familiarRing.setAttribute('pointer-events', 'none')
      familiarRing.style.opacity = '0.9'
      familiarRing.classList.add('node-familiar-ring')
      g.appendChild(familiarRing)
    }

    // 知识边界涟漪已移除：仅在节点详情抽屉内列出「继续探索」即可。

    // Pulse ring for selected state
    const activeRing = document.createElementNS('http://www.w3.org/2000/svg', 'circle')
    activeRing.setAttribute('r', String(r + 5))
    activeRing.setAttribute('fill', 'none')
    activeRing.setAttribute('stroke', nodeColorMap[n.type] || '#8c8c8c')
    activeRing.setAttribute('stroke-width', '2')
    activeRing.style.opacity = '0'
    activeRing.style.transition = 'opacity 0.2s'
    activeRing.classList.add('node-active-ring')
    g.appendChild(activeRing)

    const circle = document.createElementNS('http://www.w3.org/2000/svg', 'circle')
    circle.setAttribute('r', String(r))
    if (masteryEnabled) {
      // 引导视图：雾灰空球作为容器底，水位作为独立水体叠加上来。
      circle.setAttribute('fill', WATER_EMPTY)
      circle.setAttribute('stroke', WATER_GLASS_STROKE)
      circle.setAttribute('stroke-width', '1.5')
    } else {
      circle.setAttribute('fill', nodeColorMap[n.type] || '#8c8c8c')
      circle.setAttribute('stroke', '#fff')
      circle.setAttribute('stroke-width', '1.5')
    }
    circle.classList.add('node-circle')
    // circle.setAttribute('filter', 'url(#node-shadow)')
    circle.style.transition = 'r 0.2s, stroke-width 0.2s, opacity 0.2s'
    g.appendChild(circle)

    // 水体：球内水位。满格 = 静态金水整球；否则 = 一条几何自洽的水体路径
    // （波浪水面 + 圆的下弧闭合），因此不需要 clip-path、也不会溢出球体。
    if (masteryEnabled && n.mastery > 0) {
      const geo = waterGeometry(r, n.mastery)
      const tone = waterTone(n.mastery)

      let body: SVGPathElement | null = null
      let fullCircle: SVGCircleElement | null = null

      if (geo.full) {
        fullCircle = document.createElementNS('http://www.w3.org/2000/svg', 'circle')
        fullCircle.setAttribute('r', String(r))
        fullCircle.setAttribute('fill', `url(#${tone.gradId})`)
        fullCircle.classList.add('node-water-full')
        g.appendChild(fullCircle)
      } else {
        body = document.createElementNS('http://www.w3.org/2000/svg', 'path')
        body.setAttribute('d', waterBodyPathD(r, geo.waterTop, geo.amp))
        body.setAttribute('fill', `url(#${tone.gradId})`)
        body.classList.add('node-water-body')
        g.appendChild(body)
      }

      const gloss = document.createElementNS('http://www.w3.org/2000/svg', 'path')
      gloss.setAttribute('d', glossArcPathD(r))
      gloss.setAttribute('fill', 'none')
      gloss.setAttribute('stroke', '#FFFFFF')
      gloss.setAttribute('stroke-width', '1.2')
      gloss.setAttribute('stroke-opacity', '0.55')
      gloss.setAttribute('stroke-linecap', 'round')
      gloss.setAttribute('pointer-events', 'none')
      gloss.classList.add('node-water-gloss')
      g.appendChild(gloss)

      waterEls.set(n.slug, {
        body,
        gloss,
        fullCircle,
        level: n.mastery,
        radius: r,
        // 初始相位错开，避免满屏球体像同一个节拍器一起晃。
        phase: (waterEls.size * 7) % 60,
      })
    }

    // Text label wrapper for better readability
    const textBg = document.createElementNS('http://www.w3.org/2000/svg', 'rect')
    g.appendChild(textBg) // we'll size this after we know text size

    const text = document.createElementNS('http://www.w3.org/2000/svg', 'text')
    text.setAttribute('text-anchor', 'middle')
    text.setAttribute('dy', String(r + 14))
    text.setAttribute('font-size', '11')
    text.setAttribute('fill', 'var(--td-text-color-secondary)')
    text.setAttribute('pointer-events', 'none')
    text.style.textShadow = '0 1px 3px var(--td-bg-color-container), 0 -1px 3px var(--td-bg-color-container), 1px 0 3px var(--td-bg-color-container), -1px 0 3px var(--td-bg-color-container)'
    text.textContent = n.title.length > 14 ? n.title.substring(0, 14) + '…' : n.title
    g.appendChild(text)

    // Hover bloom button — the ⊕ badge floating off the node's upper-right.
    // Invisible by default; fades in on mouseenter when bloom would
    // actually do something (node has hidden neighbors and isn't the ego
    // center / isn't on overview). Clicking it skips the drawer round-trip
    // and pulls the neighbors straight onto the canvas.
    //
    // Stacking order note: this element has to come AFTER text so SVG's
    // painter's algorithm draws it on top; the node-shadow filter and
    // the drawer cover it otherwise.
    let bloomBtn: SVGGElement | null = null
    const bloomBtnEligible = !isEgoCenter && graph.meta?.mode === 'ego' && hiddenNeighbors > 0
    if (bloomBtnEligible) {
      bloomBtn = document.createElementNS('http://www.w3.org/2000/svg', 'g')
      bloomBtn.classList.add('node-bloom-btn')
      bloomBtn.style.opacity = '0'
      bloomBtn.style.transition = 'opacity 0.15s'
      bloomBtn.style.pointerEvents = 'none' // lit up only on hover
      bloomBtn.style.cursor = 'pointer'
      // Position at 45° up-right of the node center, just past the
      // expansion ring so it doesn't overlap the node glyph.
      const btnOffset = r + 6
      const btnX = Math.SQRT1_2 * btnOffset
      const btnY = -Math.SQRT1_2 * btnOffset

      const btnBg = document.createElementNS('http://www.w3.org/2000/svg', 'circle')
      btnBg.setAttribute('cx', String(btnX))
      btnBg.setAttribute('cy', String(btnY))
      btnBg.setAttribute('r', '8')
      btnBg.setAttribute('fill', 'var(--td-bg-color-container)')
      btnBg.setAttribute('stroke', 'var(--td-brand-color)')
      btnBg.setAttribute('stroke-width', '1.5')
      bloomBtn.appendChild(btnBg)

      // ⊕ drawn as two short lines — cross-browser-safer than a text glyph
      const btnCrossV = document.createElementNS('http://www.w3.org/2000/svg', 'line')
      btnCrossV.setAttribute('x1', String(btnX))
      btnCrossV.setAttribute('x2', String(btnX))
      btnCrossV.setAttribute('y1', String(btnY - 4))
      btnCrossV.setAttribute('y2', String(btnY + 4))
      btnCrossV.setAttribute('stroke', 'var(--td-brand-color)')
      btnCrossV.setAttribute('stroke-width', '1.8')
      btnCrossV.setAttribute('stroke-linecap', 'round')
      bloomBtn.appendChild(btnCrossV)

      const btnCrossH = document.createElementNS('http://www.w3.org/2000/svg', 'line')
      btnCrossH.setAttribute('x1', String(btnX - 4))
      btnCrossH.setAttribute('x2', String(btnX + 4))
      btnCrossH.setAttribute('y1', String(btnY))
      btnCrossH.setAttribute('y2', String(btnY))
      btnCrossH.setAttribute('stroke', 'var(--td-brand-color)')
      btnCrossH.setAttribute('stroke-width', '1.8')
      btnCrossH.setAttribute('stroke-linecap', 'round')
      bloomBtn.appendChild(btnCrossH)

      bloomBtn.addEventListener('click', (e) => {
        e.stopPropagation()
        loadBloomNeighbors(n.slug)
      })
      g.appendChild(bloomBtn)
    }

    // Hover highlight
    // We debounce the "leave" side so that quickly sliding the pointer from
    // one node to the next doesn't flash through the fully-unhighlighted state
    // (which is what caused the whole-graph flickering).
    g.addEventListener('mouseenter', () => {
      if (performance.now() < graphHoverSuppressedUntil) return
      if (graphHoverLeaveTimer) {
        clearTimeout(graphHoverLeaveTimer)
        graphHoverLeaveTimer = null
      }
      if (bloomBtn) {
        bloomBtn.style.opacity = '1'
        bloomBtn.style.pointerEvents = 'auto'
      }
      if (!graphSelectedSlug.value) {
        if (graphHighlightSlug.value === n.slug) return
        graphHighlightSlug.value = n.slug
        applyHighlight(n.slug, adjacency, nodeEls, edgeEls)
      } else if (graphSelectedSlug.value !== n.slug) {
        if (graphHighlightSlug.value === n.slug) return
        graphHighlightSlug.value = n.slug
        applyHighlight(graphSelectedSlug.value, adjacency, nodeEls, edgeEls, n.slug)
      }
    })
    g.addEventListener('mouseleave', () => {
      if (graphHoverLeaveTimer) clearTimeout(graphHoverLeaveTimer)
      if (bloomBtn) {
        bloomBtn.style.opacity = '0'
        bloomBtn.style.pointerEvents = 'none'
      }
      graphHoverLeaveTimer = setTimeout(() => {
        graphHoverLeaveTimer = null
        if (!graphSelectedSlug.value) {
          graphHighlightSlug.value = null
          clearHighlight(nodeEls, edgeEls)
        } else {
          graphHighlightSlug.value = null
          applyHighlight(graphSelectedSlug.value, adjacency, nodeEls, edgeEls)
        }
      }, 60)
    })

    // Single-click behaviour + keyboard-modifier shortcuts to skip the
    // drawer round-trip for power-user navigation:
    //
    //   plain click  → select & open drawer (original behaviour)
    //   shift+click  → bloom this node's neighbors onto the canvas
    //   double-click → pivot to this node as the new ego center
    //
    // Drawer is by far the slower path (page fetch + render), so adding
    // canvas-direct expand / bloom removes a 2-3 second round-trip from
    // every exploration step. We still want shift+click to be
    // discoverable, so the drawer's buttons remain — they're the
    // keyboard-free fallback.
    //
    // Implementation note: we listen to click AND dblclick. The browser
    // fires both click events of a dblclick too, but we debounce via
    // `pendingSingleClick` — the first click sets a 220ms timer to open
    // the drawer; dblclick arriving inside that window cancels the
    // timer and runs expand instead. `event.detail` (click count) is
    // less portable across synthetic events, so we track state explicitly.
    let pendingSingleClick: ReturnType<typeof setTimeout> | null = null
    g.addEventListener('click', (e) => {
      e.stopPropagation()

      if (e.shiftKey) {
        // Shift = Bloom. Skip the drawer entirely, skip selection — the
        // user's intent is "bring in the neighbors", not "read this page".
        // Center / isOverview cases are handled inside loadBloomNeighbors
        // (center no-ops, overview pivots to ego).
        if (pendingSingleClick) { clearTimeout(pendingSingleClick); pendingSingleClick = null }
        loadBloomNeighbors(n.slug)
        return
      }

      if (pendingSingleClick) clearTimeout(pendingSingleClick)
      pendingSingleClick = setTimeout(() => {
        pendingSingleClick = null

        // Select and highlight
        graphSelectedSlug.value = n.slug
        applyHighlight(n.slug, adjacency, nodeEls, edgeEls)
        // 边界引导：点击中心节点后渲染局部涟漪、记录曝光与点击。
        handleBoundaryActivation(n.slug, adjacency)

        // Auto pan to center the node, shifted left for drawer
        if (graphPanZoomRef) {
          const container = graphRef.value
          if (container) {
            const width = container.clientWidth
            const height = container.clientHeight
            graphPanZoomRef.flyTo(
              width / 2 - n.x * graphPanZoomRef.getScale() - 240,
              height / 2 - n.y * graphPanZoomRef.getScale()
            )
          }
        }

        // Open drawer (it will handle drawer visibility and fetching content)
        openGraphDrawer(n.slug)
      }, 220)
    })

    g.addEventListener('dblclick', (e) => {
      e.stopPropagation()
      if (pendingSingleClick) { clearTimeout(pendingSingleClick); pendingSingleClick = null }
      loadEgoGraph(n.slug)
    })

    // Drag support
    setupDrag(g, n, nodeMap, edgeEls, nodeEls, nodeRadius)

    nodeG.appendChild(g)
    nodeEls.push({ g, circle, text, activeRing, node: n })
  }

  // Measure after all DOM writes to avoid forcing a layout for every node.
  for (const { text, node } of nodeEls) node.labelWidth = text.getComputedTextLength() || node.labelWidth
  // Hide only after every measurement, keeping reads and writes separate.
  // The first label pass reveals only the collision-filtered set.
  for (const { text } of nodeEls) text.style.display = 'none'

  // Pan & zoom on SVG background
  const centerNode = nodeMap.get(graphCenter.value)
  const initialFocus = centerNode ?? layout.clusters[0] ?? graphNodes[0]
  const availableWidth = Math.max(160, width - (graphDrawerVisible.value ? 480 : Math.min(240, width * 0.25)))
  setupPanZoom(svg, rootG, previousViewport ?? initialGraphViewport(graphNodes, availableWidth, height, initialFocus))

  applyGraphGroupClasses(rootG, nodeEls, edgeEls)

  // Links and repulsion determine the shape without a circular boundary.
  // Existing nodes stay still during incremental expansion, including pins.
  const retained = new Set(priorCoords.keys())
  let alpha = 1.0
  let frame = 0
  const lastNodePositions = createGraphPositionWriter(nodeEls, edgeEls, nodeMap, nodeRadius)
  const updateAnimatedPositions = (flush = false) => lastNodePositions.write(flush)
  function tick() {
    alpha *= 0.985
    if (alpha < 0.02) {
      updateAnimatedPositions(true)
      refreshGraphLabels()
      graphAnimFrame = 0
      grantWaterAnimation()
      return
    }
    stepGraphLayout(graphNodes, renderEdges, layout.placements, alpha, retained)
    updateAnimatedPositions()

    if (++frame % 6 === 0) refreshGraphLabels()
    graphAnimFrame = requestAnimationFrame(tick)
  }

  // Initial positions before first paint
  updateAnimatedPositions(true)

  // Store node and edge refs for search and arrow toggle
  graphNodeElsRef = nodeEls
  graphEdgeElsRef = edgeEls.map(e => ({ line: e.line, source: e.source, target: e.target, bidir: e.bidir }))
  graphAdjacencyRef = adjacency

  applyGraphFilters()

  if (graphNodes.length) graphAnimFrame = requestAnimationFrame(tick)
  graphReady.value = true
  if (graphSelectedSlug.value && nodeMap.has(graphSelectedSlug.value)) {
    applyHighlight(graphSelectedSlug.value, adjacency, nodeEls, edgeEls)
  }
  // 立即授予水波动画名额，不等力导向衰减结束（那要 4s 以上，体感上就像
  // 「动画没生效」）。tick() 结束时还会再调一次，幂等。
  grantWaterAnimation()
  refreshGraphLabels()
}

// The slider is overview-only. Re-render in place so landmarks already on
// screen keep their coordinates while the newly revealed pages join them.
// Sync so a search that raises the level can center the node afterwards.
watch(graphDetailLevel, () => {
  if (graphMode.value !== 'overview') return
  renderGraph({ preserveLayout: true })
}, { flush: 'sync' })

function createGraphPositionWriter(
  nodeEls: { g: SVGGElement; node: GNode }[],
  edgeEls: { line: SVGLineElement; source: string; target: string }[],
  nodeMap: Map<string, GNode>,
  nodeRadius: (n: GNode) => number,
  minMove = 0.25,
) {
  const lastNodePositions = new Map<string, { x: number; y: number }>()
  const minMoveSq = minMove * minMove
  return {
    write(flush = false) {
      const moved = new Set<string>()
      for (const { g, node } of nodeEls) {
        const previous = lastNodePositions.get(node.slug)
        const dx = previous ? node.x - previous.x : Infinity
        const dy = previous ? node.y - previous.y : Infinity
        if (flush || !previous || dx * dx + dy * dy >= minMoveSq) {
          g.setAttribute('transform', `translate(${node.x},${node.y})`)
          lastNodePositions.set(node.slug, { x: node.x, y: node.y })
          moved.add(node.slug)
        }
      }
      if (!moved.size) return
      for (const e of edgeEls) {
        if (!flush && !moved.has(e.source) && !moved.has(e.target)) continue
        const s = nodeMap.get(e.source)
        const t = nodeMap.get(e.target)
        if (s && t) setEdgePositions(e.line, s, t, nodeRadius)
      }
    },
  }
}

// Set edge line positions, shortened to stop at node circle boundary so arrows are visible
function setEdgePositions(line: SVGLineElement, s: GNode, t: GNode, nodeRadius: (n: GNode) => number) {
  const dx = t.x - s.x
  const dy = t.y - s.y
  const dist = Math.sqrt(dx * dx + dy * dy) || 1
  const ux = dx / dist
  const uy = dy / dist

  // Shorten each end by the node radius, plus a margin only while arrowheads
  // are drawn; otherwise the gaps form a ring of line ends around every node.
  const margin = graphEdgeMarkersVisible ? 4 : 0
  const rS = nodeRadius(s) + margin
  const rT = nodeRadius(t) + margin

  line.setAttribute('x1', String(s.x + ux * rS))
  line.setAttribute('y1', String(s.y + uy * rS))
  line.setAttribute('x2', String(t.x - ux * rT))
  line.setAttribute('y2', String(t.y - uy * rT))
}

// ─── Drag ───
function setupDrag(
  g: SVGGElement, node: GNode,
  nodeMap: Map<string, GNode>,
  edgeEls: { line: SVGLineElement; source: string; target: string; bidir: boolean }[],
  nodeEls: GraphNodeElement[],
  nodeRadius: (n: GNode) => number,
) {
  let dragging = false
  let startX = 0, startY = 0
  let pointerStartX = 0, pointerStartY = 0, moved = false

  function getPoint(e: MouseEvent | Touch) {
    const svg = graphSvg
    if (!svg) return { x: e.clientX, y: e.clientY }
    const pt = svg.createSVGPoint()
    pt.x = e.clientX; pt.y = e.clientY
    const rootG = svg.querySelector('.graph-root') as SVGGElement
    const ctm = rootG?.getCTM()?.inverse()
    if (ctm) {
      const svgP = pt.matrixTransform(ctm)
      return { x: svgP.x, y: svgP.y }
    }
    return { x: e.clientX, y: e.clientY }
  }

  function onStart(e: MouseEvent) {
    if (e.button !== 0) return
    e.stopPropagation()
    dragging = true
    moved = false
    pointerStartX = e.clientX; pointerStartY = e.clientY
    node.pinned = true
    const p = getPoint(e)
    startX = p.x - node.x
    startY = p.y - node.y
    g.querySelector('.node-circle')?.setAttribute('stroke', nodeColorMap[node.type] || '#8c8c8c')
    g.querySelector('.node-circle')?.setAttribute('stroke-width', '2.5')
    window.addEventListener('mousemove', onMove)
    window.addEventListener('mouseup', onEnd)
  }

  function onMove(e: MouseEvent) {
    if (!dragging) return
    if (Math.hypot(e.clientX - pointerStartX, e.clientY - pointerStartY) > 4) moved = true
    const p = getPoint(e)
    node.x = p.x - startX
    node.y = p.y - startY
    node.vx = 0; node.vy = 0
    g.setAttribute('transform', `translate(${node.x},${node.y})`)
    refreshGraphLabels()
    // Update connected edges immediately
    for (const edge of edgeEls) {
      if (edge.source === node.slug || edge.target === node.slug) {
        const sn = nodeMap.get(edge.source)
        const tn = nodeMap.get(edge.target)
        if (sn && tn) setEdgePositions(edge.line, sn, tn, nodeRadius)
      }
    }
  }

  function onEnd() {
    dragging = false
    // Keep pinned after drag so the node stays where user placed it
    g.querySelector('.node-circle')?.setAttribute('stroke', '#fff')
    g.querySelector('.node-circle')?.setAttribute('stroke-width', '1.5')
    window.removeEventListener('mousemove', onMove)
    window.removeEventListener('mouseup', onEnd)
  }

  g.addEventListener('mousedown', onStart)
  g.addEventListener('click', e => {
    if (moved) { e.preventDefault(); e.stopImmediatePropagation(); moved = false }
  }, true)
}

// ─── Pan & Zoom ───
function setupPanZoom(svg: SVGSVGElement, rootG: SVGGElement, viewport?: { scale: number; x: number; y: number }) {
  let scale = viewport?.scale ?? 1
  let translateX = viewport?.x ?? 0, translateY = viewport?.y ?? 0
  let panning = false
  let panStartX = 0, panStartY = 0
  let dragStartX = 0, dragStartY = 0
  let labelFrame = 0
  let labelScale: number | undefined

  function scheduleLabelsUpdate() {
    if (labelFrame) return
    labelFrame = requestAnimationFrame(() => {
      labelFrame = 0
      updateLabelsVisibility()
    })
  }

  function applyTransform() {
    rootG.setAttribute('transform', `translate(${translateX},${translateY}) scale(${scale})`)
    // Translation does not change screen-space label collisions or contours.
    // Keep the viewport immediate, but coalesce zoom/layout/hover work per frame.
    if (scale !== labelScale) scheduleLabelsUpdate()
    // 缩放过小时暂停水波，只保留静态水位（避免远观时无意义的重绘）。
    svg.classList.toggle('graph-low-zoom', scale < 0.55)
  }

  function updateLabelsVisibility() {
    labelScale = scale
    // Arrowheads shrink to specks around every node when zoomed out.
    rootG.classList.toggle('hide-edge-markers', scale < 0.8)
    const markersVisible = showArrows.value && scale >= 0.8
    if (markersVisible !== graphEdgeMarkersVisible) {
      graphEdgeMarkersVisible = markersVisible
      const bySlug = new Map(graphNodes.map(n => [n.slug, n]))
      for (const e of graphEdgeElsRef) {
        const s = bySlug.get(e.source), t = bySlug.get(e.target)
        if (s && t) setEdgePositions(e.line, s, t, n => graphNodeRadius(n.linkCount))
      }
    }
    // Hide labels when zoomed out too much or hide less important labels
    // We only want to show labels for important nodes (high link count) when zoomed out
    for (const { text, top } of graphSectionEls) {
      const fontSize = String(13 / scale), y = String(top - 12 / scale)
      if (text.getAttribute('font-size') !== fontSize) text.setAttribute('font-size', fontSize)
      if (text.getAttribute('y') !== y) text.setAttribute('y', y)
    }
    const positionsBySlug = new Map(graphNodes.map(n => [n.slug, n]))
    for (const contour of graphContourEls) {
      const { path, cluster } = contour
      const members = cluster.slugs.flatMap(slug => positionsBySlug.has(slug) ? [positionsBySlug.get(slug)!] : [])
      // Panning and hover do not change geometry. Rebuild only after zoom or
      // node movement, keeping the more detailed contour cheap to interact with.
      if (contour.scale !== scale || contour.positions?.length !== members.length * 2
        || members.some((n, i) => contour.positions![i * 2] !== n.x || contour.positions![i * 2 + 1] !== n.y)) {
        path.setAttribute('d', graphClusterOutline(members.map(n => ({ ...n, radius: graphNodeRadius(n.linkCount) })), scale))
        contour.scale = scale
        contour.positions = members.flatMap(n => [n.x, n.y])
      }
      path.classList.toggle('is-dimmed', graphFocusedSlugs.size > 0 && !graphFocusedSlugs.has(cluster.representative))
    }
    const groupLabels = graphClusterEls.flatMap(({ group, cluster, anchorSlug, labelWidth, priority }) => {
      const anchor = positionsBySlug.get(anchorSlug)
      // While a group is focused, every other group keeps exactly its name,
      // at any zoom, as the way to switch to it.
      const outside = graphFocusedSlugs.size > 0 && !graphFocusedSlugs.has(cluster.representative)
      group.classList.toggle('is-outside-focus', outside)
      const shown = !!anchor && (outside ? anchorSlug === cluster.anchors[0] : scale < 1.2)
      if (!shown || !anchor) return []
      const labelX = anchor.x
      const labelY = anchor.y + graphNodeRadius(anchor.linkCount) + 18 / scale
      const x = labelX * scale, y = labelY * scale
      group.setAttribute('transform', `translate(${labelX},${labelY}) scale(${1 / scale})`)
      return [{ slug: `anchor:${anchorSlug}`, priority,
        required: outside || anchor.slug === graphSelectedSlug.value || anchor.slug === graphHighlightSlug.value,
        left: x - labelWidth / 2 - 8, right: x + labelWidth / 2 + 8, top: y - 16, bottom: y + 5 }]
    })
    const captionedSlugs = new Set(groupLabels.map(label => label.slug.slice('anchor:'.length)))
    const candidates = graphNodeElsRef.flatMap(({ node }) => {
      const required = node.slug === graphSelectedSlug.value || node.slug === graphHighlightSlug.value
      // The representative caption replaces its ordinary label at overview
      // scales, including hover/selection, so the page name appears only once.
      if (captionedSlugs.has(node.slug)) return []
      // Reveal names after a modest zoom from the overview. Screen-space
      // collision filtering below controls clutter, regardless of graph size.
      const showDetail = scale >= 0.5 || (graphFocusedSlugs.has(node.slug) && scale >= 0.4)
      const landmark = graphImportantSlugs.has(node.slug) && (groupLabels.length === 0 || scale >= 0.4)
      if (!required && !showDetail && !landmark) return []
      const halfWidth = node.labelWidth * 12 / 11 / 2 + 5
      const baseline = (node.y + graphNodeRadius(node.linkCount)) * scale + 16
      return [{ slug: node.slug, priority: node.linkCount, required,
        left: node.x * scale - halfWidth, right: node.x * scale + halfWidth,
        top: baseline - 15, bottom: baseline + 4 }]
    })
    const visible = visibleGraphLabels([...groupLabels, ...candidates])
    for (const { group, anchorSlug } of graphClusterEls) {
      const shown = visible.has(`anchor:${anchorSlug}`)
      const display = shown ? '' : 'none', tabIndex = shown ? '0' : '-1'
      if (group.style.display !== display) group.style.display = display
      if (group.getAttribute('tabindex') !== tabIndex) group.setAttribute('tabindex', tabIndex)
    }
    for (const { text, node } of graphNodeElsRef) {
      const shown = visible.has(node.slug)
      const display = shown ? '' : 'none'
      if (text.style.display !== display) text.style.display = display
      if (!shown) continue
      // Only visible labels need screen-pixel sizing. Check attributes so
      // hover/layout refreshes at the same zoom do not trigger SVG layout.
      const fontSize = String(12 / scale), dy = String(graphNodeRadius(node.linkCount) + 16 / scale)
      if (text.getAttribute('font-size') !== fontSize) text.setAttribute('font-size', fontSize)
      if (text.getAttribute('dy') !== dy) text.setAttribute('dy', dy)
    }
  }
  refreshGraphLabels = scheduleLabelsUpdate

  // Export methods for programmatic pan/zoom
  let animId = 0
  graphPanZoomRef = {
    setScale: (s: number) => { scale = s },
    setTranslate: (x: number, y: number) => { translateX = x; translateY = y },
    apply: applyTransform,
    getScale: () => scale,
    getTranslate: () => ({ x: translateX, y: translateY }),
    flyTo: (tx: number, ty: number, s?: number, duration = 400) => {
      cancelAnimationFrame(animId)
      const startX = translateX, startY = translateY, startScale = scale
      const targetScale = s || scale
      const startTime = performance.now()
      const animate = (time: number) => {
        let t = (time - startTime) / duration
        if (t > 1) t = 1
        const ease = 1 - Math.pow(1 - t, 3) // cubic ease out
        translateX = startX + (tx - startX) * ease
        translateY = startY + (ty - startY) * ease
        scale = startScale + (targetScale - startScale) * ease
        applyTransform()
        if (t < 1) animId = requestAnimationFrame(animate)
      }
      animId = requestAnimationFrame(animate)
    }
  }

  // Zoom with mouse wheel
  svg.addEventListener('wheel', (e) => {
    e.preventDefault()
    cancelAnimationFrame(animId)
    const zoomFactor = e.deltaY > 0 ? 0.92 : 1.08
    const newScale = Math.max(0.005, Math.min(5, scale * zoomFactor))

    // Zoom towards cursor
    const rect = svg.getBoundingClientRect()
    const cx = e.clientX - rect.left
    const cy = e.clientY - rect.top
    translateX = cx - (cx - translateX) * (newScale / scale)
    translateY = cy - (cy - translateY) * (newScale / scale)
    scale = newScale
    applyTransform()
  }, { passive: false })

  // Pan with mouse drag on background
  svg.addEventListener('mousedown', (e) => {
    if (e.button !== 0) return
    // Only pan if clicking the SVG background, not a node
    if (!(e.target as Element).closest('[data-graph-node], .graph-cluster-caption')) {
      cancelAnimationFrame(animId)
      panning = true
      panStartX = e.clientX - translateX
      panStartY = e.clientY - translateY
      dragStartX = e.clientX
      dragStartY = e.clientY
      svg.style.cursor = 'grabbing'
    }
  })

  const onMouseMove = (e: MouseEvent) => {
    if (!panning) return
    translateX = e.clientX - panStartX
    translateY = e.clientY - panStartY
    applyTransform()
  }

  const onMouseUp = (e: MouseEvent) => {
    if (panning) {
      panning = false
      svg.style.cursor = 'grab'

      // If we barely moved, consider it a click to clear selection
      const dx = e.clientX - dragStartX
      const dy = e.clientY - dragStartY
      if (Math.abs(dx) < 5 && Math.abs(dy) < 5) {
        if (!(e.target as Element).closest('[data-graph-node], .graph-cluster-caption')) {
          // Clear the innermost state first: a selection, then the group focus.
          if (graphSelectedSlug.value || graphDrawerVisible.value) {
            graphSelectedSlug.value = null
            graphDrawerVisible.value = false
            clearHighlight(graphNodeElsRef, graphEdgeElsRef)
          } else exitGraphFocus()
        }
      }
    }
  }
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || !graphFocusGroup.value || graphDrawerVisible.value) return
    if (e.target instanceof Element && e.target.closest('input, textarea, [contenteditable="true"]')) return
    exitGraphFocus()
  }
  window.addEventListener('mousemove', onMouseMove)
  window.addEventListener('mouseup', onMouseUp)
  window.addEventListener('keydown', onKeyDown)
  disposeGraphPanZoom = () => {
    cancelAnimationFrame(animId)
    cancelAnimationFrame(labelFrame)
    window.removeEventListener('mousemove', onMouseMove)
    window.removeEventListener('mouseup', onMouseUp)
    window.removeEventListener('keydown', onKeyDown)
  }
  applyTransform()
}

// ─── 下一步推荐（点击中心节点后，生成最多 3 个一跳边界候选） ───

// 页面类型优先级：summary/entity/concept 更适合作为下一步阅读，synthesis/
// comparison 是聚合/对比页，放到后面。
const RECOMMEND_TYPE_ORDER: Record<string, number> = {
  summary: 0, entity: 1, concept: 2, synthesis: 3, comparison: 4,
}

interface Recommendation {
  slug: string
  title: string
  type: string
  score: number
}

// computeRecommendations 返回 centerSlug 的一跳邻居中「位于 PPR 边界候选集、
// 低状态（水位 < 40）、非 index 页」的节点，按 PPR 分数降序 → 状态升序 →
// 类型优先级 → 标题排序，最多取 3 个。远端多跳候选不纳入。
function computeRecommendations(centerSlug: string, adjacency: Map<string, Set<string>>): Recommendation[] {
  const neighbors = adjacency.get(centerSlug)
  if (!neighbors) return []
  const recs: Recommendation[] = []
  for (const nb of neighbors) {
    if (nb === centerSlug) continue
    const n = graphNodes.find(g => g.slug === nb)
    if (!n) continue
    if (!n.boundary) continue
    if (n.type === 'index') continue
    if (n.mastery >= 40) continue
    recs.push({ slug: n.slug, title: n.title, type: n.type, score: n.boundaryScore })
  }
  recs.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score
    const ma = graphNodes.find(g => g.slug === a.slug)?.mastery ?? 0
    const mb = graphNodes.find(g => g.slug === b.slug)?.mastery ?? 0
    if (ma !== mb) return ma - mb
    const ta = RECOMMEND_TYPE_ORDER[a.type] ?? 9
    const tb = RECOMMEND_TYPE_ORDER[b.type] ?? 9
    if (ta !== tb) return ta - tb
    return a.slug.localeCompare(b.slug)
  })
  return recs.slice(0, 3)
}

// handleBoundaryActivation 是「节点被激活为中心」时统一执行的边界引导逻辑：
// 生成下一步推荐 → 仅刷新抽屉内「继续探索」列表 → 写入曝光，并在被激活节点本身
// 是边界候选时标记点击。直接点击 / 搜索选中共用，确保两条路径都记录曝光点击。
function handleBoundaryActivation(slug: string, adjacency: Map<string, Set<string>>) {
  if (!masteryEnabled.value) {
    graphRecommendations.value = []
    return
  }
  const recs = computeRecommendations(slug, adjacency)
  graphRecommendations.value = recs.map(r => ({ slug: r.slug, title: r.title, type: r.type }))
  const node = graphNodes.find(n => n.slug === slug)
  if (node && node.boundary) {
    markExposureClicked({ knowledge_base_id: props.knowledgeBaseId, candidate_slug: slug }).catch(() => {})
  }
  if (recs.length > 0) {
    recordExposure({
      knowledge_base_id: props.knowledgeBaseId,
      trigger_slug: slug,
      candidate_slugs: recs.map(r => r.slug),
    }).catch(() => {})
  }
  // 选中变化后重新分配水波动画名额（选中节点优先）。
  grantWaterAnimation()
}

// ─── Hover Highlight ───
function applyGraphGroupClasses(
  root: SVGGElement | null,
  nodeEls: { g: SVGGElement; node: GNode }[],
  edgeEls: { line: SVGLineElement; source: string; target: string }[],
) {
  const active = graphFocusedSlugs.size > 0
  for (const { g, node } of nodeEls) g.classList.toggle('is-group-member', active && graphFocusedSlugs.has(node.slug))
  for (const e of edgeEls) e.line.classList.toggle('is-group-edge', active && graphFocusedSlugs.has(e.source) && graphFocusedSlugs.has(e.target))
  root?.classList.toggle('is-group-focused', active)
  if (active) root?.classList.add('is-highlighting')
  else root?.classList.remove('is-highlighting')
}

function applyHighlight(
  slug: string,
  adjacency: Map<string, Set<string>>,
  nodeEls: GraphNodeElement[],
  edgeEls: { line: SVGLineElement; source: string; target: string; bidir: boolean }[],
  hoverSlug?: string
) {
  refreshGraphLabels()
  const neighbors = adjacency.get(slug) || new Set<string>()
  const hoverNeighbors: Set<string> = hoverSlug ? (adjacency.get(hoverSlug) || new Set<string>()) : new Set<string>()
  const previous: GraphHighlightSnapshot | null = graphHighlightState
  const next = new Map<string, GraphHighlightState>()
  const nextRings = new Map<string, 'shown' | 'hidden'>()
  const nextEdges = new Map<SVGLineElement, string>()
  const addState = (id: string, nextState: GraphHighlightState) => next.set(id, nextState)

  addState(slug, 'primary')
  for (const neighbor of neighbors) addState(neighbor, 'neighbor')
  if (hoverSlug) {
    addState(hoverSlug, 'primary')
    for (const neighbor of hoverNeighbors) addState(neighbor, 'neighbor')
  }

  // Helper to get consistent radius
  const getRadius = (n: GNode) => graphNodeRadius(n.linkCount)
  const desiredNodeState = (node: GNode) => next.get(node.slug) || 'dimmed'
  const graphRoot = (edgeEls[0]?.line.parentElement?.parentElement
    ?? nodeEls[0]?.g.parentElement?.parentElement) as SVGGElement | null
  graphRoot?.classList.add('is-highlighting')
  graphRoot?.classList.remove('is-group-focused')
  const nodeElsBySlug = new Map<string, GraphNodeElement>(nodeEls.map(node => [node.node.slug, node]))
  const contextSlugs = new Set<string>()
  next.forEach((state, slug) => {
    if (state !== 'dimmed') contextSlugs.add(slug)
  })
  if (previous) {
    previous.nodes.forEach((state, slug) => {
      if (state !== 'dimmed' && !contextSlugs.has(slug)) {
        const element = nodeElsBySlug.get(slug)
        if (element?.g.classList.contains('is-highlight-context')) element.g.classList.remove('is-highlight-context')
      }
    })
  }
  for (const slug of contextSlugs) {
    const element = nodeElsBySlug.get(slug)
    if (!element) continue
    element.g.classList.add('is-highlight-context')
  }
  for (const { g, circle, activeRing, node } of nodeEls) {
    const r = getRadius(node)
    const state = desiredNodeState(node)
    next.set(node.slug, state)
    const rUsed = state === 'primary' ? r + 3 : r
    if (state === 'primary') {
      if (previous?.nodes.get(node.slug) !== 'primary') {
        circle.setAttribute('r', String(rUsed))
        circle.setAttribute('stroke-width', '2.5')
      }
    } else if (previous?.nodes.get(node.slug) === 'primary') {
      circle.setAttribute('r', String(r))
      circle.setAttribute('stroke-width', '1.5')
    }

    // 同步水体几何（选中放大改变半径时，水位球内部也要跟着变）。
    updateWaterGeometry(node.slug, rUsed)

    const ringState = node.slug === graphSelectedSlug.value ? 'shown' : 'hidden'
    nextRings.set(node.slug, ringState)
  }
  if (previous) {
    previous.rings.forEach((ringState, slug) => {
      if (ringState === 'shown' && nextRings.get(slug) !== 'shown') nodeElsBySlug.get(slug)?.activeRing.style.setProperty('opacity', '0')
    })
  }
  nextRings.forEach((ringState, slug) => {
    const element = nodeElsBySlug.get(slug)
    if (ringState === 'shown' && element && previous?.rings.get(slug) !== 'shown') {
      element.activeRing.style.setProperty('opacity', '1')
    }
  })
  const nodeMap = new Map(nodeEls.map(node => [node.node.slug, node.node]))
  const hlColorBySlug = new Map(nodeEls.map(node => [node.node.slug, nodeColorMap[node.node.type] || '#0052d9']))
  for (const e of edgeEls) {
    const sourceState = desiredNodeState(nodeMap.get(e.source)!)
    const targetState = desiredNodeState(nodeMap.get(e.target)!)
    const highlighted = sourceState !== 'dimmed' || targetState !== 'dimmed'
    const driver = sourceState === 'primary' ? e.source : targetState === 'primary' ? e.target : ''
    const edgeState = highlighted ? `hl:${driver}` : 'dimmed'
    nextEdges.set(e.line, edgeState)
    if (previous?.edges.get(e.line) === edgeState) continue
    if (highlighted) {
      if (!e.line.classList.contains('is-highlighted')) e.line.classList.add('is-highlighted')
      e.line.style.setProperty('--graph-highlight-color', hlColorBySlug.get(driver) || '#0052d9')
      setEdgeMarkers(e, '-hl')
    } else if (previous?.edges.get(e.line)?.startsWith('hl:')) {
      e.line.classList.remove('is-highlighted')
      e.line.style.removeProperty('--graph-highlight-color')
      setEdgeMarkers(e)
    }
  }
  graphHighlightState = { nodes: next, rings: nextRings, edges: nextEdges }
}

function setEdgeMarkers(e: { line: SVGLineElement; bidir: boolean }, suffix = '') {
  if (!showArrows.value) {
    e.line.removeAttribute('marker-end')
    e.line.removeAttribute('marker-start')
    return
  }
  e.line.setAttribute('marker-end', `url(#arrow-end${suffix})`)
  if (e.bidir) e.line.setAttribute('marker-start', `url(#arrow-start${suffix})`)
  else e.line.removeAttribute('marker-start')
}

function clearHighlight(
  nodeEls: GraphNodeElement[],
  edgeEls: { line: SVGLineElement; source: string; target: string; bidir: boolean }[],
) {
  const nodeElsBySlug = new Map<string, GraphNodeElement>(nodeEls.map(node => [node.node.slug, node]))
  if (graphSelectedSlug.value) {
    applyHighlight(graphSelectedSlug.value, graphAdjacencyRef, nodeEls, edgeEls)
    return
  }

  refreshGraphLabels()
  // 无选中时清空下一步推荐抽屉列表（地图上不再有涟漪）。
  graphRecommendations.value = []
  const previous: GraphHighlightSnapshot | null = graphHighlightState
  const graphRoot = (edgeEls[0]?.line.parentElement?.parentElement
    ?? nodeEls[0]?.g.parentElement?.parentElement) as SVGGElement | null
  const shouldGroupFocus = graphFocusedSlugs.size > 0
  if (graphGroupMembersDirty) {
    applyGraphGroupClasses(graphRoot, nodeEls, edgeEls)
    graphGroupMembersDirty = false
  }
  graphRoot?.classList.toggle('is-highlighting', shouldGroupFocus)
  graphRoot?.classList.toggle('is-group-focused', shouldGroupFocus)
  const getRadius = (n: GNode) => graphNodeRadius(n.linkCount)
  if (previous) {
    previous.nodes.forEach((state, slug) => {
      if (state === 'dimmed') return
      const element = nodeElsBySlug.get(slug)
      if (!element) return
      element.g.classList.remove('is-highlight-context')
      const radius = getRadius(element.node)
      element.circle.setAttribute('r', String(radius))
      element.circle.setAttribute('stroke-width', '1.5')
      updateWaterGeometry(slug, radius)
    })
  }

  if (previous) {
    for (const [slug, ringState] of previous.rings) {
      if (ringState !== 'shown') continue
      nodeElsBySlug.get(slug)?.activeRing.style.setProperty('opacity', '0')
    }
  }
  for (const e of edgeEls) {
    if (!previous?.edges.get(e.line)?.startsWith('hl:')) continue
    e.line.classList.remove('is-highlighted')
    e.line.style.removeProperty('--graph-highlight-color')
    setEdgeMarkers(e)
  }
  graphHighlightState = null
}

// graphSearchOptions drives the search select dropdown. When the input is
// empty we fall back to the overview top-500 snapshot so users can still
// browse the most-connected pages without typing — matching the old
// client-filter UX. Once the user types we switch to a remote full-text
// search against the wiki API so the dropdown can reach pages that sit
// outside the canvas (up to the whole 4万-page KB).
const graphSearchOptions = ref<{ label: string; value: string }[]>([])
const graphSearchLoading = ref(false)
let graphSearchDebounce: ReturnType<typeof setTimeout> | null = null
let graphSearchSeq = 0

// graphSearchDefaultOptions is the snapshot of "global top-500 by link_count"
// used as the empty-keyword default. We populate it lazily from the first
// overview fetch and keep it across ego-mode navigations so drilling into
// a neighborhood doesn't shrink the search surface back to the ego subgraph.
const graphSearchDefaultOptions = ref<{ label: string; value: string }[]>([])

// Expose the empty-state list to the template too, so the initial popup
// open (before the user types) renders the snapshot immediately. Using a
// computed keeps graphSearchOptions.value representing "current keyword
// results" without having to remember which list is active.
const graphSearchEffectiveOptions = computed(() => {
  return graphSearchOptions.value.length > 0
    ? graphSearchOptions.value
    : graphSearchDefaultOptions.value
})

function setGraphSearchDefaultFromNodes(nodes: { slug: string; title: string }[] | undefined) {
  if (!nodes) return
  graphSearchDefaultOptions.value = nodes.map(n => ({ label: n.title, value: n.slug }))
}

async function handleGraphRemoteSearch(keyword: string) {
  const q = (keyword || '').trim()
  if (graphSearchDebounce) {
    clearTimeout(graphSearchDebounce)
    graphSearchDebounce = null
  }
  if (!q) {
    // No keyword — clear keyword-specific results; the computed
    // graphSearchEffectiveOptions will fall back to the top-500 snapshot.
    graphSearchOptions.value = []
    graphSearchLoading.value = false
    return
  }
  graphSearchLoading.value = true
  // Snapshot a monotonic sequence number so stale responses (user kept
  // typing while an earlier request was still in flight) don't overwrite
  // newer results with older ones.
  const seq = ++graphSearchSeq
  graphSearchDebounce = setTimeout(async () => {
    try {
      const res = await searchWikiPages(props.knowledgeBaseId, q, 20)
      if (seq !== graphSearchSeq) return
      const pages: WikiPage[] = (res as any)?.data?.pages || (res as any)?.pages || []
      graphSearchOptions.value = pages.map(p => ({ label: p.title, value: p.slug }))
    } catch (e) {
      if (seq !== graphSearchSeq) return
      console.error('Wiki search failed:', e)
      graphSearchOptions.value = []
    } finally {
      if (seq === graphSearchSeq) graphSearchLoading.value = false
    }
  }, 200)
}

let graphNodeElsRef: { g: SVGGElement; circle: SVGCircleElement; text: SVGTextElement; activeRing: SVGCircleElement; node: GNode }[] = []
let graphEdgeElsRef: { line: SVGLineElement; source: string; target: string; bidir: boolean }[] = []
let graphAdjacencyRef = new Map<string, Set<string>>()

// handleGraphSearchSelect is the single entry point every "jump to this
// slug" path funnels through — the graph search select, drawer wiki-link
// clicks, the ?slug= query param, and the global issues "去处理" button.
// On a 4万-page wiki, the current render contains at most GRAPH_OVERVIEW_LIMIT
// (500) nodes, so most of the wiki is NOT on screen at any given moment.
// If the requested slug is missing from the current canvas we reload the
// graph as an ego view centered on that slug, then finish the highlight
// and drawer flow once the new render is ready. This guarantees any
// navigable link can actually reach its destination regardless of where
// the target sits in the link_count ranking.
async function handleGraphSearchSelect(value: string) {
  if (!value) return
  // A search result must remain reachable even when its shelf was collapsed.
  const revealUnlinked = !showUnlinkedNodes.value && graphUnlinkedSlugs.value.has(value)
  if (revealUnlinked) showUnlinkedNodes.value = true

  if (graphMode.value === 'overview') {
    // A loaded page outside the current level is drawn at the smallest level
    // that contains it. Shelf pages are not in the spanning tree, so they
    // use full detail. Raise the slider before centering.
    const placements = graphDetailPlacements.value
    const needed = placements.has(value)
      ? graphDetailLevelForSlug(graphDetailClusters.value, placements, value)
      : revealUnlinked ? GRAPH_DETAIL_MAX : null
    if (needed !== null && needed > graphDetailLevel.value) {
      graphDetailLevel.value = needed
    } else if (revealUnlinked) {
      renderGraph()
    }
  } else if (revealUnlinked) {
    renderGraph()
  }

  let node = graphNodes.find(n => n.slug === value)
  if (!node) {
    // Target is outside the current subgraph — pivot to an ego view.
    // loadEgoGraph repopulates graphNodes as a side effect.
    await loadEgoGraph(value)
    node = graphNodes.find(n => n.slug === value)
    if (!node) {
      // The slug truly does not exist in the KB (e.g. stale URL, deleted
      // page). loadEgoGraph will have surfaced the backend error in the
      // console; still open the drawer so the user sees the not-found
      // page body rather than a silent no-op.
      openGraphDrawer(value)
      setTimeout(() => { graphSearchValue.value = '' }, 300)
      return
    }
  }

  // Under server-side filtering, every node currently in graphNodes has
  // already passed the active type filter — there is no longer a path
  // where we need to re-enable a filter to make the target visible.

  if (graphPanZoomRef) {
    const container = graphRef.value
    if (container) {
      const width = container.clientWidth
      const height = container.clientHeight
      // Center node while maintaining current scale, shifted left by 240px to account for the 480px drawer
      const currentScale = graphPanZoomRef.getScale()
      graphPanZoomRef.flyTo(
        width / 2 - node.x * currentScale - 240,
        height / 2 - node.y * currentScale
      )
    }
  }

  // Trigger highlight
  graphSelectedSlug.value = value
  graphHighlightSlug.value = value
  if (graphNodeElsRef.length > 0) {
    applyHighlight(value, graphAdjacencyRef, graphNodeElsRef, graphEdgeElsRef)
  }
  // 边界引导：搜索选中同样走统一点击埋点，记录局部涟漪曝光与点击。
  handleBoundaryActivation(value, graphAdjacencyRef)

  // Open drawer automatically when searching
  openGraphDrawer(value)

  // Clear search input after selection to be ready for next search
  setTimeout(() => { graphSearchValue.value = '' }, 300)
}

async function handleGraphSearchEnter(context: { inputValue: string }) {
  const value = context.inputValue?.trim()
  if (!value) return

  // First try the already-loaded remote suggestions — if the user picked a
  // keyword whose results are on screen, fire the first match immediately.
  const match = graphSearchOptions.value.find(opt =>
    opt.label.toLowerCase().includes(value.toLowerCase()) ||
    opt.value.toLowerCase().includes(value.toLowerCase())
  )
  if (match) {
    handleGraphSearchSelect(match.value)
    return
  }

  // Fallback: user hit Enter before suggestions came back (fast typing /
  // network still pending). Run a one-shot search so Enter still navigates
  // somewhere useful rather than silently doing nothing.
  try {
    const res = await searchWikiPages(props.knowledgeBaseId, value, 1)
    const pages: WikiPage[] = (res as any)?.data?.pages || (res as any)?.pages || []
    if (pages.length > 0) {
      handleGraphSearchSelect(pages[0].slug)
    }
  } catch (e) {
    console.error('Wiki search failed on enter:', e)
  }
}

// Load graph when switching to graph view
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

watch(() => props.view, async (v) => {
  if (v === 'graph') {
    // 先结算阅读器里的有效浏览（若刚从 browser 切来），再拉图：上报与拉图
    // 若并发，拉图很可能先返回旧水位，导致「切回来掌握度没变」。
    await flushPageView()
    loadGraph()
  } else if (v === 'browser') {
    // 离开图谱视图前结算本次浏览，避免抽屉随视图卸载导致时长丢失。
    await flushPageView()
    // 切回阅读器时若正停留在某页，恢复计时（切走时计时器已被结算清除）。
    if (selectedPage.value?.slug) {
      startPageViewTimer(selectedPage.value.slug)
    }
    nextTick(async () => {
      if (readerBodyRef.value && renderedContent.value) {
        await hydrateProtectedFileImages(readerBodyRef.value, kbFileAccess.value)
        await renderWikiMermaid(readerBodyRef.value)
      }
    })
  }
})

watch(() => route.query.slug, (newSlug) => {
  if (newSlug && typeof newSlug === 'string') {
    if (!selectedPage.value || selectedPage.value.slug !== newSlug) {
      if (props.view === 'graph') {
        handleGraphSearchSelect(newSlug)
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
  if (props.view === 'graph') loadGraph()
})

onUnmounted(() => {
  // 组件卸载前结算未上报的浏览时长，防止直接离开页面丢数据。
  flushPageView()
  disposeGraphPanZoom()
  if (statsTimer) {
    clearInterval(statsTimer)
  }
  if (graphHoverLeaveTimer) {
    clearTimeout(graphHoverLeaveTimer)
    graphHoverLeaveTimer = null
  }
  if (graphAnimFrame) {
    cancelAnimationFrame(graphAnimFrame)
    graphAnimFrame = 0
  }
  stopWaterFlow()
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

.wiki-reader-meta-text {
  font-size: var(--app-text-md);
  color: var(--td-text-color-placeholder);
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
.wiki-reader-body {
  line-height: 1.6;
  font-size: var(--app-text-base);
  color: var(--td-text-color-primary);

  :deep(pre.mermaid) {
    margin: 12px 0;
    padding: 12px;
    background: transparent;
    text-align: center;
    overflow-x: auto;

    svg {
      max-width: 100%;
      height: auto;
    }
  }

  :deep(h1) {
    font-size: var(--app-text-4xl);
    margin: 28px 0 16px;
    font-weight: 600;
    line-height: 1.4;
  }

  :deep(h2) {
    font-size: var(--app-text-2xl);
    margin: 24px 0 12px;
    font-weight: 600;
    line-height: 1.4;
  }

  :deep(h3) {
    font-size: var(--app-text-xl);
    margin: 20px 0 10px;
    font-weight: 600;
    line-height: 1.5;
  }

  :deep(h4),
  :deep(h5),
  :deep(h6) {
    font-size: var(--app-text-base);
    margin: 16px 0 8px;
    font-weight: 600;
    line-height: 1.5;
  }

  :deep(p) {
    margin: 0 0 14px;
  }

  :deep(ul),
  :deep(ol) {
    margin: 0 0 14px;
    padding-left: 24px;
  }

  :deep(li) {
    margin-bottom: 6px;
    line-height: 1.6;
  }

  :deep(li > p) {
    margin-bottom: 6px;
  }

  :deep(blockquote) {
    margin: 0 0 14px;
    padding: 10px 16px;
    background: var(--td-bg-color-secondarycontainer);
    border-left: 4px solid var(--td-component-border);
    border-radius: 0 4px 4px 0;
    color: var(--td-text-color-secondary);
  }

  :deep(code) {
    font-family: var(--app-font-family-mono);
    font-size: var(--app-text-md);
    padding: 2px 4px;
    background: var(--td-bg-color-secondarycontainer);
    border-radius: var(--app-radius-xs);
    color: var(--td-brand-color);
  }

  :deep(pre) {
    margin: 0 0 14px;
    padding: 12px 16px;
    background: var(--td-bg-color-secondarycontainer);
    border-radius: var(--app-radius-sm);
    overflow-x: auto;

    code {
      padding: 0;
      background: transparent;
      color: inherit;
    }
  }

  :deep(p:has(img)) {
    text-align: center;
    color: var(--td-text-color-secondary);
    font-size: var(--app-text-md);
    margin-top: 16px;
    margin-bottom: 24px;

    img {
      max-width: 100%;
      max-height: 400px;
      object-fit: contain;
      border-radius: var(--app-radius-sm);
      display: block;
      margin: 0 auto 8px;
      cursor: zoom-in;
      transition: opacity var(--app-motion-base);

      &:hover {
        opacity: 0.9;
      }
    }
  }

  :deep(a.wiki-content-link) {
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

  // ── Markdown tables (GFM) ──
  // Use `width: fit-content` so tables shrink to their content instead of
  // always stretching to fill the reader column, while still respecting
  // `max-width: 100%` and allowing horizontal scrolling for wide tables.
  :deep(table) {
    display: block;
    width: fit-content;
    max-width: 100%;
    overflow-x: auto;
    margin: 0 0 16px;
    border-collapse: collapse;
    font-size: var(--app-text-md);
    line-height: 1.55;
    background: var(--td-bg-color-container);
    border: 1px solid var(--td-component-stroke);
    border-radius: var(--app-radius-sm);
    -webkit-overflow-scrolling: touch;
  }

  :deep(table thead) {
    background: var(--td-bg-color-secondarycontainer);
  }

  :deep(table th),
  :deep(table td) {
    padding: 8px 12px;
    border-bottom: 1px solid var(--td-component-stroke);
    border-right: 1px solid var(--td-component-stroke);
    text-align: left;
    vertical-align: top;
    word-break: break-word;
  }

  :deep(table th) {
    font-weight: 600;
    color: var(--td-text-color-primary);
    white-space: nowrap;
  }

  :deep(table th:last-child),
  :deep(table td:last-child) {
    border-right: none;
  }

  :deep(table tbody tr:last-child td) {
    border-bottom: none;
  }

  :deep(table tbody tr:hover) {
    background: var(--td-bg-color-secondarycontainer);
  }

  :deep(table code) {
    font-size: var(--app-text-sm);
  }
}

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

// ── Empty states ──
.wiki-empty-state,
.wiki-reader-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 60px 20px;
  text-align: center;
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

.wiki-empty-icon {
  width: 64px;
  height: 64px;
  border-radius: 50%;
  background: var(--td-bg-color-secondarycontainer);
  display: flex;
  align-items: center;
  justify-content: center;
  margin-bottom: 16px;
  color: var(--td-text-color-placeholder);
}

.wiki-empty-title {
  font-size: var(--app-text-base);
  font-weight: 500;
  color: var(--td-text-color-secondary);
  margin: 0 0 4px;
}

.wiki-empty-desc {
  font-size: var(--app-text-md);
  color: var(--td-text-color-placeholder);
  margin: 0;
}

// ── Graph ──
.graph-navigation-hint {
  position: absolute;
  left: 20px;
  bottom: 16px;
  pointer-events: none;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-sm);
  padding: 5px 9px;
  background: var(--td-bg-color-container);
  border-radius: var(--app-radius-xs);
  z-index: 1;
}

.graph-focus-bar {
  position: absolute;
  left: 50%;
  bottom: 16px;
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: 12px;
  max-width: calc(100% - 360px);
  padding: 6px 6px 6px 14px;
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-pill);
  box-shadow: var(--td-shadow-1);
  font-size: var(--app-text-md);
  color: var(--td-text-color-primary);
  z-index: 2;
  transition: left var(--app-motion-base) ease;

  &.focus-bar-shifted {
    left: calc(50% - 240px);
  }
}

.graph-focus-name {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  max-width: 100%;
  padding: 2px 6px;
  border: 0;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;

  span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  &:hover {
    background: var(--td-bg-color-container-hover);
  }

  &:focus-visible {
    outline: 2px solid var(--td-brand-color);
    outline-offset: 1px;
  }
}

span.graph-focus-name {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: default;

  &:hover {
    background: transparent;
  }
}

.graph-focus-back {
  display: inline-flex;
  flex-shrink: 0;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border: 0;
  border-radius: var(--app-radius-pill);
  background: var(--td-brand-color-light);
  color: var(--td-brand-color);
  font: inherit;
  cursor: pointer;

  &:hover {
    background: var(--td-brand-color-focus);
  }

  &:focus-visible {
    outline: 2px solid var(--td-brand-color);
    outline-offset: 1px;
  }

  kbd {
    padding: 0 4px;
    border: 1px solid currentColor;
    border-radius: var(--app-radius-xs);
    font: inherit;
    font-size: var(--app-text-xs);
    line-height: 16px;
    opacity: 0.7;
  }
}

.wiki-graph-canvas :deep(.graph-cluster-outline) {
  fill-opacity: 0.45;
  stroke-opacity: 0;
  transition: fill-opacity var(--app-motion-fast) ease, stroke-opacity var(--app-motion-fast) ease, opacity var(--app-motion-fast) ease;

  &.is-hovered {
    fill-opacity: 0.8;
    stroke-opacity: 0.8;
  }

  &.is-dimmed {
    opacity: 0.3;
  }

  // Previews the group a switch target leads to.
  &.is-dimmed.is-hovered {
    opacity: 1;
  }

  @media (prefers-reduced-motion: reduce) {
    transition: none;
  }
}

.wiki-graph-canvas :deep(.hide-edge-markers line) {
  marker-start: none;
  marker-end: none;
}

.wiki-graph-canvas :deep(.graph-root.is-highlighting > g > g[data-graph-node]) {
  opacity: 0.2;

  &.is-highlight-context {
    opacity: 1;
  }
}

.wiki-graph-canvas :deep(.graph-root.is-group-focused > g > g[data-graph-node]) {
  opacity: 1;

  &:not(.is-group-member) {
    opacity: 0.12;
  }
}

.wiki-graph-canvas :deep(.graph-root.is-group-focused line) {
  stroke-opacity: 0.05;

  &.is-group-edge {
    stroke-opacity: var(--graph-edge-opacity, 0.42);
  }
}

.wiki-graph-canvas :deep(.graph-root.is-highlighting line) {
  stroke: var(--graph-edge-color);
  stroke-width: var(--graph-edge-width);
  stroke-opacity: 0.08;

  &.is-highlighted {
    stroke: var(--graph-highlight-color, #0052d9);
    stroke-width: 1.5;
    stroke-opacity: 0.85;
  }
}

.wiki-graph-canvas :deep(.graph-cluster-caption) {
  cursor: zoom-in;
  outline: none;

  text {
    paint-order: stroke;
    stroke: var(--td-bg-color-container);
    stroke-width: 4px;
    stroke-linejoin: round;
  }

  .graph-caption-pill {
    display: none;
  }

  &:hover text,
  &:focus-visible text {
    fill: var(--td-brand-color);
    text-decoration: underline;
  }

  &.is-outside-focus {
    cursor: pointer;

    .graph-caption-pill {
      display: inline;
      fill: var(--td-bg-color-container);
      stroke: var(--td-component-border);
      stroke-width: 1px;
      transition: stroke var(--app-motion-instant) ease;
    }

    text {
      fill: var(--td-text-color-secondary);
      font-weight: 500;
      stroke: none;
    }

    &:hover,
    &:focus-visible {
      .graph-caption-pill {
        stroke: var(--td-brand-color);
      }

      text {
        fill: var(--td-brand-color);
        text-decoration: none;
      }
    }
  }
}

.graph-unlinked-toggle {
  margin: 0;
  padding: 0;
  border: 0;
  background: transparent;
  font: inherit;
  color: inherit;
  text-align: left;
}

.wiki-graph {
  flex: 1;
  position: relative;
  overflow: hidden;
  width: 100%;
  height: 100%;
}

.wiki-graph-empty {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
  height: 100%;
  z-index: 20;
  background: var(--td-bg-color-container);
}

.help-glyph-icon {
  font-size: var(--app-text-base) !important;
  font-weight: 600;
  line-height: 14px !important;
  text-align: center;
  width: 14px;
  color: inherit;
}

.wiki-graph-help {
  min-width: 240px;
  max-width: 320px;

  .help-section-title {
    font-size: var(--app-text-xs);
    line-height: 14px;
    color: var(--td-text-color-placeholder);
    text-transform: uppercase;
    letter-spacing: 0.04em;
    margin-bottom: 8px;
    user-select: none;
  }

  .help-rows {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .help-row {
    display: grid;
    grid-template-columns: 110px 1fr;
    gap: 12px;
    font-size: var(--app-text-sm);
    line-height: 16px;
  }

  .help-key {
    color: var(--td-text-color-primary);
    font-weight: 500;
    white-space: nowrap;
  }

  .help-desc {
    color: var(--td-text-color-secondary);
  }
}

.wiki-graph-search-container {
  position: absolute;
  top: 16px;
  left: 16px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  z-index: 10;
  width: 320px;
}

.wiki-graph-search {
  width: 100%;
  box-shadow: var(--td-shadow-1);
  border-radius: var(--app-radius-xs);
}

.graph-issues-badge {
  box-shadow: var(--td-shadow-1);
  opacity: 0.95;
}

:deep(.wiki-graph-drawer) {
  box-shadow: -4px 0 16px rgba(0, 0, 0, 0.08);
}

.graph-search-select {
  background: var(--td-bg-color-container) !important;
  opacity: 0.95;
}

.wiki-graph-canvas {
  width: 100%;
  height: 100%;
  min-height: 500px;
}

.wiki-graph-search-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.wiki-graph-search-row :deep(.t-popup__reference) {
  display: inline-flex;
}

.wiki-graph-search-row .wiki-graph-search {
  flex: 1;
  min-width: 0;
}

.wiki-graph-help-trigger {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  flex-shrink: 0;
  background: transparent;
  border: none;
  color: var(--td-text-color-placeholder);
  font-size: var(--app-text-2xl);
  cursor: pointer;
  user-select: none;
  transition: color var(--app-motion-fast) ease;
}

.wiki-graph-help-trigger:hover {
  color: var(--td-brand-color);
}

.wiki-graph-legend {
  position: absolute;
  top: 16px;
  right: 16px;
  width: 256px;
  max-width: calc(100% - 32px);
  box-sizing: border-box;
  background: var(--td-bg-color-container);
  border: 1px solid var(--td-component-stroke);
  border-radius: var(--app-radius-sm);
  padding: 10px 12px;
  box-shadow: var(--td-shadow-1);
  display: flex;
  flex-direction: column;
  gap: 12px;
  z-index: 10;
  opacity: 0.95;
  transition: right var(--app-motion-slow) cubic-bezier(0.645, 0.045, 0.355, 1);
}

.wiki-graph-legend.legend-shifted {
  right: calc(480px + 16px);
}

.legend-items {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.legend-item {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--app-text-xs);
  color: var(--td-text-color-secondary);

  &.clickable {
    cursor: pointer;
    transition: all var(--app-motion-fast);

    &:hover {
      color: var(--td-text-color-primary);
    }
  }

  &.disabled {
    color: var(--td-text-color-placeholder);
    text-decoration: line-through;
    opacity: 0.5;
  }

  &.active {
    color: var(--td-brand-color);
    font-weight: 600;
  }
}

.legend-dot {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  display: inline-block;
  flex-shrink: 0;
}

.legend-dot--all {
  box-sizing: border-box;
  background: transparent;
  border: 1px dashed var(--td-text-color-secondary);
}

.legend-familiar-ring {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  display: inline-block;
  flex-shrink: 0;
  box-sizing: border-box;
  border: 2px solid #0052d9;
  background: transparent;
}

.legend-divider {
  height: 1px;
  background: var(--td-component-stroke);
  margin: 0 -12px;
}

.legend-divider--inline {
  margin: 2px 0;
}

.legend-actions {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.legend-detail {
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
  min-width: 0;

  .legend-detail-label {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: var(--app-text-xs);
    line-height: 14px;
    color: var(--td-text-color-secondary);
  }

  .legend-detail-value {
    color: var(--td-text-color-primary);
    font-variant-numeric: tabular-nums;
  }

  .legend-detail-hint {
    font-size: var(--app-text-xs);
    line-height: 16px;
    color: var(--td-text-color-placeholder);
  }

  :deep(.t-slider) {
    width: 100%;
  }

  :deep(.t-slider__container) {
    margin-bottom: 24px;
  }

  :deep(.t-slider__mark-text) {
    font-size: var(--app-text-xs);
    color: var(--td-text-color-secondary);
  }
}

.legend-action {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--app-text-xs);
  line-height: 14px;
  color: var(--td-text-color-secondary);
  cursor: pointer;
  user-select: none;
  transition: all var(--app-motion-fast);

  &:hover {
    color: var(--td-brand-color);

    .legend-action-icon {
      color: var(--td-brand-color);
    }
  }

  &.active {
    color: var(--td-brand-color);

    .legend-action-icon {
      color: var(--td-brand-color);
    }
  }
}

.wiki-graph-truncation-hint {
  font-size: var(--app-text-xs);
  line-height: 14px;
  color: var(--td-text-color-placeholder);
  user-select: none;
  max-width: 280px;
}

.wiki-graph-status-card {
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-width: 100%;
  padding-top: 8px;
  border-top: 1px dashed var(--td-component-stroke);
  user-select: none;

  .status-card-header {
    display: flex;
    align-items: center;
    gap: 4px;
    font-size: var(--app-text-xs);
    line-height: 14px;
    color: var(--td-text-color-placeholder);

    .t-icon {
      font-size: var(--app-text-sm);
    }
  }

  .status-card-title {
    font-weight: 500;
  }

  .status-card-primary {
    font-size: var(--app-text-sm);
    line-height: 16px;
    color: var(--td-text-color-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .status-card-secondary {
    font-size: var(--app-text-xs);
    line-height: 14px;
    color: var(--td-text-color-secondary);
    overflow-wrap: anywhere;
  }
}

.wiki-drawer-neighbor-hint {
  font-size: var(--app-text-sm);
  line-height: 16px;
  color: var(--td-text-color-secondary);
  user-select: none;
}

.legend-action-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  flex-shrink: 0;
  font-size: var(--app-text-md);
  line-height: 1;
  color: var(--td-text-color-placeholder);
  transition: color var(--app-motion-fast);

  .t-icon {
    font-size: var(--app-text-md);
    line-height: 1;
  }
}

@keyframes node-active-pulse {
  0% {
    transform: scale(1);
    opacity: 0.8;
  }

  100% {
    transform: scale(1.6);
    opacity: 0;
  }
}

.node-active-ring {
  transform-origin: 0 0;
  animation: node-active-pulse 1.5s cubic-bezier(0.25, 0.46, 0.45, 0.94) infinite;
}

// ── 知识水位球：水面流动 ──
// 波形由 JS 逐帧推进相位（tickWaterFlow），这里刻意不用 CSS transform 动画：
// 那会把元素提升为合成层并绕过祖先的 SVG 裁剪，正是旧版「水流出球外」的原因。
// 缩放过小与「减少动态效果」的降级也在 JS 侧处理。

// ── 下一步推荐（抽屉内轻量列表） ──
.wiki-drawer-recommendations {
  border: 1px solid var(--td-component-border, #e7e7e7);
  border-radius: 8px;
  padding: 10px 12px;
  background: var(--td-bg-color-container, #fff);
}

.wiki-drawer-recommendations-title {
  font-size: 12px;
  color: var(--td-text-color-secondary, #999);
  margin-bottom: 8px;
}

.wiki-drawer-recommendations-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.wiki-recommendation-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 10px;
  border: none;
  border-radius: 6px;
  background: var(--td-bg-color-component, #f5f5f5);
  cursor: pointer;
  text-align: left;
  transition: background 0.15s ease;

  &:hover {
    background: #efe6c9; // 淡金，呼应边界涟漪
  }
}

.wiki-recommendation-rank {
  flex: none;
  width: 18px;
  height: 18px;
  line-height: 18px;
  text-align: center;
  border-radius: 50%;
  font-size: 12px;
  color: #fff;
  background: #d4af37;
}

.wiki-recommendation-title {
  font-size: 13px;
  color: var(--td-text-color-primary, #1a1a1a);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

// ── 个人知识画像弹窗 ──
.mp-loading {
  padding: 40px 0;
  text-align: center;
}

.mp-overview {
  display: flex;
  gap: 10px;
  margin-bottom: 12px;
}

.mp-card {
  flex: 1;
  text-align: center;
  padding: 12px 0;
  border-radius: 10px;
  background: var(--td-bg-color-container-hover, #f7f8fa);
  border: 1px solid var(--td-component-border, #e7e7e7);
}

.mp-card .mp-num {
  font-size: 24px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.mp-card .mp-lbl {
  font-size: 12px;
  color: var(--td-text-color-secondary, #666);
  margin-top: 2px;
}

.mp-mastered .mp-num { color: #a8700d; }
.mp-familiar .mp-num { color: #1f6b8a; }
.mp-touch .mp-num { color: #4f6b85; }
.mp-none .mp-num { color: #59636f; }

.mp-hint {
  font-size: 12px;
  color: var(--td-text-color-secondary, #666);
  line-height: 1.6;
  margin-bottom: 14px;
}

.mp-empty {
  text-align: center;
  color: var(--td-text-color-placeholder, #999);
  padding: 32px 0;
  font-size: 13px;
}

.mp-list {
  max-height: 320px;
  overflow-y: auto;
  border: 1px solid var(--td-component-border, #e7e7e7);
  border-radius: 8px;
}

.mp-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 60px 52px;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  font-size: 13px;
  border-bottom: 1px solid var(--td-component-stroke, #f0f0f0);

  &:last-child {
    border-bottom: none;
  }

  &:hover {
    background: var(--td-bg-color-container-hover, #f7f8fa);
  }
}

.mp-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.mp-tier {
  font-size: 12px;
  text-align: center;
  border-radius: 4px;
  padding: 1px 0;
}

.mp-tier-mastered { color: #a8700d; background: #fdf6e3; }
.mp-tier-familiar { color: #1f6b8a; background: #eaf4f9; }
.mp-tier-touch { color: #4f6b85; background: #eef3f7; }
.mp-tier-none { color: #59636f; background: #f2f3f5; }

.mp-level {
  text-align: right;
  color: var(--td-text-color-secondary, #666);
  font-variant-numeric: tabular-nums;
}

.mp-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 16px;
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

<style lang="less" src="@/components/css/wiki-graph-drawer.less"></style>
