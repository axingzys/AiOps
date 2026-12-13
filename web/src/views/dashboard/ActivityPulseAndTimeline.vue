<template>
  <!-- 中栏：近 7 天人工运维与写变更双 Y 轴霓虹光波图 -->
  <div v-if="pulse?.authorized" class="holo-panel spline-panel">
    <header class="panel-header">
      <div class="panel-title-wrap">
        <h2>近 7 日运维与变更脉搏</h2>
        <span class="live-today-pill">
          <i class="live-dot" />
          今日 <RollingNumber :value="pulse.todayTotal" /> · 变更 <RollingNumber :value="pulse.todayMutations" />
        </span>
      </div>

      <div class="week-totals">
        <span>7日 <b>{{ pulse.weekTotal.toLocaleString('zh-CN') }}</b></span>
        <span>变更 <b>{{ pulse.weekMutations.toLocaleString('zh-CN') }}</b></span>
        <button
          type="button"
          class="audit-link-btn"
          @click="emit('navigate', '/audit/operation-logs')"
        >
          审计全表
        </button>
      </div>
    </header>

    <div
      ref="chartEl"
      class="spline-chart"
      role="img"
      aria-label="最近 7 天平台人工操作与写变更双轴趋势图"
    />
  </div>

  <!-- 右栏：上下双层 Bento 堆叠（最近工作续接 + 人工关键变更流，同屏全显零隐藏） -->
  <div class="bento-right-stack">
    <section class="holo-panel continuity-card" aria-label="最近工作续接">
      <header class="panel-header">
        <div class="panel-title-wrap">
          <h2>最近工作续接</h2>
          <span class="count-badge">{{ footprints.length }}</span>
        </div>
        <span class="panel-sub">SSH 一键重连</span>
      </header>

      <div class="continuity-scroll">
        <ul v-if="footprints.length" class="footprint-list">
          <li
            v-for="fp in footprints"
            :key="fp.key"
            class="fp-item"
            @click="emit('navigate', fp.jumpPath)"
          >
            <span class="fp-dot" :class="`is-${fp.status}`" />
            <div class="fp-main">
              <div class="fp-top">
                <span class="fp-kind">{{ fp.kindLabel }}</span>
                <strong :title="fp.title">{{ fp.title }}</strong>
                <span class="fp-time">{{ formatRelativeTime(fp.timestamp) }}</span>
              </div>
              <div v-if="fp.subtitle" class="fp-sub" :title="fp.subtitle">{{ fp.subtitle }}</div>
            </div>
            <button
              v-if="fp.kind === 'ssh' && fp.hostId"
              type="button"
              class="fp-reconnect-btn"
              @click.stop="emit('reconnect-ssh', fp)"
            >
              重连
            </button>
          </li>
        </ul>
        <div v-else class="timeline-empty">
          近期暂无新的 SSH 终端会话、巡检报告或自动化作业足迹。
        </div>
      </div>
    </section>

    <section v-if="pulse?.authorized" class="holo-panel continuity-card" aria-label="最新关键变更流">
      <header class="panel-header">
        <div class="panel-title-wrap">
          <h2>最新关键变更</h2>
          <span class="count-badge">{{ pulse.recentChanges.length }}</span>
        </div>
        <span class="panel-sub">已过滤机器心跳</span>
      </header>

      <div class="timeline-stage">
        <template v-if="pulse.recentChanges.length">
          <div class="timeline-rail" aria-hidden="true">
            <span class="timeline-beam" />
          </div>
          <ul class="timeline-list">
            <li v-for="item in pulse.recentChanges" :key="item.id" class="tl-item">
              <span class="tl-node" :class="item.status >= 400 ? 'is-err' : 'is-ok'" />
              <div class="tl-content">
                <div class="tl-head">
                  <span class="tl-method" :class="`m-${item.method.toLowerCase()}`">{{ item.method }}</span>
                  <strong class="tl-desc" :title="item.description">{{ item.description }}</strong>
                  <span class="tl-time">{{ formatRelativeTime(item.createdAt) }}</span>
                </div>
                <div class="tl-meta">
                  <span>{{ item.username || '管理员' }}</span>
                  <span v-if="item.module">· {{ item.module }}</span>
                  <span v-if="item.status >= 400" class="tl-err-code">HTTP {{ item.status }}</span>
                </div>
              </div>
            </li>
          </ul>
        </template>
        <div v-else class="timeline-empty">
          近 7 天暂无人工关键写变更记录。
        </div>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import * as echarts from 'echarts'
