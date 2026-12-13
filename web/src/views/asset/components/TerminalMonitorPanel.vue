<template>
  <div class="terminal-monitor">
    <header class="monitor-header">
      <div class="monitor-heading-row">
        <h2><Monitor aria-hidden="true" />主机监控</h2>
        <div class="monitor-actions">
          <button
            type="button"
            class="monitor-icon-button"
            :disabled="!connected || status === 'unsupported'"
            :aria-label="paused ? '恢复监控采样' : '暂停监控采样'"
            :title="paused ? '恢复采样' : '暂停采样'"
            @click="$emit('togglePause')"
          ><VideoPlay v-if="paused" aria-hidden="true" /><VideoPause v-else aria-hidden="true" /></button>
          <button type="button" class="monitor-icon-button" aria-label="关闭主机监控" title="收起监控" @click="$emit('close')">
            <Close aria-hidden="true" />
          </button>
        </div>
      </div>
      <div class="monitor-host" :title="hostName || hostAddress">{{ hostName || hostAddress || '当前主机' }}</div>
      <div class="monitor-address" :title="hostAddress">{{ hostAddress || '等待主机连接' }}</div>
      <div class="monitor-update-row">
        <span class="monitor-status" :class="`is-${state.tone}`" role="status">
          <span class="status-dot" aria-hidden="true" />{{ state.label }}
        </span>
        <span class="monitor-updated" :title="snapshot?.sampledAt">{{ updatedAt }}</span>
      </div>
    </header>

    <div class="monitor-scroll" tabindex="0" aria-label="监控指标">
      <p v-if="state.detail" class="monitor-notice" :class="`is-${state.tone}`">{{ state.detail }}</p>

      <section class="monitor-section" aria-label="主机概况">
        <h3><Monitor aria-hidden="true" />主机概况</h3>
        <dl v-if="snapshot?.system" class="monitor-facts">
          <div><dt>主机名</dt><dd :title="snapshot.system.hostname">{{ snapshot.system.hostname || '—' }}</dd></div>
          <div><dt>运行时间</dt><dd>{{ formatMonitorUptime(snapshot.system.uptimeSeconds) }}</dd></div>
          <div><dt>操作系统</dt><dd :title="snapshot.system.os">{{ snapshot.system.os || '—' }}</dd></div>
          <div><dt>系统架构</dt><dd>{{ snapshot.system.architecture || '—' }}</dd></div>
        </dl>
        <p v-else class="monitor-empty">{{ emptyLabel('system') }}</p>
        <p v-if="snapshot?.errors?.system" class="section-error">{{ snapshot.errors.system }}</p>
      </section>

      <section class="monitor-section" aria-label="网络">
        <div class="section-heading"><h3><Sort aria-hidden="true" />网络</h3><span v-if="network.length" class="monitor-muted">{{ network.length }} 个网卡</span></div>
        <table v-if="network.length" class="network-table">
          <thead><tr><th scope="col">网卡</th><th scope="col">↑ 上传</th><th scope="col">↓ 下载</th></tr></thead>
          <tbody><tr v-for="item in visibleNetwork" :key="item.name"><th scope="row" :title="item.name">{{ item.name }}</th><td>{{ formatMonitorRate(item.transmitBytesPerSecond) }}</td><td>{{ formatMonitorRate(item.receiveBytesPerSecond) }}</td></tr></tbody>
        </table>
        <p v-else class="monitor-empty">{{ snapshot?.network ? '暂无可用网卡' : emptyLabel('network') }}</p>
        <button v-if="network.length > primaryNetwork.length" type="button" class="monitor-text-button" :aria-expanded="showAllNetwork" @click="showAllNetwork = !showAllNetwork">{{ showAllNetwork ? '收起网卡' : `查看全部 ${network.length} 个网卡` }}<ArrowUp v-if="showAllNetwork" aria-hidden="true" /><ArrowDown v-else aria-hidden="true" /></button>
        <p v-if="snapshot?.errors?.network" class="section-error">{{ snapshot.errors.network }}</p>
      </section>

      <section class="monitor-section" aria-label="CPU 与负载">
        <div class="section-heading"><h3><Cpu aria-hidden="true" />CPU 与负载</h3><span v-if="snapshot?.cpu" class="monitor-muted">{{ snapshot.cpu.cores }} 核</span></div>
        <template v-if="snapshot?.cpu">
          <div class="metric-heading">
            <span class="monitor-muted">总使用率</span>
            <strong class="metric-number" :class="usageTone(snapshot.cpu.usagePercent)">{{ snapshot.cpu.usagePercent == null ? '采样中' : formatMonitorPercent(snapshot.cpu.usagePercent) }}</strong>
          </div>
          <div class="cpu-chart" role="img" :aria-label="`最近 60 秒 CPU 使用率趋势，当前 ${snapshot.cpu.usagePercent == null ? '采样中' : formatMonitorPercent(snapshot.cpu.usagePercent)}`">
            <svg viewBox="0 0 280 50" preserveAspectRatio="none" aria-hidden="true">
              <path class="chart-guide" d="M0,4 H280 M0,25 H280 M0,46 H280" />
              <path v-for="(path, index) in cpuPaths" :key="index" class="chart-line" :d="path" />
            </svg>
            <span v-if="!cpuHasTrend" class="chart-waiting">等待更多采样</span>
          </div>
          <div class="chart-labels"><span>60 秒前</span><span>最近采样</span></div>
          <dl class="load-grid">
            <div><dt>1 分钟负载</dt><dd>{{ formatLoad(snapshot.cpu.load1) }}</dd></div>
            <div><dt>5 分钟</dt><dd>{{ formatLoad(snapshot.cpu.load5) }}</dd></div>
            <div><dt>15 分钟</dt><dd>{{ formatLoad(snapshot.cpu.load15) }}</dd></div>
          </dl>
          <p v-if="(snapshot.cpu.usagePercent ?? 0) >= 90" class="usage-warning">CPU 使用率较高</p>
        </template>
        <p v-else class="monitor-empty">{{ emptyLabel('cpu') }}</p>
        <p v-if="snapshot?.errors?.cpu" class="section-error">{{ snapshot.errors.cpu }}</p>
      </section>

      <section class="monitor-section" aria-label="内存">
        <div class="section-heading"><h3><Coin aria-hidden="true" />内存</h3><strong :class="usageTone(memoryPercent)">{{ formatMonitorPercent(memoryPercent) }}</strong></div>
        <template v-if="snapshot?.memory">
          <div class="usage-bar" role="progressbar" aria-label="内存使用率" :aria-valuenow="memoryPercent ?? undefined" aria-valuemin="0" aria-valuemax="100" :aria-valuetext="formatMonitorPercent(memoryPercent)"><span :class="usageTone(memoryPercent)" :style="{ width: `${memoryPercent ?? 0}%` }" /></div>
          <div class="capacity-row"><span>{{ formatMonitorBytes(snapshot.memory.usedBytes) }} <span class="monitor-muted">/ {{ formatMonitorBytes(snapshot.memory.totalBytes) }}</span></span><span class="monitor-muted">已用 / 总量</span></div>
          <div class="available-row">可用 <span>{{ formatMonitorBytes(snapshot.memory.availableBytes) }}</span></div>
          <p v-if="(memoryPercent ?? 0) >= 90" class="usage-warning">内存使用率较高</p>
          <details class="monitor-details">
            <summary>缓存与 Swap</summary>
            <dl class="detail-facts">
              <div><dt>缓存</dt><dd>{{ formatMonitorBytes(snapshot.memory.cachedBytes) }}</dd></div>
              <div><dt>Swap 已用 / 总量</dt><dd>{{ snapshot.memory.swapTotalBytes === 0 ? '未启用' : `${formatMonitorBytes(snapshot.memory.swapUsedBytes)} / ${formatMonitorBytes(snapshot.memory.swapTotalBytes)}` }}</dd></div>
            </dl>
          </details>
        </template>
        <p v-else class="monitor-empty">{{ emptyLabel('memory') }}</p>
        <p v-if="snapshot?.errors?.memory" class="section-error">{{ snapshot.errors.memory }}</p>
      </section>

      <section class="monitor-section" aria-label="磁盘">
        <div class="section-heading"><h3><Files aria-hidden="true" />磁盘</h3><span class="monitor-muted">30 秒刷新</span></div>
        <div v-for="disk in visibleDisks" :key="disk.mount" class="disk-item">
          <div class="disk-heading"><span class="disk-mount" :title="`${disk.mount} · ${disk.filesystem}`">{{ disk.mount }}</span><strong :class="usageTone(disk.usagePercent)">{{ formatMonitorPercent(disk.usagePercent) }}</strong></div>
          <div class="usage-bar" role="progressbar" :aria-label="`${disk.mount} 磁盘使用率`" :aria-valuenow="disk.usagePercent" aria-valuemin="0" aria-valuemax="100"><span :class="usageTone(disk.usagePercent)" :style="{ width: formatMonitorPercent(disk.usagePercent) }" /></div>
          <div class="capacity-row"><span>{{ formatMonitorBytes(disk.usedBytes) }} <span class="monitor-muted">/ {{ formatMonitorBytes(disk.totalBytes) }}</span></span><span class="monitor-muted">已用 / 总量</span></div>
          <div class="available-row">可用 <span>{{ formatMonitorBytes(disk.availableBytes) }}</span></div>
          <p v-if="disk.usagePercent >= 90" class="usage-warning">磁盘空间不足</p>
        </div>
        <p v-if="!disks.length" class="monitor-empty">{{ snapshot?.disks ? '暂无可用磁盘' : emptyLabel('disks') }}</p>
        <button v-if="disks.length > 2" type="button" class="monitor-text-button" :aria-expanded="showAllDisks" @click="showAllDisks = !showAllDisks">{{ showAllDisks ? '收起磁盘' : `查看全部 ${disks.length} 个挂载点` }}<ArrowUp v-if="showAllDisks" aria-hidden="true" /><ArrowDown v-else aria-hidden="true" /></button>
        <p v-if="snapshot?.errors?.disks" class="section-error">{{ snapshot.errors.disks }}</p>
        <p v-if="diskStale" class="section-error">磁盘数据已过期，等待更新</p>
      </section>
      <p class="monitor-footnote">CPU、内存与网络每 3 秒采样</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ArrowDown, ArrowUp, Close, Coin, Cpu, Files, Monitor, Sort, VideoPause, VideoPlay } from '@element-plus/icons-vue'
