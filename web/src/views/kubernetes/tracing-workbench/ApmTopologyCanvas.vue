<template>
  <div
    ref="viewportEl"
    class="topology-cockpit"
    :class="[`is-${theme}`, { 'is-panning': isPanning, 'is-fullscreen': fullscreen }]"
    @wheel.prevent="onWheel"
    @pointerdown="onStagePointerDown"
  >
    <!-- Floating HUD Controls -->
    <div class="cockpit-hud-top" aria-label="拓扑画布控制" @pointerdown.stop>
      <div class="hud-pill-bar">
        <button type="button" class="hud-btn" aria-label="放大拓扑图" title="放大" @click="zoomBy(1.2)">＋</button>
        <span class="hud-zoom-readout">{{ Math.round(scale * 100) }}%</span>
        <button type="button" class="hud-btn" aria-label="缩小拓扑图" title="缩小" @click="zoomBy(0.84)">−</button>
        <span class="hud-sep" aria-hidden="true" />
        <button type="button" class="hud-btn is-text" @click="fitToViewport">适应</button>
        <button v-if="hasDragOverrides" type="button" class="hud-btn is-text" @click="resetPositions">复位节点</button>
      </div>
    </div>

    <!-- Interactive Pan/Zoom Stage -->
    <div
      class="cockpit-world"
      :style="{
        width: `${graph.width}px`,
        height: `${graph.height}px`,
        transform: `translate3d(${panX}px, ${panY}px, 0) scale(${scale})`
      }"
    >
      <!-- SVG Swimlanes, Bezier Curves, Flow Particles & Edge Badges -->
      <svg
        class="cockpit-svg"
        role="img"
        aria-label="服务调用关系图"
        :width="graph.width"
        :height="graph.height"
        :viewBox="`0 0 ${graph.width} ${graph.height}`"
      >
        <defs>
          <marker id="topo-arrow-healthy" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
            <path d="M 0 1.5 L 9 5 L 0 8.5 z" :fill="theme === 'dark' ? '#38bdf8' : '#2563eb'" />
          </marker>
          <marker id="topo-arrow-slow" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.8" markerHeight="6.8" orient="auto-start-reverse">
            <path d="M 0 1.5 L 9 5 L 0 8.5 z" fill="#f59e0b" />
          </marker>
          <marker id="topo-arrow-error" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7.2" markerHeight="7.2" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9.5 5 L 0 8.8 z" fill="#f43f5e" />
          </marker>
          <marker id="topo-arrow-selected" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7.5" markerHeight="7.5" orient="auto-start-reverse">
            <path d="M 0 1.2 L 9.5 5 L 0 8.8 z" fill="#facc15" />
          </marker>
          <filter id="topo-glow-error" x="-30%" y="-30%" width="160%" height="160%">
            <feGaussianBlur stdDeviation="3.2" result="blur" />
            <feMerge>
              <feMergeNode in="blur" />
              <feMergeNode in="SourceGraphic" />
            </feMerge>
          </filter>
          <filter id="topo-glow-cyan" x="-25%" y="-25%" width="150%" height="150%">
            <feGaussianBlur stdDeviation="2.2" result="blur" />
            <feMerge>
              <feMergeNode in="blur" />
              <feMergeNode in="SourceGraphic" />
            </feMerge>
          </filter>
        </defs>

        <!-- Architectural Swimlanes (Layered Mode) -->
        <g v-if="graph.swimlanes.length" class="swimlane-layer">
          <g v-for="lane in graph.swimlanes" :key="lane.index" :class="{ 'is-external-lane': lane.external }">
            <rect
              :x="lane.x"
              :y="20"
              :width="lane.width"
              :height="graph.height - 40"
              rx="14"
              class="swimlane-box"
            />
            <text :x="lane.x + lane.width / 2" :y="44" text-anchor="middle" class="swimlane-title">
              {{ lane.title }}
            </text>
          </g>
        </g>

        <!-- Radial Orbital Rings (Radial Mode) -->
        <g v-else class="orbital-layer">
          <ellipse
            :cx="graph.width / 2"
            :cy="graph.height / 2"
            :rx="Math.min(340, graph.width * 0.31)"
            :ry="Math.min(210, graph.height * 0.35)"
            class="orbital-ring"
          />
          <ellipse
            :cx="graph.width / 2"
            :cy="graph.height / 2"
            :rx="Math.min(520, graph.width * 0.45)"
            :ry="Math.min(290, graph.height * 0.45)"
            class="orbital-ring is-outer"
          />
        </g>

        <!-- Same-Host External Middleware Cluster Containers (Layered Mode) -->
        <g v-if="graph.hostGroups.length" class="host-groups-layer">
          <g
            v-for="group in graph.hostGroups"
            :key="`${group.hostKey}-${group.x}-${group.y}`"
            class="host-group-box"
            :class="{
              'is-managed-host': group.managed,
              'is-offline-host': !group.online,
              'is-blast-active': blastRadiusHost && blastRadiusHost === group.hostKey,
              'is-dimmed': Boolean(blastRadiusHost && blastRadiusHost !== group.hostKey)
            }"
            data-testid="topology-host-group"
            @pointerdown.stop
            @click.stop="emit('selectHostGroup', group.hostKey)"
          >
            <rect
              :x="group.x"
              :y="group.y"
              :width="group.width"
              :height="group.height"
              rx="11"
              class="host-group-rect"
            />
            <rect
              :x="group.x + 8"
              :y="group.y + 5"
              :width="group.width - 16"
              height="18"
              rx="5"
              class="host-group-header-bg"
            />
            <text :x="group.x + 14" :y="group.y + 17.5" class="host-group-label">
              {{ hostGroupHeaderText(group) }}
            </text>
          </g>
        </g>

        <!-- Directed Edges & Animated Traffic Particles -->
        <g class="edges-layer">
          <g
            v-for="edge in graph.edges"
            :key="edge.id"
            class="edge-group"
            :class="[
              `is-${edge.health}`,
              {
                'is-external-edge': edge.externalTarget,
                'is-messaging-edge': edge.asyncMessaging,
                'is-infra-simplified': isEdgeInfraSimplified(edge),
                'is-blast-edge': Boolean(blastRadius?.impactedEdgeIds.has(edge.id)),
                'is-selected': selectedEdgeId === edge.id,
                'is-highlighted': isEdgeHighlighted(edge),
                'is-dimmed': isEdgeDimmed(edge)
              }
            ]"
            @mouseenter="hoveredEdgeId = edge.id"
            @mouseleave="hoveredEdgeId = ''"
            @pointerdown.stop
            @click.stop="emit('selectEdge', edge)"
          >
            <!-- Wide transparent hit area for effortless clicking -->
            <path :d="edge.path" class="edge-hit-path" />

            <!-- Soft outer halo on error / selected edges -->
            <path
              v-if="edge.health === 'error' || selectedEdgeId === edge.id"
              :d="edge.path"
              class="edge-halo-path"
              :style="{ strokeWidth: `${edge.strokeWidth + 4}px` }"
            />

            <!-- Main flow curve -->
            <path
              :id="`edge-path-${safeDomId(edge.id)}`"
              :d="edge.path"
              class="edge-main-path"
              :style="{ strokeWidth: `${selectedEdgeId === edge.id ? edge.strokeWidth + 1.1 : edge.strokeWidth}px` }"
              :marker-end="edgeMarker(edge)"
            />

            <!-- Animated luminous flow particles -->
            <template v-if="particles && !isEdgeDimmed(edge) && !isEdgeInfraSimplified(edge)">
              <circle
                v-for="pIdx in edge.particleCount"
                :key="pIdx"
                :r="edge.health === 'error' ? 3.4 : 2.6"
                class="edge-particle"
              >
                <animateMotion
                  :dur="`${edge.particleDurationSec}s`"
                  :begin="`-${((pIdx - 1) * (edge.particleDurationSec / edge.particleCount)).toFixed(2)}s`"
                  repeatCount="indefinite"
                  :path="edge.path"
                />
              </circle>
            </template>

            <!-- Edge inline telemetry badge (shown on error, slow, hovered, or selected edge) -->
            <g
              v-if="shouldShowEdgeBadge(edge)"
              :transform="`translate(${edge.labelX.toFixed(1)}, ${edge.labelY.toFixed(1)})`"
              class="edge-badge-group"
            >
              <rect
                :x="-edgeBadgeWidth(edge) / 2"
                y="-10"
                :width="edgeBadgeWidth(edge)"
                height="20"
                rx="10"
                class="edge-badge-bg"
              />
              <text x="0" y="3.5" text-anchor="middle" class="edge-badge-text">
                {{ activeEdgeBadgeText(edge) }}
              </text>
            </g>
          </g>
        </g>
      </svg>

      <!-- Rich Telemetry Node Cards -->
      <div class="nodes-layer">
        <div
          v-for="node in graph.nodes"
          :key="node.id"
          class="topo-node-card"
          :class="[
            `is-${node.health}`,
            `role-${node.role}`,
            {
              'is-focused': focus === node.id,
              'is-selected': selectedNodeId === node.id,
              'is-blast-origin': Boolean(blastRadius?.middlewareNodeIds.has(node.id)),
              'is-blast-impacted': Boolean(blastRadius && !blastRadius.middlewareNodeIds.has(node.id) && blastRadius.allNodeIds.has(node.id)),
              'is-highlighted': isNodeHighlighted(node),
              'is-dimmed': isNodeDimmed(node)
            }
          ]"
          :style="{
            width: `${NODE_CARD_WIDTH}px`,
            height: `${NODE_CARD_HEIGHT}px`,
            transform: `translate3d(${(node.x - NODE_CARD_WIDTH / 2).toFixed(1)}px, ${(node.y - NODE_CARD_HEIGHT / 2).toFixed(1)}px, 0)`
          }"
          role="group"
          :aria-label="`服务节点 ${node.displayName}`"
          @mouseenter="hoveredNodeId = node.id"
          @mouseleave="hoveredNodeId = ''"
          @pointerdown.stop="onNodePointerDown($event, node)"
          @dblclick.stop="emit('focus', node.id)"
        >
          <!-- Health / Apdex Ring + Service Role Glyph -->
          <div class="node-ring-box" :title="nodeHealthTitle(node)">
            <svg width="34" height="34" viewBox="0 0 34 34" aria-hidden="true">
              <circle cx="17" cy="17" r="14" class="ring-track" />
              <circle
                cx="17"
                cy="17"
                r="14"
                class="ring-progress"
                :stroke-dasharray="`${ringDash(node)} 88`"
                transform="rotate(-90 17 17)"
              />
            </svg>
            <span class="node-role-glyph" aria-hidden="true">{{ roleGlyph(node) }}</span>
          </div>

          <!-- Service Identity & Live RED Micro-Telemetry -->
          <div class="node-body">
            <div class="node-title-line">
              <span
                class="topo-service-title"
                :class="{ 'is-mono-addr': node.external && !node.alias }"
                :title="nodeFullTooltip(node)"
              >{{ node.cardPrimaryTitle }}</span>
              <span
                v-if="node.portBadge"
                class="node-port-pill"
                :title="node.endpoint || node.displayName"
              >{{ node.portBadge }}</span>
            </div>
            <div class="node-sub-line">
              <span class="node-role-chip" :class="{ 'is-external-chip': node.external }">{{ node.roleLabel }}</span>
              <span
                v-if="node.subtitleAddr"
                class="node-sub-addr"
                :title="node.resolvedIp || node.host"
              >{{ node.subtitleAddr }}</span>
              <span
                v-if="node.external && (node.linkedHost || node.linkedDatabases.length || node.linkedMonitors.length)"
                class="node-managed-tag"
                title="已自动匹配平台纳管资产"
              >已纳管</span>
              <span v-else-if="node.external" class="node-ext-tag">集群外</span>
              <span
                v-if="node.external && node.inDegree >= 2 && !node.subtitleAddr"
                class="node-fanin-tag"
                :title="`${node.inDegree} 个上游服务调用`"
              >{{ node.inDegree }}方</span>
              <span v-if="focus === node.id" class="node-focus-tag">当前聚焦</span>
            </div>
            <div class="node-metrics-line">
              <span class="metric-rpm">{{ compactRpm(node.rpm) }} <small>RPM</small></span>
              <span class="metric-dot" aria-hidden="true">·</span>
              <span v-if="node.errorRate > 0" class="metric-err">{{ formatRate(node.errorRate) }}% 异常</span>
              <span v-else-if="node.p95Ms != null" :class="{ 'metric-slow': node.p95Ms >= 500 }">
                P95 {{ Math.round(node.p95Ms) }}ms
              </span>
              <span v-else-if="node.avgMs != null" :class="{ 'metric-slow': node.avgMs >= 250 }">
                {{ Math.round(node.avgMs) }}ms
              </span>
              <span v-else class="metric-ok">正常</span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Bottom Legend & Gesture Hint Bar -->
    <div class="cockpit-hud-bottom" @pointerdown.stop>
      <div class="legend-items">
        <span class="legend-item"><i class="legend-line is-healthy" />正常流向</span>
        <span class="legend-item"><i class="legend-line is-slow" />慢调用 (P95≥500ms)</span>
        <span class="legend-item"><i class="legend-line is-error" />报错脉冲</span>
        <span class="legend-item"><i class="legend-chip-external" />集群外中间件</span>
        <span class="legend-item"><i class="legend-ring-gold" />当前选中 / 聚焦</span>
      </div>
      <span class="gesture-hint">单击节点或连线检视 · 双击节点聚焦邻域 · 拖拽可微调位置</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import type { ApmTopologyEdge, ApmTopologyNode } from '@/api/kubernetesApm'