import type { DashboardActivityPulse, DashboardFootprintItem } from '@/api/dashboard'
import RollingNumber from './RollingNumber.vue'
import { formatRelativeTime, type DashboardThemeMode } from './dashboardModel'

const props = defineProps<{
  pulse?: DashboardActivityPulse | null
  footprints: DashboardFootprintItem[]
  theme: DashboardThemeMode
}>()

const emit = defineEmits<{
  navigate: [path: string]
  'reconnect-ssh': [fp: DashboardFootprintItem]
}>()

const chartEl = ref<HTMLElement>()
let chart: echarts.ECharts | undefined
let resizeObs: ResizeObserver | undefined

function disposeChart() {
  resizeObs?.disconnect()
  resizeObs = undefined
  chart?.dispose()
  chart = undefined
}

function renderSpline() {
  if (!chartEl.value || !props.pulse?.authorized) {
    disposeChart()
    return
  }
  if (!chart) {
    chart = echarts.init(chartEl.value)
    if (typeof ResizeObserver !== 'undefined') {
      resizeObs = new ResizeObserver(() => chart?.resize())
      resizeObs.observe(chartEl.value)
    }
  }

  const trend = props.pulse.trend || []
  const dates = trend.map(pt => pt.date)
  const totals = trend.map(pt => pt.total)
  const mutations = trend.map(pt => pt.mutations)
  const isDark = props.theme === 'dark'

  const textMuted = isDark ? '#94a3b8' : '#64748b'
  const cyanAxis = isDark ? '#22d3ee' : '#0891b2'
  const goldAxis = isDark ? '#eab308' : '#b48512'
  const gridLine = isDark ? 'rgba(148, 163, 184, 0.11)' : 'rgba(15, 23, 42, 0.07)'

  chart.setOption({
    animationDuration: 600,
    tooltip: {
      trigger: 'axis',
      confine: true,
      backgroundColor: isDark ? 'rgba(15, 23, 42, 0.9)' : 'rgba(255, 255, 255, 0.95)',
      borderColor: isDark ? 'rgba(212, 175, 55, 0.35)' : '#e2e8f0',
      textStyle: { color: isDark ? '#f8fafc' : '#0f172a', fontSize: 12 }
    },
    legend: {
      top: 4,
      right: 10,
      itemWidth: 12,
      itemHeight: 8,
      textStyle: { color: textMuted, fontSize: 11.5 },
      data: ['总操作活动 (左轴)', '写变更操作 (右轴)']
    },
    grid: {
      left: 10,
      right: 10,
      top: 34,
      bottom: 8,
      containLabel: true
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: dates,
      axisLine: { lineStyle: { color: gridLine } },
      axisLabel: { color: textMuted, fontSize: 11 }
    },
    yAxis: [
      {
        type: 'value',
        minInterval: 1,
        splitNumber: 4,
        splitLine: { lineStyle: { color: gridLine, type: 'dashed' } },
        axisLabel: { color: cyanAxis, fontSize: 11 }
      },
      {
        type: 'value',
        minInterval: 1,
        splitNumber: 4,
        splitLine: { show: false },
        axisLabel: { color: goldAxis, fontSize: 11 }
      }
    ],
    series: [
      {
        name: '总操作活动 (左轴)',
        type: 'line',
        yAxisIndex: 0,
        smooth: 0.42,
        symbol: 'circle',
        symbolSize: 5,
        data: totals,
        itemStyle: { color: '#22d3ee' },
        lineStyle: {
          width: 2.4,
          color: '#22d3ee',
          shadowColor: 'rgba(34, 211, 238, 0.45)',
          shadowBlur: 9
        },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(34, 211, 238, 0.26)' },
            { offset: 1, color: 'rgba(34, 211, 238, 0.01)' }
          ])
        }
      },
      {
        name: '写变更操作 (右轴)',
        type: 'line',
        yAxisIndex: 1,
        smooth: 0.42,
        symbol: 'circle',
        symbolSize: 5,
        data: mutations,
        itemStyle: { color: '#d4af37' },
        lineStyle: {
          width: 2.4,
          color: '#d4af37',
          shadowColor: 'rgba(212, 175, 55, 0.45)',
          shadowBlur: 9
        },
        areaStyle: {
          color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [
            { offset: 0, color: 'rgba(212, 175, 55, 0.22)' },
            { offset: 1, color: 'rgba(212, 175, 55, 0.01)' }
          ])
        }
      }
    ]
  }, { notMerge: true })
}