import {
  formatMonitorBytes, formatMonitorPercent, formatMonitorRate, formatMonitorUptime,
  monitorCPUPaths, monitorPercent, primaryMonitorInterfaces,
  type TerminalMonitorHistoryPoint, type TerminalMonitorSnapshot, type TerminalMonitorStatus,
} from '../terminalMonitor'

const props = withDefaults(defineProps<{
  hostName: string
  hostAddress: string
  connected: boolean
  paused: boolean
  pauseReason?: string
  status: TerminalMonitorStatus
  message?: string
  snapshot?: TerminalMonitorSnapshot
  history: TerminalMonitorHistoryPoint[]
}>(), { pauseReason: '', message: '' })

defineEmits<{ close: []; togglePause: [] }>()
const showAllNetwork = ref(false)
const showAllDisks = ref(false)
const now = ref(Date.now())
let clock: ReturnType<typeof setInterval> | undefined
onMounted(() => { clock = setInterval(() => { now.value = Date.now() }, 1000) })
onUnmounted(() => { if (clock) clearInterval(clock) })

const stale = computed(() => Boolean(props.snapshot && now.value - Date.parse(props.snapshot.sampledAt) > 15_000))
const diskStale = computed(() => Boolean(props.snapshot?.disksSampledAt && now.value - Date.parse(props.snapshot.disksSampledAt) > 65_000))
const state = computed(() => {
  if (!props.connected) return { label: '连接已断开', tone: 'muted', detail: props.snapshot ? '采样已停止，以下为断开前的数据。' : '连接主机后开始采样。' }
  if (props.paused) return { label: '已暂停', tone: 'muted', detail: props.pauseReason || '采样已暂停，点击顶部恢复按钮继续。' }
  if (props.status === 'unsupported') return { label: '暂不支持', tone: 'warning', detail: props.message || '当前系统暂不支持监控采集。' }
  if (props.status === 'error') return { label: '采集异常', tone: 'warning', detail: `监控暂不可用。${props.message || '正在等待恢复，已有数据仅供参考。'}` }
  if (stale.value) return { label: '数据已过期', tone: 'warning', detail: '超过 15 秒未收到新数据，以下为最近一次采样。' }
  if (props.status === 'idle' || props.status === 'loading') return { label: '采集中', tone: 'muted', detail: '' }
  if (Object.keys(props.snapshot?.errors || {}).length) return { label: '部分指标不可用', tone: 'warning', detail: '' }
  return { label: '实时更新', tone: 'success', detail: '' }
})
const updatedAt = computed(() => {
  if (!props.snapshot) return '尚未采样'
  const date = new Date(props.snapshot.sampledAt)
  return Number.isFinite(date.getTime()) ? `更新于 ${date.toLocaleTimeString('zh-CN', { hour12: false })}` : '更新时间未知'
})
const memoryPercent = computed(() => monitorPercent(props.snapshot?.memory?.usedBytes, props.snapshot?.memory?.totalBytes))
const cpuPaths = computed(() => monitorCPUPaths(props.history, props.snapshot?.sampledAt || ''))
const cpuHasTrend = computed(() => cpuPaths.value.some(path => path.includes(' L')))
const network = computed(() => props.snapshot?.network || [])
const primaryNetwork = computed<ReturnType<typeof primaryMonitorInterfaces>>(previous => primaryMonitorInterfaces(network.value, previous))
const visibleNetwork = computed(() => showAllNetwork.value ? network.value : primaryNetwork.value)
const disks = computed(() => [...(props.snapshot?.disks || [])].sort((a, b) => a.mount === '/' ? -1 : b.mount === '/' ? 1 : a.mount.localeCompare(b.mount)))
const visibleDisks = computed(() => showAllDisks.value ? disks.value : disks.value.slice(0, 2))
const formatLoad = (value: number) => Number.isFinite(value) ? value.toFixed(2) : '—'
const usageTone = (value: number | null | undefined) => value != null && value >= 90 ? 'usage-critical' : value != null && value >= 80 ? 'usage-elevated' : ''
function emptyLabel(section: string) {
  if (props.snapshot?.errors?.[section]) return '暂不可用'
  return props.connected && !props.paused && (props.status === 'loading' || props.status === 'idle') ? '正在采集…' : '暂不可用'
}
</script>