import { metric } from './apmPresentation'
import {
  NODE_CARD_HEIGHT,
  NODE_CARD_WIDTH,
  buildTopologyGraphModel,
  computeHostBlastRadius,
  type PositionedTopologyEdge,
  type PositionedTopologyNode,
  type TopologyHostGroup,
  type TopologyLayoutMode
} from './apmTopologyGraph'

const props = withDefaults(
  defineProps<{
    edges: ApmTopologyEdge[]
    allEdges?: ApmTopologyEdge[]
    nodes?: ApmTopologyNode[]
    namespace?: string
    focus: string
    theme?: 'dark' | 'light'
    layoutMode?: TopologyLayoutMode
    particles?: boolean
    spotlightAnomaly?: boolean
    simplifyInfraEdges?: boolean
    blastRadiusHost?: string
    selectedNodeId?: string
    selectedEdgeId?: string
    highlightTableEdgeId?: string
    fullscreen?: boolean
  }>(),
  {
    allEdges: () => [],
    nodes: () => [],
    namespace: '',
    theme: 'dark',
    layoutMode: 'layered',
    particles: true,
    spotlightAnomaly: false,
    simplifyInfraEdges: false,
    blastRadiusHost: '',
    selectedNodeId: '',
    selectedEdgeId: '',
    highlightTableEdgeId: '',
    fullscreen: false
  }
)