watch([chartEl, () => props.pulse, () => props.theme], () => {
  try {
    renderSpline()
  } catch {
    // Headless DOM test environments skip ECharts canvas rendering safely.
  }
}, { flush: 'post' })

onBeforeUnmount(disposeChart)
</script>

<style scoped>
.holo-panel {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  border-radius: 13px;
  border: 1px solid var(--deck-border);
  background: var(--deck-surface);
  box-shadow: var(--deck-shadow);
  overflow: hidden;
}

.bento-right-stack {
  display: flex;
  flex-direction: column;
  gap: 12px;
  height: 100%;
  min-height: 0;
}

.continuity-card {
  flex: 1 1 0;
  min-height: 150px;
}

.panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px;
  padding: 9px 13px;
  border-bottom: 1px solid var(--deck-border);
  flex: none;
}

.panel-title-wrap {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 7px;
}

.panel-title-wrap h2 {
  margin: 0;
  color: var(--deck-text-1);
  font-size: 13.5px;
  font-weight: 700;
}

.count-badge {
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--deck-surface-elevated);
  color: var(--deck-text-2);
  font-size: 11px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.panel-sub {
  color: var(--deck-text-3);
  font-size: 11px;
}

.live-today-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 8px;
  border-radius: 999px;
  border: 1px solid rgb(34 211 238 / 35%);
  background: rgb(34 211 238 / 11%);
  color: var(--deck-cyan);
  font-size: 11px;
  font-weight: 600;
}

.live-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
  box-shadow: 0 0 6px currentColor;
}

.week-totals {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 9px;
  color: var(--deck-text-3);
  font-size: 11.5px;
}

.week-totals b {
  color: var(--deck-text-1);
  font-variant-numeric: tabular-nums;
}

.audit-link-btn {
  padding: 2px 8px;
  border: 1px solid var(--deck-border);
  border-radius: 6px;
  background: var(--deck-surface-elevated);
  color: var(--deck-cyan);
  font-size: 11.5px;
  cursor: pointer;
}

.audit-link-btn:hover {
  border-color: var(--deck-cyan);
}

.spline-chart {
  flex: 1;
  width: 100%;
  min-height: 220px;
  padding: 4px 6px 8px;
}

.continuity-scroll,
.timeline-stage {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
}

.continuity-scroll::-webkit-scrollbar,
.timeline-stage::-webkit-scrollbar {
  width: 5px;
}

.continuity-scroll::-webkit-scrollbar-thumb,
.timeline-stage::-webkit-scrollbar-thumb {
  background: rgb(148 163 184 / 24%);
  border-radius: 3px;
}

/* Footprints */
.footprint-list {
  list-style: none;
  margin: 0;
  padding: 8px 11px 10px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.fp-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 7px 9px;
  border-radius: 8px;
  border: 1px solid var(--deck-border);
  background: var(--deck-surface-elevated);
  cursor: pointer;
  transition: border-color 0.16s ease;
}

