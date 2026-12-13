<template>
  <div v-if="active" class="wiki-graph">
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
        <slot name="recovery" />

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
      <slot name="issues" />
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
      </div>
      <div class="legend-divider"></div>
      <div class="legend-actions">
        <button v-if="graphUnlinkedSlugs.size > 0" type="button" class="legend-action graph-unlinked-toggle"
          :aria-pressed="showUnlinkedNodes" @click="toggleUnlinkedNodes">
          <span class="legend-action-icon"><t-icon :name="showUnlinkedNodes ? 'browse-off' : 'browse'" /></span>
          <span>{{ $t(showUnlinkedNodes ? 'knowledgeEditor.wikiBrowser.hideUnlinked' : 'knowledgeEditor.wikiBrowser.showUnlinked', { count: graphUnlinkedSlugs.size }) }}</span>
        </button>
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

    <WikiEmptyState v-if="!graphReady" class="wiki-reader-empty wiki-graph-empty"
      icon="chart-bubble" :loading="graphLoading"
      :description="graphLoading ? $t('knowledgeEditor.wikiBrowser.graphEmpty') :
        $t('knowledgeEditor.wikiBrowser.graphNoData')" />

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
        <WikiMarkdownBody :html="graphDrawerContent" :knowledge-base-id="knowledgeBaseId"
          @navigate="handleGraphSearchSelect" @preview-image="url => emit('preview-image', url)" />
      </template>
    </t-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { getWikiPage, getWikiGraph, searchWikiPages, type WikiGraphData, type WikiPage } from '@/api/wiki'
import WikiEmptyState from './WikiEmptyState.vue'
import WikiMarkdownBody from './WikiMarkdownBody.vue'
import { wikiPageTypeLabel } from './wikiPageTypes'
import { GRAPH_DETAIL_MAX } from './wikiGraphLayout'
import { useWikiGraphCanvas } from './useWikiGraphCanvas'

const props = defineProps<{
  active: boolean
  knowledgeBaseId: string
  renderMarkdown: (content: string) => string
}>()

const emit = defineEmits<{ 'preview-image': [url: string] }>()
const { t } = useI18n()
const route = useRoute()
const getTypeLabel = (type: string) => wikiPageTypeLabel(type, t)

const graphData = ref<WikiGraphData | null>(null)
const graphSearchValue = ref('')
const graphLoading = ref(false)
const graphDrawerVisible = ref(false)
const graphDrawerPage = ref<WikiPage | null>(null)

// Graph filtering
const graphFilterTypes = ref<Set<string>>(new Set(['summary', 'entity', 'concept', 'synthesis', 'comparison', 'index']))

// Graph slicing state. The backend caps an overview fetch at 500 nodes —
// tens-of-thousands-page wikis would otherwise crash the browser trying to
// render 100k SVG elements. `graphMode` tracks whether we're on the
// overview landing or drilled into an ego neighborhood so the UI can offer
// "back to overview" and show the truncation hint.
const graphMode = ref<'overview' | 'ego'>('overview')
const graphCenter = ref<string>('')

const {
  graphRef, graphReady, renderGraph, disposeCanvas, focusNode,
  graphSelectedSlug, graphHighlightSlug, graphDetailLevel, graphDetailCount,
  graphFocusGroup, graphGroupMenu, focusGraphGroup, exitGraphFocus, fitGraphToView,
  showArrows, toggleArrows, showUnlinkedNodes, graphUnlinkedSlugs, toggleUnlinkedNodes,
} = useWikiGraphCanvas({
  graphData, graphMode, graphCenter, graphDrawerVisible,
  openGraphDrawer, loadEgoGraph, loadBloomNeighbors,
})

// Search and type filters must survive an empty or failed render, otherwise
// the user has no way to leave that state.
const graphControlsVisible = computed(() => graphReady.value || (!graphLoading.value && graphData.value !== null))

const graphDetailMarks = computed<Record<number, string>>(() => ({
  0: t('knowledgeEditor.wikiBrowser.graphDetailOverview'),
  1: t('knowledgeEditor.wikiBrowser.graphDetailOneHop'),
  2: t('knowledgeEditor.wikiBrowser.graphDetailTwoHops'),
  [GRAPH_DETAIL_MAX]: t('knowledgeEditor.wikiBrowser.graphDetailAll'),
}))
const graphDetailLabel = computed(() => graphDetailMarks.value[graphDetailLevel.value])

const GRAPH_OVERVIEW_LIMIT = 500
const GRAPH_EGO_LIMIT = 500
const GRAPH_EGO_DEFAULT_DEPTH = 1

