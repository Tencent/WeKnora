import { computed, ref, shallowRef, watch, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { WikiGraphData } from '@/api/wiki'
import {
  buildGraphLayout, graphNodeRadius, stepGraphLayout, visibleGraphLabels, graphPointBounds,
  initialGraphViewport, graphClusterOutline, graphLandmarkTitle, graphDetailSlugs,
  graphDetailLevelForSlug, GRAPH_DETAIL_MAX,
  type GraphBounds, type GraphCluster, type LayoutPlacement,
} from './wikiGraphLayout'

interface CanvasOptions {
  graphData: Ref<WikiGraphData | null>
  graphMode: Ref<'overview' | 'ego'>
  graphCenter: Ref<string>
  graphDrawerVisible: Ref<boolean>
  openGraphDrawer: (slug: string) => void
  loadEgoGraph: (slug: string) => void
  loadBloomNeighbors: (slug: string) => void
}

interface GNode {
  x: number; y: number; vx: number; vy: number
  slug: string; title: string; type: string
  linkCount: number; pinned: boolean
  familiar: boolean
  labelWidth: number
}
interface GraphNodeElement {
  g: SVGGElement
  circle: SVGCircleElement
  text: SVGTextElement
  activeRing: SVGCircleElement
  node: GNode
}

// Color map for node types
const nodeColorMap: Record<string, string> = {
  summary: '#0052d9', entity: '#2ba471', concept: '#e37318',
  synthesis: '#0594fa', comparison: '#d54941', index: '#8c8c8c',
}
const graphEdgeColor = '#aeb5c0'
const graphEdgeWidth = '0.8'
const graphEdgeOpacity = '0.42'

// Incremental expansion preserves existing positions and the viewport.
interface RenderGraphOpts {
  preserveLayout?: boolean
}

// One controller per mounted graph. Data fetching and navigation stay in the view.
export function useWikiGraphCanvas({
  graphData, graphMode, graphCenter, graphDrawerVisible,
  openGraphDrawer, loadEgoGraph, loadBloomNeighbors,
}: CanvasOptions) {
  const { t } = useI18n()
  const graphRef = ref<HTMLElement | null>(null)
  const graphReady = ref(false)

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

  // Start with every fetched page. The user can reduce detail to landmarks or
  // their nearby pages. Ego hides the control and keeps every returned node.
  const graphDetailLevel = ref(GRAPH_DETAIL_MAX)

  const graphDetailClusters = shallowRef<GraphCluster[]>([])
  const graphDetailPlacements = shallowRef(new Map<string, LayoutPlacement>())
  const graphDetailCount = computed(() => graphDetailSlugs(
    graphDetailClusters.value, graphDetailPlacements.value, graphDetailLevel.value,
  ).size)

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

  let graphNodeElsRef: GraphNodeElement[] = []
  let graphEdgeElsRef: { line: SVGLineElement; source: string; target: string; bidir: boolean }[] = []
  let graphAdjacencyRef = new Map<string, Set<string>>()

  // The node elements are rebuilt for each render. Keep the original positions
  // for incremental layouts, but release the listeners and timers of the old SVG.
  let endDrag: (() => void) | undefined
  const clickTimers = new Set<ReturnType<typeof setTimeout>>()

  function stopInteractions() {
    disposeGraphPanZoom()
    disposeGraphPanZoom = () => {}
    endDrag?.()
    for (const timer of clickTimers) clearTimeout(timer)
    clickTimers.clear()
    if (graphHoverLeaveTimer) clearTimeout(graphHoverLeaveTimer)
    graphHoverLeaveTimer = null
    if (graphAnimFrame) cancelAnimationFrame(graphAnimFrame)
    graphAnimFrame = 0
    refreshGraphLabels = () => {}
    graphPanZoomRef = null
    graphSvg = null
  }

  function disposeCanvas() {
    stopInteractions()
    graphNodes = []
    graphNodeElsRef = []
    graphEdgeElsRef = []
    graphAdjacencyRef.clear()
    graphClusterEls = []
    graphContourEls = []
    graphSectionEls = []
    graphGroupFocusers.clear()
    graphHighlightState = null
    graphReady.value = false
  }

  function renderGraph(opts: RenderGraphOpts = {}) {
    const container = graphRef.value
    const data = graphData.value
    if (!container) return
    const previousViewport = opts.preserveLayout && graphPanZoomRef
      ? { scale: graphPanZoomRef.getScale(), ...graphPanZoomRef.getTranslate() } : undefined
    stopInteractions()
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
    const graph = showUnlinkedNodes.value ? data : {
      ...data, nodes: data.nodes.filter(n => !graphUnlinkedSlugs.value.has(n.slug)),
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
      circle.setAttribute('fill', nodeColorMap[n.type] || '#8c8c8c')
      circle.setAttribute('stroke', '#fff')
      circle.setAttribute('stroke-width', '1.5')
      circle.classList.add('node-circle')
      // circle.setAttribute('filter', 'url(#node-shadow)')
      circle.style.transition = 'r 0.2s, stroke-width 0.2s, opacity 0.2s'
      g.appendChild(circle)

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
      function cancelSingleClick() {
        if (!pendingSingleClick) return
        clearTimeout(pendingSingleClick)
        clickTimers.delete(pendingSingleClick)
        pendingSingleClick = null
      }
      g.addEventListener('click', (e) => {
        e.stopPropagation()

        if (e.shiftKey) {
          // Shift = Bloom. Skip the drawer entirely, skip selection — the
          // user's intent is "bring in the neighbors", not "read this page".
          // Center / isOverview cases are handled inside loadBloomNeighbors
          // (center no-ops, overview pivots to ego).
          cancelSingleClick()
          loadBloomNeighbors(n.slug)
          return
        }

        cancelSingleClick()
        pendingSingleClick = setTimeout(() => {
          if (pendingSingleClick) clickTimers.delete(pendingSingleClick)
          pendingSingleClick = null

          // Select and highlight
          graphSelectedSlug.value = n.slug
          applyHighlight(n.slug, adjacency, nodeEls, edgeEls)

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
        clickTimers.add(pendingSingleClick)
      })

      g.addEventListener('dblclick', (e) => {
        e.stopPropagation()
        cancelSingleClick()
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

    if (graphNodes.length) graphAnimFrame = requestAnimationFrame(tick)
    graphReady.value = true
    if (graphSelectedSlug.value && nodeMap.has(graphSelectedSlug.value)) {
      applyHighlight(graphSelectedSlug.value, adjacency, nodeEls, edgeEls)
    }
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
      endDrag?.()
      endDrag = onEnd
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
      endDrag = undefined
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
      if (state === 'primary') {
        if (previous?.nodes.get(node.slug) !== 'primary') {
          circle.setAttribute('r', String(r + 3))
          circle.setAttribute('stroke-width', '2.5')
        }
      } else if (previous?.nodes.get(node.slug) === 'primary') {
        circle.setAttribute('r', String(r))
        circle.setAttribute('stroke-width', '1.5')
      }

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
        const r = String(getRadius(element.node))
        element.circle.setAttribute('r', r)
        element.circle.setAttribute('stroke-width', '1.5')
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

  // Reveal the requested level before looking up the node. If it is outside
  // the current slice, the view can load an ego graph and try again.
  function focusNode(value: string): boolean {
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

    const node = graphNodes.find(n => n.slug === value)
    if (!node) return false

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
    return true
  }

  return {
    graphRef, graphReady, renderGraph, disposeCanvas, focusNode,
    graphSelectedSlug, graphHighlightSlug, graphDetailLevel, graphDetailCount,
    graphFocusGroup, graphGroupMenu, focusGraphGroup, exitGraphFocus, fitGraphToView,
    showArrows, toggleArrows, showUnlinkedNodes, graphUnlinkedSlugs, toggleUnlinkedNodes,
  }
}
