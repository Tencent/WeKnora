<template>
  <aside v-if="active" class="wiki-sidebar">
    <div class="wiki-sidebar-header">
      <slot />
      <t-input v-model="searchQuery" :placeholder="$t('knowledgeEditor.wikiBrowser.searchPlaceholder')" clearable
        @enter="search(searchQuery, true)">
        <template #prefixIcon><t-icon name="search" /></template>
      </t-input>
    </div>

    <div class="wiki-page-list" ref="pageListRef">
      <!-- Search mode: flat list of hits, no group chrome. Clearing
           the search snaps back to the bucketed view below. -->
      <template v-if="searchResults !== null">
        <div v-for="page in searchResults" :key="page.id"
          :class="['wiki-page-item', { active: selectedPageId === page.id }]" @click="emit('select', page)">
          <div class="wiki-page-item-title">{{ page.title }}</div>
          <div class="wiki-page-item-summary">{{ page.summary }}</div>
          <div class="wiki-page-item-meta">
            <span>{{ formatDate(page.updated_at) }}</span>
          </div>
        </div>
        <WikiEmptyState v-if="searchResults.length === 0 && !loading && !searchLoading"
          :description="$t('knowledgeEditor.wikiBrowser.searchNoResults') || '没有找到匹配的页面'" />
      </template>

      <template v-else>
        <!-- Index overview (pinned at top). Rendered lazily from a
             structured API response — never loads the full directory
             as markdown. -->
        <div v-if="indexAvailable" :class="['wiki-nav-item', { active: indexActive }]"
          @click="emit('open-index')">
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
                  :aria-label="$t('knowledgeEditor.wikiBrowser.newPageBtn')" @click.stop="emit('create-page')">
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
                  :class="['wiki-page-item', 'wiki-page-item--tree', { active: selectedPageId === item.page.id }]"
                  :style="{ '--wiki-tree-depth': item.depth }" :title="item.page.title" draggable="true"
                  @click="emit('select', item.page)" @dragstart="onPageDragStart($event, item.page)"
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
              <div :class="['wiki-page-item', 'wiki-page-item--list', { active: selectedPageId === item.id }]"
                @click="emit('select', item)">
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
        <WikiEmptyState v-if="!hasContentPages && !loading && !searchLoading" icon="file-unknown" icon-size="36px"
          :title="$t('knowledgeEditor.wikiBrowser.emptyTitle')"
          :description="$t('knowledgeEditor.wikiBrowser.emptyDesc')" />
      </template>
    </div>
  </aside>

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
</template>

<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, toRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { RecycleScroller } from 'vue-virtual-scroller'
import {
  listWikiPages, listWikiFolders, createWikiFolder, updateWikiFolder, deleteWikiFolder,
  moveWikiPage, searchWikiPages, type WikiPage, type WikiFolderNode, type WikiStats,
} from '@/api/wiki'
import WikiEmptyState from './WikiEmptyState.vue'
import WikiFolderActions from './WikiFolderActions.vue'
import { expandedWikiDirectoryPaths, expandWikiDirectoryPath } from './wikiDirectoryState'
import { formatDate, getPageIcon, wikiPageTypeLabel } from './wikiPageTypes'
import { useWikiPageSearch } from './useWikiPageSearch'

const props = defineProps<{
  knowledgeBaseId: string
  active: boolean
  canEdit?: boolean
  stats: WikiStats | null
  selectedPageId?: string
  indexActive: boolean
  indexAvailable: boolean
}>()
const emit = defineEmits<{
  select: [page: WikiPage]
  'open-index': []
  'create-page': []
}>()

const { t } = useI18n()
const stats = toRef(props, 'stats')
const getTypeLabel = (type: string) => wikiPageTypeLabel(type, t)
const loading = ref(true)
const pages = ref<WikiPage[]>([])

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

// Search results overlay the paged directory without resetting its scroll state.
const searchQuery = ref('')
const { results: searchResults, loading: searchLoading, search, reset: resetSearch } = useWikiPageSearch(
  query => searchWikiPages(props.knowledgeBaseId, query), 300,
)
watch(searchQuery, query => search(query), { flush: 'sync' })
watch(searchResults, hits => {
  if (!hits) return
  // Make search hits available to the reader's fallback link titles.
  const seen = new Set(pages.value.map(page => page.id))
  for (const hit of hits) {
    if (!seen.has(hit.id)) pages.value.push(hit)
  }
})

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
// horizontal tab bar: only non-empty types survive, in tab order with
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

// Load the first tree page in each tab. The flat view fetches only its active tab.
async function reload() {
  // A mutation can also change which pages match the current filter.
  resetSearch()
  if (searchQuery.value.trim()) search(searchQuery.value, true)
  loading.value = true
  try {
    for (const tab of CONTENT_TABS) ensureBucket(tab)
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
  } finally {
    loading.value = false
  }
}

// updateSidebarPageTitle patches the already-loaded sidebar entries in place
// after a rename so the tree reflects the edit without a full reload.
function updateSidebarPageTitle(slug: string, title: string) {
  for (const p of searchResults.value ?? []) {
    if (p.slug === slug) p.title = title
  }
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

onUnmounted(() => {
  if (groupSentinelObserver) {
    groupSentinelObserver.disconnect()
    groupSentinelObserver = null
  }
  if (loadMoreObserver) {
    loadMoreObserver.disconnect()
    loadMoreObserver = null
  }
})

defineExpose({ reload, hasContentPages, pages, updatePageTitle: updateSidebarPageTitle })
</script>

<style scoped lang="less" src="./wikiSidebar.less"></style>