function getTypeTheme(type: string): string {
  const map: Record<string, string> = {
    summary: 'primary', entity: 'success', concept: 'warning',
    synthesis: 'primary', comparison: 'danger', index: 'default',
  }
  return map[type] || 'default'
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

// Rendered content for graph drawer
const graphDrawerContent = computed(() => {
  if (!graphDrawerPage.value) return ''
  return props.renderMarkdown(graphDrawerPage.value.content)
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
          returned: graphDetailCount.value,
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

async function openGraphDrawer(slug: string) {
  const session = viewSession
  try {
    const res = await getWikiPage(props.knowledgeBaseId, slug)
    if (session !== viewSession) return
    graphDrawerPage.value = (res as any).data || res as any
    graphDrawerVisible.value = true
  } catch (e) {
    console.error(`Failed to load page ${slug}:`, e)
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
  const session = viewSession
  graphLoading.value = true
  graphReady.value = false
  graphMode.value = 'overview'
  graphCenter.value = ''
  if (graphFilterSelectsNothing()) {
    // User has deselected every type — render an empty canvas without
    // hitting the backend.
    graphData.value = { nodes: [], edges: [], meta: { mode: 'overview', total: 0, returned: 0, truncated: false } }
    await nextTick()
    if (session !== viewSession) return
    renderGraph()
    if (session === viewSession) graphLoading.value = false
    return
  }
  try {
    const res = await getWikiGraph(props.knowledgeBaseId, {
      mode: 'overview',
      limit: GRAPH_OVERVIEW_LIMIT,
      types: graphFilterTypesToArray(),
    })
    if (session !== viewSession) return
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
    if (session !== viewSession) return
    renderGraph()
    if (route.query.slug && typeof route.query.slug === 'string') {
      graphSelectedSlug.value = null
      const slug = route.query.slug
      clearTimeout(routeTimer)
      routeTimer = setTimeout(() => {
        if (route.query.slug === slug) void handleGraphSearchSelect(slug)
      }, 300)
    }
  } catch (e) {
    console.error('Failed to load graph:', e)
  } finally {
    if (session === viewSession) graphLoading.value = false
  }
}

// loadEgoGraph fetches the neighborhood around a center slug and re-renders
// the canvas. Invoked when the user clicks "expand neighbors" in the drawer
// so they can drill into a page on a 4万+ wiki without ever having to
// download the full graph. Returning to the global top-N view is handled by
// loadGraph() again.
async function loadEgoGraph(slug: string, depth = GRAPH_EGO_DEFAULT_DEPTH) {
  const session = viewSession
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
    if (session !== viewSession) return
    renderGraph()
    if (session === viewSession) graphLoading.value = false
    return
  }
  try {
    const res = await getWikiGraph(props.knowledgeBaseId, {
      mode: 'ego',
      center: slug,
      depth,
      limit: GRAPH_EGO_LIMIT,
      types: graphFilterTypesToArray(),
    })
    if (session !== viewSession) return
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
    if (session !== viewSession) return
    renderGraph()
  } catch (e) {
    console.error(`Failed to load ego graph for ${slug}:`, e)
    // Keep showing the previous graph; the caller still opens the page.
    await nextTick()
    if (session !== viewSession) return
    renderGraph()
  } finally {
    if (session === viewSession) graphLoading.value = false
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
  const session = viewSession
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
    })
    if (session !== viewSession) return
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
    if (session !== viewSession) return
    renderGraph({ preserveLayout: true })
  } catch (e) {
    console.error(`Failed to bloom neighbors for ${anchorSlug}:`, e)
  } finally {
    if (session === viewSession) graphLoading.value = false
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
    } else if (n.familiar) {
      existing.familiar = true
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
  const session = viewSession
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
      while (session === viewSession && cursor < frontier.length) {
        const idx = cursor++
        const slug = frontier[idx]
        try {
          const res = await getWikiGraph(props.knowledgeBaseId, {
            mode: 'ego',
            center: slug,
            depth: GRAPH_EGO_DEFAULT_DEPTH,
            limit: GRAPH_EGO_LIMIT,
            types: graphFilterTypesToArray(),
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

    if (session !== viewSession) return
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
    if (session !== viewSession) return
    renderGraph({ preserveLayout: true })
  } finally {
    if (session === viewSession) graphLoading.value = false
  }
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
  const session = viewSession
  if (!focusNode(value)) {
    await loadEgoGraph(value)
    if (session !== viewSession) return
    focusNode(value)
  }
  // A page can still be readable when it is absent from the filtered graph.
  void openGraphDrawer(value)
  clearTimeout(clearSearchTimer)
  clearSearchTimer = setTimeout(() => { graphSearchValue.value = '' }, 300)
}

async function handleGraphSearchEnter(context: { inputValue: string }) {
  const session = viewSession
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
    if (session !== viewSession) return
    const pages: WikiPage[] = (res as any)?.data?.pages || (res as any)?.pages || []
    if (pages.length > 0) {
      handleGraphSearchSelect(pages[0].slug)
    }
  } catch (e) {
    console.error('Wiki search failed on enter:', e)
  }
}

// Keep legend preferences across tab switches. The SVG and its window
// listeners only live while the graph tab is visible.
let viewSession = 0
let routeTimer: ReturnType<typeof setTimeout> | undefined
let clearSearchTimer: ReturnType<typeof setTimeout> | undefined
watch(() => props.active, (active, _, onCleanup) => {
  if (!active) return
  onCleanup(() => {
    viewSession++
    graphSearchSeq++
    if (graphSearchDebounce) clearTimeout(graphSearchDebounce)
    clearTimeout(routeTimer)
    clearTimeout(clearSearchTimer)
    graphSearchLoading.value = false
    graphLoading.value = false
    graphSearchValue.value = ''
    disposeCanvas()
  })
  void loadGraph()
}, { immediate: true, flush: 'post' })

defineExpose({ reload: loadGraph, selectPage: handleGraphSearchSelect })
</script>

<style scoped lang="less" src="./wikiGraphView.less"></style>
<style lang="less" src="@/components/css/wiki-graph-drawer.less"></style>