<style scoped>
.terminal-monitor {
  --monitor-bg: #252526;
  --monitor-surface: #29292c;
  --monitor-border: #3c3c40;
  --monitor-text: #e1e3e7;
  --monitor-muted: #a9adb5;
  --monitor-accent: #78b7ff;
  --monitor-success: #62d3b5;
  --monitor-warning: #efc779;
  --monitor-danger: #ff9b9b;
  --monitor-track: #414148;
  --monitor-hover: #36363b;
  display: flex;
  flex-direction: column;
  width: 320px;
  max-width: 100%;
  height: 100%;
  min-width: 0;
  min-height: 0;
  color: var(--monitor-text);
  background: var(--monitor-bg);
  box-sizing: border-box;
  font-size: 12px;
  line-height: 1.5;
  font-variant-numeric: tabular-nums;
}
.terminal-monitor * { box-sizing: border-box; }
.monitor-header { flex: none; padding: 8px 14px 10px; border-bottom: 1px solid var(--monitor-border); }
.monitor-heading-row, .section-heading, .monitor-update-row, .metric-heading, .capacity-row, .disk-heading { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-width: 0; }
h2, h3 { display: flex; align-items: center; gap: 7px; margin: 0; font-size: 13px; font-weight: 600; }
h2 svg, h3 svg { width: 15px; height: 15px; flex: none; color: var(--monitor-accent); }
.monitor-actions { display: flex; gap: 4px; }
.monitor-icon-button { display: inline-flex; align-items: center; justify-content: center; width: 26px; height: 26px; padding: 4px; border: 1px solid transparent; border-radius: 4px; color: var(--monitor-muted); background: transparent; cursor: pointer; }
.monitor-icon-button svg { width: 16px; height: 16px; }
.monitor-icon-button:hover:not(:disabled) { background: var(--monitor-hover); color: var(--monitor-text); }
.monitor-icon-button:disabled { opacity: .45; cursor: default; }
button:focus-visible, summary:focus-visible, .monitor-scroll:focus-visible { outline: 2px solid var(--monitor-accent); outline-offset: -2px; }
.monitor-host { margin-top: 2px; font-size: 13px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.monitor-address { color: var(--monitor-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.monitor-update-row { margin-top: 6px; flex-wrap: wrap; gap: 4px 8px; }
.monitor-status { display: inline-flex; align-items: center; gap: 6px; }
.status-dot { width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.is-success { color: var(--monitor-success); }
.is-warning { color: var(--monitor-warning); }
.is-muted, .monitor-muted, .monitor-updated { color: var(--monitor-muted); }
.monitor-scroll { flex: 1; min-height: 0; overflow: auto; scrollbar-width: thin; scrollbar-color: var(--monitor-track) transparent; overscroll-behavior: contain; padding: 0 14px; }
.monitor-notice { margin: 12px 0 0; padding: 9px 10px; background: var(--monitor-surface); border: 1px solid var(--monitor-border); border-radius: 4px; overflow-wrap: anywhere; }
.monitor-section { padding: 10px 0; border-bottom: 1px solid var(--monitor-border); }
.monitor-section > h3, .section-heading { margin-bottom: 7px; }
.monitor-facts { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 6px 14px; margin: 0; }
.monitor-facts > div { min-width: 0; }
dt { color: var(--monitor-muted); }
dd { margin: 1px 0 0; }
.monitor-facts dd { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.monitor-empty { margin: 7px 0 1px; color: var(--monitor-muted); }
.section-error { margin: 8px 0 0; color: var(--monitor-warning); overflow-wrap: anywhere; }
.metric-number { min-height: 27px; font-size: 21px; line-height: 27px; font-weight: 600; }
.cpu-chart { position: relative; height: 36px; margin-top: 3px; }
.cpu-chart svg { display: block; width: 100%; height: 36px; overflow: hidden; }
.chart-guide { fill: none; stroke: var(--monitor-border); stroke-width: 1; stroke-dasharray: 3 3; }
.chart-line { fill: none; stroke: var(--monitor-accent); stroke-width: 2; stroke-linecap: round; stroke-linejoin: round; vector-effect: non-scaling-stroke; }
.chart-waiting { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; color: var(--monitor-muted); }
.chart-labels { display: flex; justify-content: space-between; margin-top: 2px; color: var(--monitor-muted); }
.load-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 8px; margin: 7px 0 0; }
.load-grid dd { font-size: 14px; }
.usage-bar { height: 5px; margin: 8px 0; overflow: hidden; border-radius: 3px; background: var(--monitor-track); }
.usage-bar > span { display: block; height: 100%; border-radius: inherit; background: var(--monitor-accent); }
.usage-critical { color: var(--monitor-danger); }
.usage-elevated { color: var(--monitor-warning); }
.usage-bar > span.usage-critical { background: var(--monitor-danger); }
.usage-bar > span.usage-elevated { background: var(--monitor-warning); }
.usage-warning { margin: 5px 0 0; color: var(--monitor-danger); }
.capacity-row { flex-wrap: wrap; gap: 2px 8px; }
.available-row { margin-top: 2px; color: var(--monitor-muted); }
.available-row span { margin-left: 4px; color: var(--monitor-text); }
.monitor-details { margin-top: 4px; }
.monitor-details summary { width: fit-content; padding: 3px 0; color: var(--monitor-muted); cursor: pointer; }
.monitor-details summary:hover { color: var(--monitor-text); }
.detail-facts { margin: 6px 0 0; }
.detail-facts > div { display: flex; justify-content: space-between; align-items: baseline; gap: 6px; padding: 3px 0; }
.detail-facts dd { margin: 0; text-align: right; }
.network-table { width: 100%; border-collapse: collapse; table-layout: fixed; }
.network-table th, .network-table td { padding: 6px 0; font-weight: 400; }
.network-table thead th { color: var(--monitor-muted); }
.network-table th:first-child { width: 28%; text-align: left; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.network-table th:not(:first-child), .network-table td { text-align: right; white-space: nowrap; }
.network-table tbody tr + tr { border-top: 1px solid var(--monitor-border); }
.monitor-text-button { display: flex; align-items: center; justify-content: center; gap: 5px; width: 100%; min-height: 28px; margin-top: 8px; padding: 4px; border: 0; border-radius: 3px; background: transparent; color: var(--monitor-accent); font: inherit; cursor: pointer; }
.monitor-text-button svg { width: 12px; height: 12px; }
.monitor-text-button:hover { background: var(--monitor-hover); }
.disk-item + .disk-item { margin-top: 12px; }
.disk-mount { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-family: ui-monospace, monospace; }
.disk-heading strong { flex: none; }
.monitor-footnote { margin: 12px 0 16px; color: var(--monitor-muted); }
@media (pointer: coarse) {
  .monitor-icon-button { width: 44px; height: 44px; }
  .monitor-text-button, .monitor-details summary { min-height: 44px; align-content: center; }
}
</style>
