<template>
  <section class="trace-waterfall" aria-labelledby="waterfall-heading">
    <header class="panel-heading"><div><h2 id="waterfall-heading">调用链</h2><p>{{ trace.traceId }}</p></div><button type="button" class="trace-button small" @click="collapsed = new Set()">展开全部</button></header>
    <dl class="trace-summary"><div><dt>总耗时</dt><dd>{{ formatDuration(trace.durationNs) }}</dd></div><div><dt>服务</dt><dd>{{ trace.serviceCount }}</dd></div><div><dt>调用片段</dt><dd>{{ trace.spanCount }}</dd></div><div><dt>错误片段</dt><dd :class="{ 'error-text': errors }">{{ errors }}</dd></div></dl>
    <div class="waterfall-axis" aria-hidden="true"><span>服务 / 操作</span><div><span>0</span><span>{{ formatDuration(trace.durationNs) }}</span></div></div>
    <div ref="viewport" class="waterfall-scroll" role="list" aria-label="调用片段，选择后查看详情与关联日志" tabindex="0" :style="{ height: `${Math.min(520, Math.max(104, rows.length * rowHeight))}px` }" @scroll="scrollTop = ($event.target as HTMLElement).scrollTop">
      <div v-if="topPadding" aria-hidden="true" :style="{ height: `${topPadding}px` }" />
      <div v-for="row in visibleRows" :key="row.span.spanId" role="listitem" class="span-row" :class="{ selected: selectedSpanId === row.span.spanId }">
        <div class="span-name" :style="{ paddingLeft: `${8 + Math.min(row.depth, 6) * 12}px` }">
          <button v-if="row.hasChildren" type="button" class="collapse-span" :aria-label="`${collapsed.has(row.span.spanId) ? '展开' : '收起'} ${row.span.name} 的子调用`" :aria-expanded="!collapsed.has(row.span.spanId)" @click="toggle(row.span.spanId)">{{ collapsed.has(row.span.spanId) ? '+' : '−' }}</button><span v-else class="collapse-placeholder" aria-hidden="true" />
          <button type="button" class="span-select" :data-testid="`trace-span-${row.span.spanId}`" :aria-pressed="selectedSpanId === row.span.spanId" :title="`${row.span.name} · ${row.span.serviceName}`" @click="emit('select', row.span.spanId)"><strong>{{ row.span.name || '未命名操作' }}</strong><small>{{ row.span.serviceName || '未知服务' }}<span v-if="isBrowserTraceSpan(row.span)" class="span-role-tag"> · 浏览器</span><span v-else-if="externalPeerBadge(row.span)" class="span-peer-tag"> → {{ externalPeerBadge(row.span) }}</span></small></button>
        </div>
        <button type="button" class="span-lane" :aria-label="`选择 ${row.span.name}，耗时 ${formatDuration(row.span.durationNs)}，${spanStatusSummary(row.span)}`" @click="emit('select', row.span.spanId)"><span class="span-bar" :class="{ failed: row.span.status === 'error', 'http-warn': row.span.status !== 'error' && isSpanHttpAnomaly(row.span) }" :style="barStyle(row.span)" /><span class="span-duration"><span v-if="row.span.status === 'error'" class="error-text">{{ httpBadge(row.span) ? `错误 (${httpBadge(row.span)})` : '错误' }} · </span><span v-else-if="isSpanHttpAnomaly(row.span)" class="warn-text">{{ httpBadge(row.span) }} · </span>{{ formatDuration(row.span.durationNs) }}</span></button>
      </div>
      <div v-if="bottomPadding" aria-hidden="true" :style="{ height: `${bottomPadding}px` }" />
    </div>
    <section v-if="selected" class="span-details" aria-labelledby="span-details-title">
      <header><div><span class="eyebrow">调用详情</span><h3 id="span-details-title">{{ selected.name }}</h3></div><span class="status-pill" :class="{ 'error-text': selected.status === 'error', 'warn-text': selected.status !== 'error' && isSpanHttpAnomaly(selected) }">{{ spanStatusSummary(selected) }}</span></header>
      <dl class="detail-summary"><dt>片段 ID</dt><dd class="mono">{{ selected.spanId }}</dd><dt>开始时间</dt><dd>{{ dateTime(selected.startTime) }}</dd><dt>耗时 / 偏移</dt><dd>{{ formatDuration(selected.durationNs) }} / {{ formatDuration(selected.offsetNs) }}</dd><dt>服务</dt><dd>{{ selected.serviceName }}</dd><dt v-if="selected.kind">调用类型</dt><dd v-if="selected.kind">{{ kindLabel(selected.kind) }}</dd><dt v-if="selectedExternalPeer">外部目标</dt><dd v-if="selectedExternalPeer" class="mono">{{ selectedExternalPeer }}</dd></dl>
      <details v-for="section in attributeSections" :key="section.label" :open="section.label === '调用属性'"><summary>{{ section.label }} <span>{{ section.entries.length }}</span></summary><dl v-if="section.entries.length" class="attribute-table"><template v-for="[key, value] in section.entries" :key="key"><dt>{{ key }}</dt><dd>{{ displayValue(value) }}</dd></template></dl><p v-else class="muted">未上报{{ section.label }}。</p></details>
      <details v-if="selected.events?.length"><summary>片段事件 <span>{{ selected.events.length }}</span></summary><article v-for="(event, index) in selected.events" :key="index" class="span-event"><strong>{{ event.name }}</strong><time>{{ dateTime(event.time) }}</time><pre>{{ displayValue(event.attributes) }}</pre></article></details>
    </section>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import type { TraceResult, TraceSpan } from '@/api/kubernetesTracing'