const emit = defineEmits<{
  focus: [id: string]
  selectNode: [node: PositionedTopologyNode]
  selectEdge: [edge: PositionedTopologyEdge]
  selectHostGroup: [hostKey: string]
  clearSelection: []
}>()

const viewportEl = ref<HTMLElement>()
const scale = ref(1)
const panX = ref(0)
const panY = ref(0)
const isPanning = ref(false)
const hoveredNodeId = ref('')
const hoveredEdgeId = ref('')
const nodeOverrides = reactive<Record<string, { x: number; y: number }>>({})

const hasDragOverrides = computed(() => Object.keys(nodeOverrides).length > 0)

const graph = computed(() =>
  buildTopologyGraphModel({
    edges: props.edges,
    allEdges: props.allEdges,
    rawNodes: props.nodes,
    currentNamespace: props.namespace || '',
    focusId: props.focus,
    layoutMode: props.layoutMode,
    nodeOverrides
  })
)

const nodeByIdMap = computed(() => new Map(graph.value.nodes.map(n => [n.id, n])))
const blastRadius = computed(() =>
  props.blastRadiusHost ? computeHostBlastRadius(graph.value, props.blastRadiusHost) : null
)

// Active adjacency computation for hover / selection / anomaly spotlight
const activeNodeFocusId = computed(() => hoveredNodeId.value || props.selectedNodeId)
const activeEdgeFocusId = computed(() => hoveredEdgeId.value || props.highlightTableEdgeId || props.selectedEdgeId)

const adjacentSet = computed(() => {
  const nodes = new Set<string>()
  const edges = new Set<string>()
  if (activeEdgeFocusId.value) {
    const targetEdge = graph.value.edges.find(e => e.id === activeEdgeFocusId.value)
    if (targetEdge) {
      edges.add(targetEdge.id)
      nodes.add(targetEdge.sourceId)
      nodes.add(targetEdge.targetId)
    }
    return { active: nodes.size > 0, nodes, edges }
  }
  if (activeNodeFocusId.value) {
    const nid = activeNodeFocusId.value
    nodes.add(nid)
    for (const e of graph.value.edges) {
      if (e.sourceId === nid || e.targetId === nid) {
        edges.add(e.id)
        nodes.add(e.sourceId)
        nodes.add(e.targetId)
      }
    }
    return { active: true, nodes, edges }
  }
  return { active: false, nodes, edges }
})

