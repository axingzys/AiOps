<template>
  <section class="service-graph" aria-labelledby="service-graph-title" data-testid="trace-service-graph">
    <header><h2 id="service-graph-title">当前链路的服务关系</h2><p>依据当前可见片段的父子关系生成，仅反映这一次链路。</p></header>
    <p v-if="graph.missingParents" class="graph-notice" role="status">{{ graph.missingParents }} 个片段的父片段不在当前结果中，关系可能不完整。</p>
    <p v-if="graph.nodes.length === 1" class="graph-notice">当前链路仅包含一个已记录的服务，可查看其内部调用与错误片段。</p>
    <p v-if="graph.nodes.length > 30 || graph.edges.length > visibleEdges.length" class="graph-notice" role="status">图形和服务列表展示前 {{ visibleNodes.length }} / {{ graph.nodes.length }} 个服务、{{ visibleEdges.length }} / {{ graph.edges.length }} 条关系。完整调用请切换到调用瀑布。</p>
    <div class="graph-canvas" aria-hidden="true">
      <svg :viewBox="`0 0 ${canvasWidth} ${canvasHeight}`" :style="{ width: `${canvasWidth}px`, height: `${canvasHeight}px` }">
        <defs><marker :id="arrowId" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse"><path d="M 0 0 L 10 5 L 0 10 z" fill="currentColor" /></marker></defs>
        <g v-for="edge in paths" :key="edge.key" :class="{ 'edge-error': edge.errorCount > 0, 'edge-external': edge.externalTarget }"><path :d="edge.path" fill="none" stroke="currentColor" stroke-width="1.5" :stroke-dasharray="edge.externalTarget ? '5 3' : undefined" :marker-end="`url(#${arrowId})`" /><text :x="edge.labelX" :y="edge.labelY">{{ edge.count }} 次{{ edge.externalTarget ? '调用' : '关联' }}</text></g>
        <g v-for="node in positions" :key="node.name" class="graph-node" :class="{ failed: node.errorCount, 'is-external': node.external, 'http-warn': !node.errorCount && serviceHttpBadge(node.name) }" @click="emit('select', preferredSpanId(node))"><rect :x="node.x" :y="node.y" width="190" height="66" rx="7" /><text :x="node.x + 95" :y="node.y + 26" class="node-name">{{ shorten(node.displayName || node.name) }}</text><text :x="node.x + 95" :y="node.y + 47">{{ node.external ? '外部中间件 · ' : '' }}{{ node.spanIds.length }} 个片段 · {{ node.errorCount }} 个错误{{ serviceHttpBadge(node.name) ? ` · ${serviceHttpBadge(node.name)}` : '' }}</text></g>
      </svg>
    </div>
    <div class="graph-services" aria-label="服务列表"><button v-for="node in visibleNodes" :key="node.name" type="button" :aria-label="`查看 ${node.displayName || node.name} 的调用，${node.spanIds.length} 个片段，${node.errorCount} 个错误`" @click="emit('select', preferredSpanId(node))"><span>{{ node.displayName || node.name }}<em v-if="node.external" class="external-badge">外部中间件</em></span><small>{{ node.spanIds.length }} 个片段<template v-if="!node.external"> / {{ node.internalCalls }} 次内部关联</template><span v-if="node.errorCount" class="graph-error"> / {{ node.errorCount }} 个错误</span><span v-if="serviceHttpBadge(node.name)" class="graph-warn"> / {{ serviceHttpBadge(node.name) }}</span></small></button></div>
    <div v-if="visibleEdges.length" class="relation-table"><table><caption>已记录的跨服务与外部中间件调用关系</caption><thead><tr><th scope="col">上游服务</th><th scope="col">下游服务 / 外部依赖</th><th scope="col">关联数</th><th scope="col">错误片段</th></tr></thead><tbody><tr v-for="edge in visibleEdges" :key="`${edge.source}/${edge.target}`"><td>{{ nodeLabel(edge.source) }}</td><td>{{ nodeLabel(edge.target) }}<em v-if="edge.externalTarget" class="external-badge">集群外</em></td><td>{{ edge.count }}</td><td :class="{ 'graph-error': edge.errorCount }">{{ edge.errorCount }}</td></tr></tbody></table></div>
    <p v-else class="graph-empty">当前结果没有已记录的跨服务父子关系。孤立片段仍保留在服务列表中。</p>
  </section>
</template>