import { formatDuration, isBrowserTraceSpan, isSpanHttpAnomaly, spanGeometry, spanHttpStatusCode, traceTreeRows } from './tracingModel'
import { extractSpanExternalPeer } from './traceServiceGraph'
const props = defineProps<{ trace: TraceResult; selectedSpanId: string }>()
const emit = defineEmits<{ select: [spanId: string] }>()
const collapsed = ref(new Set<string>())
const viewport = ref<HTMLElement>()
const scrollTop = ref(0), rowHeight = 52
const rows = computed(() => traceTreeRows(props.trace.spans, collapsed.value))
const start = computed(() => rows.value.length > 200 ? Math.max(0, Math.floor(scrollTop.value / rowHeight) - 6) : 0)
const end = computed(() => rows.value.length > 200 ? Math.min(rows.value.length, start.value + 28) : rows.value.length)
const visibleRows = computed(() => rows.value.slice(start.value, end.value))
const topPadding = computed(() => start.value * rowHeight)
const bottomPadding = computed(() => (rows.value.length - end.value) * rowHeight)
const errors = computed(() => props.trace.spans.filter(span => span.status === 'error').length)
const selected = computed(() => props.trace.spans.find(span => span.spanId === props.selectedSpanId))
const selectedExternalPeer = computed(() => {
  if (!selected.value) return ''
  const p = extractSpanExternalPeer(selected.value)
  return p ? `${p.middlewareLabel} (${p.rawEndpoint})` : ''
})
function externalPeerBadge(span: TraceSpan): string {
  const p = extractSpanExternalPeer(span)
  return p ? `${p.middlewareLabel} · ${p.rawEndpoint}` : ''
}
const attributeSections = computed(() => [{ label: '调用属性', entries: Object.entries(selected.value?.attributes || {}) }, { label: '资源属性', entries: Object.entries(selected.value?.resourceAttributes || {}) }])
function toggle(id: string) { const value = new Set(collapsed.value); value.has(id) ? value.delete(id) : value.add(id); collapsed.value = value }
function barStyle(span: TraceSpan) { const geometry = spanGeometry(span, props.trace.durationNs); return { left: `${geometry.left}%`, width: `${geometry.width}%`, minWidth: '2px' } }
function statusLabel(status: string) { return status === 'error' ? '错误' : status === 'ok' ? '成功' : '未标记状态' }
function httpBadge(span: TraceSpan) { const code = spanHttpStatusCode(span); return code !== null && code >= 400 ? `HTTP ${code}` : '' }
function spanStatusSummary(span: TraceSpan) { const badge = httpBadge(span); if (span.status === 'error') return badge ? `错误 · ${badge}` : '错误'; if (badge) return badge; return statusLabel(span.status) }
function kindLabel(kind: string) { return ({ SPAN_KIND_SERVER: '服务端', SPAN_KIND_CLIENT: '客户端', SPAN_KIND_INTERNAL: '内部调用', SPAN_KIND_PRODUCER: '生产者', SPAN_KIND_CONSUMER: '消费者', server: '服务端', client: '客户端', internal: '内部调用', producer: '生产者', consumer: '消费者' } as Record<string, string>)[kind] || kind }
function dateTime(value: string) { const date = new Date(value); return Number.isFinite(date.getTime()) ? new Intl.DateTimeFormat('zh-CN', { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', timeZone: 'Asia/Shanghai', hour12: false }).format(date) + '.' + String(date.getUTCMilliseconds()).padStart(3, '0') : value }
function displayValue(value: unknown) { return typeof value === 'string' ? value : JSON.stringify(value, null, 2) }
watch(() => props.trace, () => { collapsed.value = new Set(); scrollTop.value = 0; if (viewport.value) viewport.value.scrollTop = 0 })
watch(() => props.selectedSpanId, async id => { await nextTick(); const index = rows.value.findIndex(row => row.span.spanId === id); if (viewport.value && index >= 0 && (index * rowHeight < viewport.value.scrollTop || (index + 1) * rowHeight > viewport.value.scrollTop + viewport.value.clientHeight)) viewport.value.scrollTop = index * rowHeight }, { immediate: true })
</script>

<style scoped>
.panel-heading { display:flex; align-items:center; justify-content:space-between; gap:12px; padding:16px; border-bottom:1px solid var(--trace-line); }
.panel-heading h2 { font-size:15px; font-weight:600; }.panel-heading p { font:11px/1.5 var(--trace-mono); color:var(--trace-muted); overflow-wrap:anywhere; margin-top:4px; }
.trace-summary { display:flex; flex-wrap:wrap; gap:20px; padding:14px 16px; }.trace-summary div { display:flex; align-items:baseline; gap:6px; }.trace-summary dt { font-size:12px; color:var(--trace-muted); }.trace-summary dd { font-size:13px; font-weight:600; font-variant-numeric:tabular-nums; }
.waterfall-axis { display:grid; grid-template-columns:45% 55%; padding:8px 12px; border-block:1px solid var(--trace-line); color:var(--trace-muted); font-size:11px; background:var(--trace-subtle); }.waterfall-axis div { display:flex; justify-content:space-between; }
.waterfall-scroll { overflow:auto; overscroll-behavior:contain; min-width:0; }.span-row { height:52px; display:grid; grid-template-columns:45% 55%; border-bottom:1px solid var(--trace-line); }.span-row.selected { background:var(--trace-tint); }.span-name { display:flex; align-items:center; min-width:0; padding-right:8px; }.collapse-span { flex:none; background:transparent; border:0; width:22px; height:32px; color:var(--trace-muted); font-size:16px; }.collapse-placeholder { width:22px; flex:none; }.span-select { min-width:0; flex:1; background:transparent; border:0; text-align:left; padding:5px 0; color:var(--trace-ink); }.span-select strong,.span-select small { display:block; white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }.span-select strong { font-size:12px; font-weight:500; }.span-select small { font-size:11px; color:var(--trace-muted); margin-top:3px; }.span-lane { position:relative; margin:8px 12px 6px 0; background:repeating-linear-gradient(to right,transparent,transparent calc(25% - 1px),var(--trace-line) calc(25% - 1px),var(--trace-line) 25%); border:0; }.span-bar { position:absolute; top:3px; height:9px; background:var(--trace-bar); border-radius:2px; }.span-bar.failed { background:var(--trace-error); }.span-duration { position:absolute; bottom:2px; right:0; font-size:11px; color:var(--trace-muted); font-variant-numeric:tabular-nums; }
.span-details { padding:16px; background:var(--trace-subtle); border-top:1px solid var(--trace-line); }.span-details header { display:flex; justify-content:space-between; align-items:center; gap:12px; margin-bottom:14px; }.eyebrow { font-size:11px; color:var(--trace-muted); }.span-details h3 { margin-top:3px; font-size:14px; font-weight:600; overflow-wrap:anywhere; }.status-pill { flex:none; border:1px solid var(--trace-line); background:var(--trace-panel); border-radius:4px; font-size:11px; padding:3px 6px; }.detail-summary { display:grid; grid-template-columns:86px minmax(0,1fr); gap:7px 10px; font-size:12px; }.detail-summary dt { color:var(--trace-muted); }.detail-summary dd { overflow-wrap:anywhere; }.mono { font-family:var(--trace-mono); }
details { margin-top:16px; border-top:1px solid var(--trace-line); padding-top:10px; }summary { cursor:pointer; font-size:12px; font-weight:500; }summary span { color:var(--trace-muted); font-weight:400; margin-left:5px; }.attribute-table { display:grid; grid-template-columns:minmax(110px,38%) minmax(0,1fr); margin-top:10px; font:11px/1.6 var(--trace-mono); }.attribute-table dt,.attribute-table dd { padding:6px 8px; border-bottom:1px solid var(--trace-line); overflow-wrap:anywhere; white-space:pre-wrap; }.attribute-table dt { color:var(--trace-muted); }.span-event { font-size:12px; padding:10px 0; }.span-event time { display:block; font-size:11px; color:var(--trace-muted); margin:4px 0; }.span-event pre { white-space:pre-wrap; overflow-wrap:anywhere; font:11px/1.6 var(--trace-mono); }.muted { color:var(--trace-muted); font-size:12px; margin-top:8px; }.error-text { color:var(--trace-error); }.warn-text { color:var(--trace-warn); font-weight:600; }.span-bar.http-warn { background:var(--trace-warn); }.span-role-tag { color:var(--trace-muted); }.span-peer-tag { color:#0284c7; font-weight:600; }
@media(max-width:600px) { .panel-heading,.span-details { padding:12px; }.trace-summary { gap:10px 16px; padding:12px; }.waterfall-axis,.span-row { grid-template-columns:48% 52%; }.span-name { padding-left:4px !important; }.collapse-span,.collapse-placeholder { width:18px; }.detail-summary { grid-template-columns:76px minmax(0,1fr); } }
</style>