const isNodeHighlighted = (node: PositionedTopologyNode) => {
  if (adjacentSet.value.active) return adjacentSet.value.nodes.has(node.id)
  if (blastRadius.value) return blastRadius.value.allNodeIds.has(node.id)
  if (props.spotlightAnomaly) return node.inSpotlight
  return false
}

const isNodeDimmed = (node: PositionedTopologyNode) => {
  if (adjacentSet.value.active) return !adjacentSet.value.nodes.has(node.id)
  if (blastRadius.value) return !blastRadius.value.allNodeIds.has(node.id)
  if (props.spotlightAnomaly && (graph.value.stats.errorEdgeCount > 0 || graph.value.stats.slowEdgeCount > 0)) {
    return !node.inSpotlight
  }
  return false
}

const isEdgeHighlighted = (edge: PositionedTopologyEdge) => {
  if (adjacentSet.value.active) return adjacentSet.value.edges.has(edge.id)
  if (blastRadius.value) return blastRadius.value.impactedEdgeIds.has(edge.id)
  if (props.spotlightAnomaly) return edge.inSpotlight
  return false
}

const isEdgeDimmed = (edge: PositionedTopologyEdge) => {
  if (adjacentSet.value.active) return !adjacentSet.value.edges.has(edge.id)
  if (blastRadius.value) return !blastRadius.value.impactedEdgeIds.has(edge.id)
  if (props.spotlightAnomaly && (graph.value.stats.errorEdgeCount > 0 || graph.value.stats.slowEdgeCount > 0)) {
    return !edge.inSpotlight
  }
  return false
}

const isEdgeInfraSimplified = (edge: PositionedTopologyEdge) => {
  if (!props.simplifyInfraEdges) return false
  if (adjacentSet.value.active || blastRadius.value) return false
  if (!edge.externalTarget || edge.health !== 'healthy') return false
  const target = nodeByIdMap.value.get(edge.targetId)
  return (target?.inDegree ?? 0) >= 3
}

const hostGroupHeaderText = (group: TopologyHostGroup) => {
  const ip = group.hostIp
  if (group.managed && group.cpuUsage != null && group.memoryUsage != null) {
    return `🖥 ${ip} · CPU ${group.cpuUsage.toFixed(0)}% · 内存 ${group.memoryUsage.toFixed(0)}%`
  }
  return `🖥 宿主机 ${ip} (${group.nodeIds.length} 项)`
}

const nodeFullTooltip = (node: PositionedTopologyNode) => {
  const parts = [node.displayName]
  if (node.endpoint && !node.displayName.includes(node.endpoint)) parts.push(`端点: ${node.endpoint}`)
  if (node.resolvedIp && node.resolvedIp !== node.host) parts.push(`反代目标 IP: ${node.resolvedIp}`)
  if (node.remark) parts.push(`备注: ${node.remark}`)
  return parts.join(' | ')
}

const edgeMarker = (edge: PositionedTopologyEdge) => {
  if (props.selectedEdgeId === edge.id) return 'url(#topo-arrow-selected)'
  if (edge.health === 'error') return 'url(#topo-arrow-error)'
  if (edge.health === 'slow') return 'url(#topo-arrow-slow)'
  return 'url(#topo-arrow-healthy)'
}

const shouldShowEdgeBadge = (edge: PositionedTopologyEdge) => {
  if (isEdgeDimmed(edge)) return false
  if (props.selectedEdgeId === edge.id || hoveredEdgeId.value === edge.id || props.highlightTableEdgeId === edge.id) {
    return true
  }
  return Boolean(edge.badgeText)
}

const activeEdgeBadgeText = (edge: PositionedTopologyEdge) => {
  if (props.selectedEdgeId === edge.id || hoveredEdgeId.value === edge.id || props.highlightTableEdgeId === edge.id) {
    const lat = edge.p95Ms != null ? `P95 ${Math.round(edge.p95Ms)}ms` : edge.avgMs != null ? `${metric(edge.avgMs)}ms` : ''
    const err = edge.failedRequests > 0 ? ` · ${formatRate(edge.errorRate)}%失败` : ''
    return `${compactRpm(edge.rpm)} RPM${lat ? ` · ${lat}` : ''}${err}`
  }
  return edge.badgeText
}

const edgeBadgeWidth = (edge: PositionedTopologyEdge) => {
  const txt = activeEdgeBadgeText(edge)
  return Math.max(58, txt.length * 7.2 + 16)
}

const safeDomId = (raw: string) => raw.replace(/[^a-zA-Z0-9_-]/g, '_')

const roleGlyph = (node: Pick<PositionedTopologyNode, 'role' | 'roleLabel' | 'middlewareType'>) => {
  if (node.role === 'external') {
    if (node.middlewareType === 'redis') return '⚡'
    if (['rabbitmq', 'kafka', 'rocketmq', 'activemq'].includes(node.middlewareType)) return '📨'
    if (['elasticsearch', 'opensearch'].includes(node.middlewareType)) return '🔎'
    if (node.middlewareType === 'minio') return '📦'
    if (node.middlewareType === 'http') return '🔗'
    return '🛢'
  }
  if (node.roleLabel === '任务调度') return '⏱'
  if (node.role === 'entry') return '🌐'
  if (node.role === 'gateway') return '⚡'
  if (node.roleLabel === '认证鉴权') return '🛡'
  if (node.role === 'infra') return '🗄'
  return '◈'
}

const ringDash = (node: PositionedTopologyNode) => {
  const score = node.apdex != null ? node.apdex : Math.max(0.15, (100 - Math.min(100, node.errorRate)) / 100)
  return Math.round(Math.max(12, Math.min(88, score * 88)))
}

const nodeHealthTitle = (node: PositionedTopologyNode) => {
  const apdexStr = node.apdex != null ? ` · Apdex ${node.apdex.toFixed(2)}` : ''
  return `${node.displayName} (${node.roleLabel})${apdexStr}`
}