.fp-item:hover {
  border-color: var(--deck-cyan);
}

.fp-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex: none;
  background: #10b981;
}

.fp-dot.is-warning { background: #f59e0b; }
.fp-dot.is-danger { background: #ef4444; }
.fp-dot.is-running { background: #22d3ee; }

.fp-main {
  flex: 1;
  min-width: 0;
}

.fp-top {
  display: flex;
  align-items: center;
  gap: 6px;
}

.fp-kind {
  flex: none;
  padding: 1px 5px;
  border-radius: 4px;
  background: var(--deck-chip-bg);
  color: var(--deck-text-2);
  font-size: 10.5px;
}

.fp-top strong {
  color: var(--deck-text-1);
  font-size: 12px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.fp-time {
  margin-left: auto;
  flex: none;
  color: var(--deck-text-3);
  font-size: 10.5px;
}

.fp-sub {
  margin-top: 2px;
  color: var(--deck-text-3);
  font-size: 11px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.fp-reconnect-btn {
  flex: none;
  padding: 2px 8px;
  border: 1px solid rgb(34 211 238 / 45%);
  border-radius: 6px;
  background: rgb(34 211 238 / 12%);
  color: var(--deck-cyan);
  font-size: 11px;
  font-weight: 600;
  cursor: pointer;
}

.fp-reconnect-btn:hover {
  background: var(--deck-cyan);
  color: #090d16;
}

/* --- Effect 9: Flowing Light-Rail Audit Timeline --- */
.timeline-stage {
  position: relative;
  padding: 9px 12px 10px 24px;
}

.timeline-rail {
  position: absolute;
  left: 14px;
  top: 10px;
  bottom: 10px;
  width: 2px;
  background: var(--deck-border);
  overflow: hidden;
}

.timeline-beam {
  display: block;
  width: 100%;
  height: 54px;
  background: linear-gradient(180deg, transparent, #22d3ee, #d4af37, transparent);
  animation: railSweep 3.4s linear infinite;
}

@keyframes railSweep {
  0% { transform: translateY(-60px); }
  100% { transform: translateY(240px); }
}

.timeline-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.tl-item {
  position: relative;
}

.tl-node {
  position: absolute;
  left: -13.5px;
  top: 5px;
  width: 7.5px;
  height: 7.5px;
  border-radius: 50%;
  background: #22d3ee;
  box-shadow: 0 0 6px rgb(34 211 238 / 65%);
}

.tl-node.is-err {
  background: #ef4444;
  box-shadow: 0 0 6px rgb(239 68 68 / 65%);
}

.tl-head {
  display: flex;
  align-items: center;
  gap: 6px;
}

.tl-method {
  flex: none;
  padding: 1px 5px;
  border-radius: 4px;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 10px;
  font-weight: 700;
  background: var(--deck-surface-elevated);
  color: var(--deck-text-2);
}

.tl-method.m-post { color: #34d399; background: rgb(16 185 129 / 14%); }
.tl-method.m-put,
.tl-method.m-patch { color: #fbbf24; background: rgb(245 158 11 / 14%); }
.tl-method.m-delete { color: #f87171; background: rgb(239 68 68 / 14%); }

.tl-desc {
  color: var(--deck-text-1);
  font-size: 12px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tl-time {
  margin-left: auto;
  flex: none;
  color: var(--deck-text-3);
  font-size: 10.5px;
}

.tl-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-top: 2px;
  color: var(--deck-text-3);
  font-size: 10.5px;
}

.tl-err-code {
  color: #f87171;
  font-weight: 600;
}

.timeline-empty {
  padding: 20px 14px;
  color: var(--deck-text-3);
  font-size: 12px;
}

@media (prefers-reduced-motion: reduce) {
  .timeline-beam {
    animation: none !important;
  }
}
</style>