<script setup lang="ts">
import { computed, useId } from 'vue'
import type { TraceSpan } from '@/api/kubernetesTracing'
import { traceServiceGraph, type TraceServiceNode } from './traceServiceGraph'
import { isSpanHttpAnomaly, spanHttpStatusCode } from './tracingModel'
const props = defineProps<{ spans: TraceSpan[] }>()
const emit = defineEmits<{ select: [spanId: string] }>()
const spansById = computed(() => new Map(props.spans.map(span => [span.spanId, span])))
function preferredSpanId(node: TraceServiceNode): string {
  for (const id of node.spanIds) {
    const span = spansById.value.get(id)
    if (span?.status === 'error') return id
  }
  for (const id of node.spanIds) {
    const span = spansById.value.get(id)
    if (isSpanHttpAnomaly(span)) return id
  }
  return node.spanIds[0] || ''
}
function serviceHttpBadge(serviceName: string): string {
  const codes = new Set<number>()
  for (const span of props.spans) {
    if ((span.serviceName?.trim() || '未标记服务') !== serviceName) continue
    const code = spanHttpStatusCode(span)
    if (code !== null && code >= 400) codes.add(code)
  }
  if (!codes.size) return ''
  const first = [...codes][0]!
  return codes.size === 1 ? `HTTP ${first}` : `HTTP ${first}+`
}
const arrowId = `trace-arrow-${useId().replace(/[^\w-]/g, '')}`
const graph = computed(() => traceServiceGraph(props.spans))
const nodeLabelMap = computed(() => new Map(graph.value.nodes.map(n => [n.name, n.displayName || n.name])))
const nodeLabel = (name: string) => nodeLabelMap.value.get(name) || name
const visibleNodes = computed(() => graph.value.nodes.slice(0, 30))
const visibleEdges = computed(() => { const names = new Set(visibleNodes.value.map(node => node.name)); return graph.value.edges.filter(edge => names.has(edge.source) && names.has(edge.target)).slice(0, 120) })
const columns = computed(() => Math.min(3, Math.max(1, visibleNodes.value.length)))
const canvasWidth = computed(() => columns.value * 250 + 30)
const canvasHeight = computed(() => Math.max(140, Math.ceil(visibleNodes.value.length / columns.value) * 132 + 30))
const positions = computed(() => visibleNodes.value.map((node, index) => ({ ...node, x: 30 + index % columns.value * 250, y: 30 + Math.floor(index / columns.value) * 132 })))
const paths = computed(() => {
  const nodes = new Map(positions.value.map(node => [node.name, node]))
  return visibleEdges.value.map(edge => {
    const source = nodes.get(edge.source)!, target = nodes.get(edge.target)!
    const right = target.x > source.x || target.x === source.x && target.y > source.y
    const x1 = source.x + (right ? 190 : 0), y1 = source.y + 33, x2 = target.x + (right ? 0 : 190), y2 = target.y + 33
    return { ...edge, key: JSON.stringify([edge.source, edge.target]), path: `M${x1},${y1} C${x1 + (right ? 30 : -30)},${y1} ${x2 + (right ? -30 : 30)},${y2} ${x2},${y2}`, labelX: (x1 + x2) / 2, labelY: (y1 + y2) / 2 - 8 }
  })
})
const shorten = (name: string) => name.length > 24 ? `${name.slice(0, 22)}…` : name
</script>

<style scoped>
.service-graph header { padding:16px; border-bottom:1px solid var(--trace-line); }.service-graph h2 { font-size:15px; font-weight:600; }.service-graph p { font-size:12px; color:var(--trace-muted); line-height:1.7; }.service-graph header p { margin-top:5px; }.graph-notice { margin:12px 16px; }.graph-canvas { overflow:auto; max-height:480px; border-bottom:1px solid var(--trace-line); background:var(--trace-subtle); }.graph-canvas svg { display:block; min-width:100%; color:var(--trace-bar); }.graph-canvas text { font:11px sans-serif; fill:var(--trace-muted); text-anchor:middle; }.graph-canvas .edge-error { color:var(--trace-error); }.graph-node { cursor:pointer; }.graph-node rect { fill:var(--trace-panel); stroke:var(--trace-line); stroke-width:1.5; }.graph-node.failed rect { stroke:var(--trace-error); }.graph-node.http-warn rect { stroke:var(--trace-warn); }.graph-canvas .node-name { fill:var(--trace-ink); font-size:12px; font-weight:600; }.graph-services { display:grid; grid-template-columns:repeat(auto-fit,minmax(180px,1fr)); gap:0 16px; padding:8px 16px; }.graph-services button { min-width:0; padding:10px 0; border:0; border-bottom:1px solid var(--trace-line); text-align:left; background:transparent; color:var(--trace-ink); font-size:12px; overflow-wrap:anywhere; }.graph-services small { display:block; color:var(--trace-muted); margin-top:4px; font-size:11px; }.graph-error { color:var(--trace-error); }.graph-warn { color:var(--trace-warn); font-weight:600; }.relation-table { overflow:auto; padding:12px 16px 16px; }table { width:100%; border-collapse:collapse; text-align:left; font-size:12px; }caption { text-align:left; padding-bottom:8px; color:var(--trace-muted); font-size:11px; }th,td { padding:8px 6px; border-bottom:1px solid var(--trace-line); overflow-wrap:anywhere; max-width:180px; }th { color:var(--trace-muted); font-weight:500; }.graph-empty { padding:10px 16px 18px; }
.graph-node.is-external rect { stroke-dasharray:5 3; stroke:#0284c7; fill:color-mix(in srgb, var(--trace-panel) 90%, #0284c7 10%); }.external-badge { display:inline-block; margin-left:6px; padding:1px 6px; border-radius:999px; font-style:normal; font-size:10px; font-weight:600; color:#0369a1; background:#e0f2fe; border:1px solid #bae6fd; }
</style>