const compactRpm = (val: number) => {
  if (!Number.isFinite(val) || val <= 0) return '0'
  if (val >= 1000) return `${(val / 1000).toFixed(1)}k`
  if (val >= 100) return Math.round(val).toString()
  return val.toFixed(1)
}

const formatRate = (val: number) => (val >= 10 ? val.toFixed(0) : val.toFixed(1))

// Viewport fit, zoom & pan
function fitToViewport() {
  const el = viewportEl.value
  if (!el) return
  const vw = el.clientWidth || 960
  const vh = el.clientHeight || 520
  const gw = graph.value.width
  const gh = graph.value.height
  const pad = 28
  const nextScale = Math.min(1.12, Math.max(0.38, Math.min((vw - pad * 2) / gw, (vh - pad * 2 - 26) / gh)))
  scale.value = Number(nextScale.toFixed(3))
  panX.value = Math.round((vw - gw * scale.value) / 2)
  panY.value = Math.round((vh - gh * scale.value) / 2)
}

function zoomBy(factor: number, originX?: number, originY?: number) {
  const el = viewportEl.value
  const prev = scale.value
  const next = Math.min(2.6, Math.max(0.32, Number((prev * factor).toFixed(3))))
  if (next === prev) return
  const rect = el?.getBoundingClientRect()
  const cx = originX ?? (rect ? rect.width / 2 : 480)
  const cy = originY ?? (rect ? rect.height / 2 : 260)
  panX.value = Math.round(cx - ((cx - panX.value) / prev) * next)
  panY.value = Math.round(cy - ((cy - panY.value) / prev) * next)
  scale.value = next
}

function onWheel(event: WheelEvent) {
  const el = viewportEl.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  const ox = event.clientX - rect.left
  const oy = event.clientY - rect.top
  zoomBy(event.deltaY < 0 ? 1.12 : 0.89, ox, oy)
}

let activeCleanups: Array<() => void> = []
const clearDragListeners = () => {
  activeCleanups.splice(0).forEach(fn => fn())
}

function onStagePointerDown(event: PointerEvent) {
  if (event.button !== 0) return
  clearDragListeners()
  const startX = event.clientX
  const startY = event.clientY
  const origPanX = panX.value
  const origPanY = panY.value
  let moved = false
  isPanning.value = true

  const onMove = (e: PointerEvent) => {
    const dx = e.clientX - startX
    const dy = e.clientY - startY
    if (Math.abs(dx) > 3 || Math.abs(dy) > 3) moved = true
    panX.value = origPanX + dx
    panY.value = origPanY + dy
  }
  const onUp = () => {
    isPanning.value = false
    clearDragListeners()
    if (!moved) emit('clearSelection')
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp)
  activeCleanups.push(() => {
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
  })
}

function onNodePointerDown(event: PointerEvent, node: PositionedTopologyNode) {
  if (event.button !== 0) return
  clearDragListeners()
  const startX = event.clientX
  const startY = event.clientY
  const origX = node.x
  const origY = node.y
  let dragged = false

  const onMove = (e: PointerEvent) => {
    const dx = (e.clientX - startX) / scale.value
    const dy = (e.clientY - startY) / scale.value
    if (Math.abs(e.clientX - startX) > 4 || Math.abs(e.clientY - startY) > 4) {
      dragged = true
    }
    if (dragged) {
      nodeOverrides[node.id] = {
        x: Math.max(NODE_CARD_WIDTH / 2 + 16, Math.min(graph.value.width - NODE_CARD_WIDTH / 2 - 16, origX + dx)),
        y: Math.max(NODE_CARD_HEIGHT / 2 + 32, Math.min(graph.value.height - NODE_CARD_HEIGHT / 2 - 20, origY + dy))
      }
    }
  }
  const onUp = () => {
    clearDragListeners()
    if (!dragged) {
      emit('selectNode', node)
    }
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp)
  activeCleanups.push(() => {
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
  })
}

function resetPositions() {
  for (const key of Object.keys(nodeOverrides)) {
    delete nodeOverrides[key]
  }
  nextTick(fitToViewport)
}

function centerOnNode(nodeId: string) {
  const target = graph.value.nodes.find(n => n.id === nodeId)
  const el = viewportEl.value
  if (!target || !el) return
  const vw = el.clientWidth || 960
  const vh = el.clientHeight || 520
  panX.value = Math.round(vw / 2 - target.x * scale.value)
  panY.value = Math.round(vh / 2 - target.y * scale.value)
}

defineExpose({ fitToViewport, centerOnNode, resetPositions })

let resizeObserver: ResizeObserver | undefined
onMounted(() => {
  nextTick(fitToViewport)
  if (typeof ResizeObserver !== 'undefined' && viewportEl.value) {
    resizeObserver = new ResizeObserver(() => {
      fitToViewport()
    })
    resizeObserver.observe(viewportEl.value)
  }
})

watch(
  () => [props.edges.length, props.layoutMode, props.focus, props.fullscreen],
  () => {
    for (const key of Object.keys(nodeOverrides)) {
      delete nodeOverrides[key]
    }
    nextTick(fitToViewport)
  }
)

onBeforeUnmount(() => {
  clearDragListeners()
  resizeObserver?.disconnect()
})
</script>

<style scoped>
.topology-cockpit {
  --cockpit-bg: #070d19;
  --cockpit-dot: rgb(148 163 184 / 13%);
  --cockpit-lane-bg: rgb(15 23 42 / 52%);
  --cockpit-lane-border: rgb(148 163 184 / 12%);
  --cockpit-lane-title: #94a3b8;
  --cockpit-card-bg: rgb(15 23 42 / 92%);
  --cockpit-card-border: rgb(56 189 248 / 26%);
  --cockpit-card-shadow: 0 8px 24px rgb(2 6 23 / 55%);
  --cockpit-text: #f8fafc;
  --cockpit-sub: #94a3b8;
  --cockpit-chip-bg: rgb(30 41 59 / 88%);
  --cockpit-chip-text: #cbd5e1;
  --cockpit-edge-healthy: #38bdf8;
  --cockpit-hud-bg: rgb(15 23 42 / 84%);
  --cockpit-hud-border: rgb(148 163 184 / 20%);
  --cockpit-badge-bg: #0f172a;

  position: relative;
  width: 100%;
  height: 580px;
  overflow: hidden;
  user-select: none;
  cursor: grab;
  background-color: var(--cockpit-bg);
  background-image:
    radial-gradient(circle at 50% 32%, rgb(30 64 175 / 18%), transparent 68%),
    radial-gradient(var(--cockpit-dot) 1px, transparent 1px);
  background-size: 100% 100%, 22px 22px;
  transition: background-color 0.22s ease;
}

.topology-cockpit.is-fullscreen {
  height: calc(100vh - 135px);
  min-height: 580px;
}

.topology-cockpit.is-light {
  --cockpit-bg: #f8fafc;
  --cockpit-dot: rgb(100 116 139 / 15%);
  --cockpit-lane-bg: rgb(241 245 249 / 72%);
  --cockpit-lane-border: rgb(203 213 225 / 70%);
  --cockpit-lane-title: #475569;
  --cockpit-card-bg: rgb(255 255 255 / 96%);
  --cockpit-card-border: #cbd5e1;
  --cockpit-card-shadow: 0 6px 18px rgb(15 23 42 / 7%);
  --cockpit-text: #0f172a;
  --cockpit-sub: #64748b;
  --cockpit-chip-bg: #f1f5f9;
  --cockpit-chip-text: #475569;
  --cockpit-edge-healthy: #2563eb;
  --cockpit-hud-bg: rgb(255 255 255 / 90%);
  --cockpit-hud-border: #e2e8f0;
  --cockpit-badge-bg: #ffffff;

  background-image:
    radial-gradient(circle at 50% 25%, rgb(59 130 246 / 6%), transparent 65%),
    radial-gradient(var(--cockpit-dot) 1px, transparent 1px);
}

.topology-cockpit.is-panning {
  cursor: grabbing;
}

.cockpit-world {
  position: absolute;
  top: 0;
  left: 0;
  transform-origin: 0 0;
  will-change: transform;
}

.cockpit-svg {
  position: absolute;
  inset: 0;
  overflow: visible;
}

.swimlane-box {
  fill: var(--cockpit-lane-bg);
  stroke: var(--cockpit-lane-border);
  stroke-width: 1;
  stroke-dasharray: 4 4;
}

.swimlane-title {
  fill: var(--cockpit-lane-title);
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.04em;
}

.is-external-lane .swimlane-box {
  fill: rgb(8 47 73 / 36%);
  stroke: rgb(56 189 248 / 38%);
  stroke-width: 1.3;
  stroke-dasharray: 6 4;
}

.topology-cockpit.is-light .is-external-lane .swimlane-box {
  fill: rgb(224 242 254 / 46%);
  stroke: rgb(14 165 233 / 48%);
}

.is-external-lane .swimlane-title {
  fill: #38bdf8;
}

.topology-cockpit.is-light .is-external-lane .swimlane-title {
  fill: #0369a1;
}

.orbital-ring {
  fill: none;
  stroke: var(--cockpit-lane-border);
  stroke-width: 1.2;
  stroke-dasharray: 6 6;
}

.orbital-ring.is-outer {
  opacity: 0.65;
}

/* Edges & Flow Particles */
.edge-group {
  cursor: pointer;
  transition: opacity 0.2s ease;
}

.edge-group.is-dimmed {
  opacity: 0.14;
}

.edge-hit-path {
  fill: none;
  stroke: transparent;
  stroke-width: 16px;
}

.edge-main-path {
  fill: none;
  stroke: var(--cockpit-edge-healthy);
  stroke-opacity: 0.58;
  stroke-linecap: round;
  transition: stroke-opacity 0.18s ease, stroke-width 0.18s ease;
}

.edge-group.is-messaging-edge .edge-main-path {
  stroke-dasharray: 6 4;
}

.edge-group.is-slow .edge-main-path {
  stroke: #f59e0b;
  stroke-opacity: 0.85;
}

.edge-group.is-error .edge-main-path {
  stroke: #f43f5e;
  stroke-opacity: 0.94;
}

.edge-group.is-highlighted .edge-main-path,
.edge-group:hover .edge-main-path {
  stroke-opacity: 1;
}

.edge-group.is-selected .edge-main-path {
  stroke: #facc15;
  stroke-opacity: 1;
}

.edge-halo-path {
  fill: none;
  stroke: rgb(244 63 94 / 24%);
  stroke-linecap: round;
  filter: url(#topo-glow-error);
}

.edge-group.is-selected .edge-halo-path {
  stroke: rgb(250 204 21 / 32%);
}

.edge-particle {
  fill: #7dd3fc;
  filter: url(#topo-glow-cyan);
  pointer-events: none;
}

.topology-cockpit.is-light .edge-particle {
  fill: #2563eb;
}

.edge-group.is-slow .edge-particle {
  fill: #fbbf24;
}

.edge-group.is-error .edge-particle {
  fill: #fda4af;
  filter: url(#topo-glow-error);
}

.edge-badge-bg {
  fill: var(--cockpit-badge-bg);
  stroke: var(--cockpit-card-border);
  stroke-width: 1;
}

.edge-group.is-error .edge-badge-bg {
  fill: rgb(127 29 29 / 92%);
  stroke: #f43f5e;
}

.topology-cockpit.is-light .edge-group.is-error .edge-badge-bg {
  fill: #fef2f2;
  stroke: #fca5a5;
}

.edge-group.is-slow .edge-badge-bg {
  fill: rgb(120 53 15 / 92%);
  stroke: #f59e0b;
}

.topology-cockpit.is-light .edge-group.is-slow .edge-badge-bg {
  fill: #fffbeb;
  stroke: #fcd34d;
}

.edge-badge-text {
  fill: var(--cockpit-text);
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.edge-group.is-error .edge-badge-text {
  fill: #fecdd3;
}

.topology-cockpit.is-light .edge-group.is-error .edge-badge-text {
  fill: #b42318;
}

.edge-group.is-slow .edge-badge-text {
  fill: #fde68a;
}

.topology-cockpit.is-light .edge-group.is-slow .edge-badge-text {
  fill: #b45309;
}

/* Telemetry Node Cards */
.nodes-layer {
  position: absolute;
  inset: 0;
  pointer-events: none;
}

.topo-node-card {
  position: absolute;
  top: 0;
  left: 0;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 11px;
  border-radius: 12px;
  border: 1px solid var(--cockpit-card-border);
  background: var(--cockpit-card-bg);
  box-shadow: var(--cockpit-card-shadow);
  backdrop-filter: blur(8px);
  pointer-events: auto;
  cursor: pointer;
  transition: opacity 0.2s ease, border-color 0.18s ease, box-shadow 0.18s ease;
}

.topo-node-card:hover,
.topo-node-card.is-highlighted {
  border-color: #38bdf8;
  box-shadow: 0 0 0 1px rgb(56 189 248 / 35%), var(--cockpit-card-shadow);
}

.topo-node-card.is-slow {
  border-color: rgb(245 158 11 / 75%);
  box-shadow: 0 0 18px rgb(245 158 11 / 16%), var(--cockpit-card-shadow);
}

.topo-node-card.is-error {
  border-color: #f43f5e;
  animation: faultNodePulse 2.4s ease-in-out infinite;
}

.topo-node-card.is-selected,
.topo-node-card.is-focused {
  border-color: #facc15;
  box-shadow: 0 0 0 1.5px #facc15, 0 0 24px rgb(250 204 21 / 28%);
}

.topo-node-card.is-dimmed {
  opacity: 0.18;
}

@keyframes faultNodePulse {
  0%, 100% {
    box-shadow: 0 0 0 0 rgb(244 63 94 / 35%), 0 8px 22px rgb(2 6 23 / 45%);
  }
  50% {
    box-shadow: 0 0 18px 3px rgb(244 63 94 / 28%), 0 8px 22px rgb(2 6 23 / 45%);
  }
}

.node-ring-box {
  position: relative;
  width: 34px;
  height: 34px;
  flex-shrink: 0;
  display: grid;
  place-items: center;
}

.ring-track {
  fill: none;
  stroke: rgb(148 163 184 / 20%);
  stroke-width: 2.6;
}

.ring-progress {
  fill: none;
  stroke: #10b981;
  stroke-width: 2.6;
  stroke-linecap: round;
}

.topo-node-card.is-slow .ring-progress {
  stroke: #f59e0b;
}

.topo-node-card.is-error .ring-progress {
  stroke: #f43f5e;
}

.node-role-glyph {
  position: absolute;
  font-size: 13px;
  line-height: 1;
}

.node-body {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
  flex: 1;
}

.node-title-line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 5px;
  min-width: 0;
}

.topology-cockpit .topo-service-title {
  flex: 1;
  min-width: 0;
  color: var(--cockpit-text);
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.3;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.topology-cockpit .topo-service-title.is-mono-addr {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  letter-spacing: -0.015em;
}

.node-port-pill {
  flex-shrink: 0;
  display: inline-flex;
  align-items: center;
  height: 17px;
  padding: 0 5px;
  border-radius: 4px;
  border: 1px solid rgb(56 189 248 / 38%);
  background: rgb(14 165 233 / 18%);
  color: #7dd3fc;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  line-height: 1;
}

.topology-cockpit.is-light .node-port-pill {
  border-color: #7dd3fc;
  background: #e0f2fe;
  color: #0369a1;
}

.node-sub-addr {
  color: var(--cockpit-sub);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 10px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 88px;
}

.node-fanin-tag {
  display: inline-flex;
  align-items: center;
  height: 16px;
  padding: 0 4px;
  border-radius: 4px;
  background: rgb(99 102 241 / 18%);
  color: #a5b4fc;
  font-size: 10px;
  font-variant-numeric: tabular-nums;
}

.topology-cockpit.is-light .node-fanin-tag {
  background: #eef2ff;
  color: #4338ca;
}

.host-group-box {
  cursor: pointer;
  transition: opacity 0.2s ease;
}

.host-group-box.is-dimmed {
  opacity: 0.16;
}

.host-group-rect {
  fill: rgb(15 23 42 / 42%);
  stroke: rgb(45 212 191 / 42%);
  stroke-width: 1.25;
  stroke-dasharray: 5 3;
  transition: stroke 0.18s ease, fill 0.18s ease;
}

.topology-cockpit.is-light .host-group-rect {
  fill: rgb(240 253 250 / 65%);
  stroke: rgb(13 148 136 / 45%);
}

.host-group-box:hover .host-group-rect {
  stroke: #2dd4bf;
  fill: rgb(15 23 42 / 58%);
}

.host-group-box.is-blast-active .host-group-rect {
  stroke: #f59e0b;
  stroke-width: 1.8;
  stroke-dasharray: none;
  fill: rgb(120 53 15 / 26%);
}

.topology-cockpit.is-light .host-group-box.is-blast-active .host-group-rect {
  fill: rgb(254 243 199 / 55%);
  stroke: #d97706;
}

.host-group-header-bg {
  fill: rgb(15 23 42 / 86%);
  stroke: rgb(45 212 191 / 28%);
  stroke-width: 1;
}

.topology-cockpit.is-light .host-group-header-bg {
  fill: #ffffff;
  stroke: rgb(13 148 136 / 32%);
}

.host-group-box.is-blast-active .host-group-header-bg {
  fill: rgb(146 64 14 / 88%);
  stroke: #f59e0b;
}

.host-group-label {
  fill: #5eead4;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 10.5px;
  font-weight: 600;
}

.topology-cockpit.is-light .host-group-label {
  fill: #0f766e;
}

.host-group-box.is-blast-active .host-group-label {
  fill: #fef3c7;
}

.edge-group.is-infra-simplified .edge-main-path {
  stroke-opacity: 0.14;
}

.edge-group.is-blast-edge .edge-main-path {
  stroke: #fbbf24;
  stroke-opacity: 0.92;
}

.topo-node-card.is-blast-origin {
  border-color: #f59e0b !important;
  border-style: solid !important;
  box-shadow: 0 0 0 1.5px #f59e0b, 0 0 22px rgb(245 158 11 / 34%);
}

.topo-node-card.is-blast-impacted {
  border-color: #38bdf8;
  box-shadow: 0 0 0 1px rgb(56 189 248 / 48%), var(--cockpit-card-shadow);
}

.node-sub-line {
  display: flex;
  align-items: center;
  gap: 5px;
}

.node-role-chip {
  display: inline-flex;
  align-items: center;
  height: 16px;
  padding: 0 5px;
  border-radius: 4px;
  background: var(--cockpit-chip-bg);
  color: var(--cockpit-chip-text);
  font-size: 10.5px;
  line-height: 1;
}

.node-focus-tag {
  display: inline-flex;
  align-items: center;
  height: 16px;
  padding: 0 5px;
  border-radius: 4px;
  background: rgb(250 204 21 / 20%);
  color: #facc15;
  font-size: 10.5px;
  font-weight: 600;
}

.topology-cockpit.is-light .node-focus-tag {
  background: #fef9c3;
  color: #854d0e;
}

.node-metrics-line {
  display: flex;
  align-items: center;
  gap: 4px;
  color: var(--cockpit-sub);
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.metric-rpm {
  color: var(--cockpit-text);
  font-weight: 600;
}

.metric-rpm small {
  font-weight: 400;
  color: var(--cockpit-sub);
  font-size: 10px;
}

.metric-err {
  color: #fb7185;
  font-weight: 600;
}

.topology-cockpit.is-light .metric-err {
  color: #b42318;
}

.metric-slow {
  color: #fbbf24;
  font-weight: 600;
}

.topology-cockpit.is-light .metric-slow {
  color: #b45309;
}

.metric-ok {
  color: #34d399;
}

.topology-cockpit.is-light .metric-ok {
  color: #15803d;
}

/* HUD Overlays */
.cockpit-hud-top {
  position: absolute;
  top: 12px;
  right: 12px;
  z-index: 4;
}

.hud-pill-bar {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 4px 6px;
  border-radius: 9px;
  border: 1px solid var(--cockpit-hud-border);
  background: var(--cockpit-hud-bg);
  backdrop-filter: blur(8px);
}

.hud-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 26px;
  height: 26px;
  padding: 0 6px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--cockpit-text);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}

.hud-btn.is-text {
  font-size: 12px;
}

.hud-btn:hover {
  background: rgb(148 163 184 / 18%);
}

.hud-zoom-readout {
  min-width: 42px;
  text-align: center;
  color: var(--cockpit-sub);
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}

.hud-sep {
  width: 1px;
  height: 14px;
  margin: 0 3px;
  background: var(--cockpit-hud-border);
}

.cockpit-hud-bottom {
  position: absolute;
  left: 12px;
  right: 12px;
  bottom: 10px;
  z-index: 4;
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 14px;
  padding: 6px 12px;
  border-radius: 8px;
  border: 1px solid var(--cockpit-hud-border);
  background: var(--cockpit-hud-bg);
  backdrop-filter: blur(8px);
  color: var(--cockpit-sub);
  font-size: 11.5px;
  pointer-events: auto;
}

.legend-items {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 14px;
}

.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.legend-line {
  width: 16px;
  height: 2.5px;
  border-radius: 2px;
}

.legend-line.is-healthy {
  background: var(--cockpit-edge-healthy);
}

.legend-line.is-slow {
  background: #f59e0b;
}

.legend-line.is-error {
  background: #f43f5e;
  box-shadow: 0 0 6px #f43f5e;
}

.topo-node-card.role-external {
  border-style: dashed;
  border-width: 1.4px;
  border-color: rgb(45 212 191 / 52%);
  background: linear-gradient(135deg, rgb(15 23 42 / 95%), rgb(8 47 73 / 78%));
}

.topology-cockpit.is-light .topo-node-card.role-external {
  border-color: #0284c7;
  background: linear-gradient(135deg, #ffffff, #f0f9ff);
}

.node-role-chip.is-external-chip {
  background: rgb(14 165 233 / 20%);
  color: #7dd3fc;
}

.topology-cockpit.is-light .node-role-chip.is-external-chip {
  background: #e0f2fe;
  color: #0369a1;
}

.node-managed-tag {
  display: inline-flex;
  align-items: center;
  height: 16px;
  padding: 0 5px;
  border-radius: 4px;
  background: rgb(16 185 129 / 20%);
  color: #34d399;
  font-size: 10px;
  font-weight: 600;
}

.topology-cockpit.is-light .node-managed-tag {
  background: #dcfce7;
  color: #15803d;
}

.node-ext-tag {
  display: inline-flex;
  align-items: center;
  height: 16px;
  padding: 0 5px;
  border-radius: 4px;
  background: rgb(148 163 184 / 18%);
  color: var(--cockpit-sub);
  font-size: 10px;
}

.legend-chip-external {
  width: 13px;
  height: 9px;
  border-radius: 3px;
  border: 1.4px dashed #2dd4bf;
  background: rgb(45 212 191 / 16%);
}

.legend-ring-gold {
  width: 9px;
  height: 9px;
  border-radius: 50%;
  border: 2px solid #facc15;
}

@media (max-width: 760px) {
  .topology-cockpit {
    height: 420px;
  }

  .gesture-hint {
    display: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .topo-node-card.is-error {
    animation: none;
  }
}
</style>
