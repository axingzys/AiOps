<template>
  <div class="nd-monitor-tab">
    <div v-if="device.status === 'disabled'" class="asset-table-panel nd-onboarding-banner">
      <div class="nd-onboarding-copy">
        <strong>尚未启用 SNMP 监控采集</strong>
        <p>绑定只读 SNMP 凭据后即可自动采集整机 CPU、内存、温度、风扇电源以及所有物理与逻辑接口流量。</p>
      </div>
      <el-button
        v-if="detail.canConfigure"
        class="asset-primary-action"
        @click="emit('open-settings', 'snmp')"
      >
        配置 SNMP 采集
      </el-button>
    </div>

    <el-alert
      v-if="device.lastError"
      class="nd-alert"
      :title="`最近一次采集异常：${device.lastError}`"
      type="warning"
      :closable="false"
      show-icon
    />
    <el-alert
      v-if="device.truncated"
      class="nd-alert"
      title="设备接口数量达到单轮采集上限，优先保留关键接口与活跃业务口"
      type="info"
      :closable="false"
      show-icon
    />

    <NetworkDeviceHealth
      :device-id="device.id"
      :health="device.health"
      :status="device.status"
      :certificate="detail.telemetry?.certificate"
      :inspection="detail.telemetry?.inspection"
    />

    <section class="asset-table-panel nd-port-workspace" aria-label="面板端口与接口流量">
      <div v-if="portStrip.items.length" class="nd-faceplate">
        <div class="nd-faceplate-head">
          <div class="nd-faceplate-title">
            <h3>面板端口矩阵</h3>
            <span class="nd-faceplate-summary">
              共 {{ allPorts.length }} 个接口 · 在线 {{ upPortCount }} · 关键 {{ device.keyCount }}
              <template v-if="device.keyAbnormal"> · <em class="is-danger">{{ device.keyAbnormal }} 个关键口异常</em></template>
            </span>
          </div>
          <div class="nd-faceplate-legend">
            <span><i class="led is-up" />在线</span>
            <span><i class="led is-down-key" />关键口中断</span>
            <span><i class="led is-warn" />降速/错包</span>
            <span><i class="led is-idle" />未连接</span>
            <el-button
              v-if="portStrip.hiddenCount > 0 || stripExpanded"
              link
              type="primary"
              size="small"
              @click="stripExpanded = !stripExpanded"
            >
              {{ stripExpanded ? '收起次要接口' : `展开其余 ${portStrip.hiddenCount} 个接口` }}
            </el-button>
          </div>
        </div>

        <div class="nd-port-grid" role="list">
          <button
            v-for="port in portStrip.items"
            :key="portKey(port)"
            type="button"
            role="listitem"
            class="nd-port-tile"
            :class="{
              'is-selected': selected === port.index,
              'is-key': port.key,
              'is-danger': port.key && port.state === 'down'
            }"
            :title="portTooltip(port)"
            @click="selectPort(port.index)"
          >
            <span class="nd-port-tile-top">
              <i class="led" :class="portLedClass(port)" />
              <span class="nd-port-short">{{ compactPortLabel(port.name, port.index) }}</span>
              <span v-if="port.key" class="nd-key-mark">关键</span>
            </span>
            <span class="nd-port-rate">{{ portTileSubtext(port) }}</span>
          </button>
        </div>
      </div>

      <div ref="trendPanel" class="nd-trend-block">
        <header class="nd-section-header">
          <div class="nd-trend-heading">
            <h3>接口趋势</h3>
            <el-radio-group v-model="metric" size="small" aria-label="趋势指标">
              <el-radio-button value="traffic">流量</el-radio-button>
              <el-radio-button value="utilization">利用率</el-radio-button>
              <el-radio-button value="packets">错误与丢弃</el-radio-button>
              <el-radio-button value="nonunicast">广播与组播</el-radio-button>
            </el-radio-group>
          </div>
          <div class="nd-trend-controls">
            <el-select
              v-model="selected"
              filterable
              placeholder="选择接口"
              aria-label="选择趋势接口"
              class="nd-port-select"
              @change="selectPort"
            >
              <el-option
                v-if="trendEvent && !selectablePorts.some(port => port.index === trendEvent?.interfaceIndex)"
                :label="trendEvent.interfaceName || String(trendEvent.interfaceIndex)"
                :value="trendEvent.interfaceIndex"
              />
              <el-option
                v-for="port in selectablePorts"
                :key="port.index"
                :label="portOptionLabel(port)"
                :value="port.index"
              />
            </el-select>
            <el-button
              v-if="selectedPort && detail.canManage"
              size="small"
              :type="selectedPort.key ? 'warning' : 'default'"
              plain
              :loading="changingPort === selectedPort.index"
              @click="toggleKey(selectedPort)"
            >
              {{ selectedPort.key ? '取消关键口' : '设为关键口' }}
            </el-button>
            <el-radio-group v-model="range" size="small" aria-label="趋势时间范围">
              <el-radio-button value="1h">近 1 小时</el-radio-button>
              <el-radio-button value="24h">近 24 小时</el-radio-button>
              <el-radio-button value="7d">近 7 天</el-radio-button>
            </el-radio-group>
          </div>
        </header>

        <div v-if="selectedPort" class="nd-selected-port-bar">
          <span class="nd-selected-name">{{ portName(selectedPort) }}</span>
          <el-tag :type="portTone[selectedPort.state]" size="small" effect="plain">
            {{ portLabel[selectedPort.state] }}
          </el-tag>
          <span v-if="selectedPort.speed">协商速率 {{ bitRate(selectedPort.speed) }}</span>
          <span v-if="selectedPort.zone">安全域 {{ selectedPort.zone }}</span>
          <span v-if="selectedPort.ipAddresses?.length">IP {{ selectedPort.ipAddresses.join(' / ') }}</span>
          <span v-if="selectedPort.alias" class="nd-muted">{{ selectedPort.alias }}</span>
        </div>

        <div v-if="trendEvent" class="nd-trend-event">
          <el-tag :type="trendEvent.kind === 'down' ? 'danger' : 'success'" size="small" effect="plain">
            {{ trendEvent.kind === 'down' ? '掉线回放' : '恢复回放' }}
          </el-tag>
          <span>{{ trendEvent.interfaceName || trendEvent.interfaceIndex }}</span>
          <span>{{ timeText(trendEvent.occurredAt) }}</span>
          <el-button link type="primary" @click="emit('clear-event', selected)">返回实时趋势</el-button>
        </div>

        <el-alert v-if="trendError" :title="trendError" :closable="false" type="error" show-icon />
        <div v-else class="nd-chart-wrap">
          <NetworkDeviceTraffic
            v-loading="trendLoading"
            :points="points"
            :metric="metric"
            :event="trendEvent"
            :needs-key="!trendEvent && metric !== 'traffic' && !selectablePorts.some(port => port.index === selected && port.key)"
          />
        </div>
      </div>

      <div class="nd-port-table-block">
        <header class="nd-section-header">
          <div class="nd-table-heading">
            <h3>接口明细表</h3>
            <el-radio-group v-model="portFilter" size="small" aria-label="接口筛选">
              <el-radio-button value="all">全部 ({{ allPorts.length }})</el-radio-button>
              <el-radio-button value="key">关键接口 ({{ device.keyCount }})</el-radio-button>
              <el-radio-button value="up">在线 ({{ upPortCount }})</el-radio-button>
              <el-radio-button value="issue">异常 / 丢包 / 降速 ({{ issuePortCount }})</el-radio-button>
            </el-radio-group>
          </div>
          <el-input
            v-model.trim="portKeyword"
            clearable
            :prefix-icon="Search"
            placeholder="筛选接口名、IP、安全域或描述"
            aria-label="筛选接口"
            class="nd-port-search"
          />
        </header>

        <el-table
          :data="filteredPorts"
          :row-key="portKey"
          :row-class-name="portRowClass"
          class="asset-list-table"
          empty-text="暂无符合条件的接口样本"
          @row-click="handleRowClick"
        >
          <el-table-column label="接口" min-width="235" show-overflow-tooltip>
            <template #default="{ row }">
              <div class="nd-port-title-row">
                <el-button
                  link
                  type="primary"
                  :disabled="row.state === 'missing'"
                  @click.stop="selectPort(row.index)"
                >
                  {{ portName(row) }}
                </el-button>
                <el-tag v-if="row.key" size="small" effect="plain" class="nd-tag">关键</el-tag>
                <el-tag v-if="row.zone" size="small" type="info" effect="plain" class="nd-tag">{{ row.zone }}</el-tag>
              </div>
              <div v-if="row.alias" class="nd-subtext">{{ row.alias }}</div>
              <div v-if="row.ipAddresses?.length" class="nd-subtext nd-mono">{{ row.ipAddresses.join(' · ') }}</div>
              <div v-if="row.trunkName || row.pppoeDialer" class="nd-subtext">
                <span v-if="row.trunkName">{{ row.trunkName }} ({{ row.trunkStatus }})</span>
                <span v-if="row.trunkName && row.pppoeDialer"> · </span>
                <span v-if="row.pppoeDialer">PPPoE: {{ row.pppoeDialer }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="链路状态" width="108">
            <template #default="{ row }">
              <el-tag :type="portTone[row.state as NetworkPortState]" size="small" effect="plain">
                {{ portLabel[row.state as NetworkPortState] }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="速率" min-width="120">
            <template #default="{ row }">
              <span class="nd-tabular">{{ row.speed ? bitRate(row.speed) : '—' }}</span>
              <el-tag v-if="row.speedDowngraded" type="warning" size="small" effect="plain" class="nd-tag">降速</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="进流量" min-width="108">
            <template #default="{ row }"><span class="nd-tabular">{{ bitRate(row.inBps) }}</span></template>
          </el-table-column>
          <el-table-column label="出流量" min-width="108">
            <template #default="{ row }"><span class="nd-tabular">{{ bitRate(row.outBps) }}</span></template>
          </el-table-column>
          <el-table-column label="利用率 / 24h峰" min-width="128">
            <template #default="{ row }">
              <div class="nd-tabular">{{ utilizationText(row) }}</div>
              <div v-if="row.peakUtilization24h != null" class="nd-subtext nd-tabular">
                峰 {{ Number(row.peakUtilization24h.toFixed(2)) }}%
              </div>
            </template>
          </el-table-column>
          <el-table-column label="错误包" min-width="112">
            <template #default="{ row }">
              <div class="nd-tabular">{{ packetRate(row.errorRate) }}</div>
              <div v-if="totalPacketCounter(row.inErrorsTotal, row.outErrorsTotal) > 0" class="nd-subtext nd-tabular">
                累计 {{ countText(totalPacketCounter(row.inErrorsTotal, row.outErrorsTotal)) }}
              </div>
            </template>
          </el-table-column>
          <el-table-column label="丢弃包" min-width="112">
            <template #default="{ row }">
              <div class="nd-tabular">{{ packetRate(row.discardRate) }}</div>
              <div v-if="totalPacketCounter(row.inDiscardsTotal, row.outDiscardsTotal) > 0" class="nd-subtext nd-tabular">
                累计 {{ countText(totalPacketCounter(row.inDiscardsTotal, row.outDiscardsTotal)) }}
              </div>
            </template>
          </el-table-column>
          <el-table-column v-if="detail.canManage" label="关键监控" width="106" fixed="right" align="right">
            <template #default="{ row }">
              <el-button
                link
                type="primary"
                :loading="changingPort === row.index"
                @click.stop="toggleKey(row)"
              >
                {{ row.key ? '取消关键' : '设为关键' }}
              </el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>
    </section>

    <NetworkLinkAlerts
      :key="device.id"
      :device-id="device.id"
      :events="detail.linkEvents || []"
      :device-alerts="detail.deviceAlerts || []"
      :alert-policy="detail.alertPolicy"
      :channel-id="detail.linkChannelId || 0"
      :can-configure="!!detail.canConfigureLinkAlerts"
      external-configure
      @view="viewLinkTrend"
      @configure="emit('open-settings', 'alerts')"
      @changed="emit('refresh', true)"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { Search } from '@element-plus/icons-vue'
import {
  getNetworkTraffic,
  saveNetworkKeyInterface,
  type NetworkLinkEvent,
  type NetworkMonitorDetail,
  type NetworkMonitoringDevice,
  type NetworkPort,
  type NetworkPortState,
  type NetworkTrafficPoint,
  type NetworkTrafficRange,
  type NetworkTrendMetric
} from '@/api/networkDeviceMonitoring'
import NetworkDeviceHealth from '@/views/monitor/network-device/NetworkDeviceHealth.vue'
import NetworkDeviceTraffic from '@/views/monitor/network-device/NetworkDeviceTraffic.vue'
import NetworkLinkAlerts from '@/views/monitor/network-device/NetworkLinkAlerts.vue'
import {
  bitRate,
  countText,
  defaultNetworkPort,
  packetRate,
  portLabel,
  portName,
  portTone,
  timeText,
  utilizationText
} from '@/views/monitor/network-device/presentation'
import {
  compactPortLabel,
  hasPortAttention,
  selectPortStripItems,
  totalPacketCounter,
  type NetworkSettingsSection
} from './networkDeviceModel'

const props = defineProps<{
  device: NetworkMonitoringDevice
  detail: NetworkMonitorDetail
  initialInterface?: number
  eventId?: number
}>()

const emit = defineEmits<{
  refresh: [background?: boolean]
  'open-settings': [section: NetworkSettingsSection]
  'select-event': [event: NetworkLinkEvent]
  'clear-event': [interfaceIndex?: number]
}>()

const stripExpanded = ref(false)
const portFilter = ref<'all' | 'key' | 'up' | 'issue'>('all')
const portKeyword = ref('')
const allPorts = computed(() => props.device.ports || [])
const upPortCount = computed(() => allPorts.value.filter(port => port.state === 'up').length)
const issuePortCount = computed(() => allPorts.value.filter(hasPortAttention).length)
const portStrip = computed(() => selectPortStripItems(allPorts.value, stripExpanded.value))

const filteredPorts = computed(() => {
  const term = portKeyword.value.toLowerCase()
  return allPorts.value
    .filter(port => {
      if (portFilter.value === 'key' && !port.key) return false
      if (portFilter.value === 'up' && port.state !== 'up') return false
      if (portFilter.value === 'issue' && !hasPortAttention(port)) return false
      if (!term) return true
      const haystack = [
        port.name,
        port.alias,
        port.zone,
        port.trunkName,
        port.pppoeDialer,
        ...(port.ipAddresses || [])
      ].filter(Boolean).join(' ').toLowerCase()
      return haystack.includes(term)
    })
    .sort((a, b) => Number(b.key) - Number(a.key) || a.index - b.index)
})

const selectablePorts = computed(() => {
  const usable = allPorts.value.filter(port => port.state !== 'missing')
  return Array.from(new Map(usable.map(port => [port.index, port])).values())
})

const portKey = (port: NetworkPort) => `${port.index}:${port.name}`
const selected = ref<number>()
const selectedPort = computed(() => allPorts.value.find(port => port.index === selected.value))
const range = ref<NetworkTrafficRange>('1h')
const metric = ref<NetworkTrendMetric>('traffic')
const trendPanel = ref<HTMLElement>()
const trendEvent = ref<NetworkLinkEvent | null>(null)
const points = ref<NetworkTrafficPoint[]>([])
const trendError = ref('')
const trendLoading = ref(false)
let trendRequest = 0

const portPreferenceKey = () => `opshub:network-device-port:${props.device.id}`

function savedPort(ports: NetworkPort[]) {
  try {
    const preference = sessionStorage.getItem(portPreferenceKey())
    return ports.find(port => portKey(port) === preference)
  } catch {
    return undefined
  }
}

function resolveDefaultSelection() {
  const options = selectablePorts.value
  if (props.initialInterface && options.some(port => port.index === props.initialInterface)) {
    selected.value = props.initialInterface
    return
  }
  if (props.eventId && props.initialInterface) {
    selected.value = props.initialInterface
    return
  }
  if (selected.value == null || !options.some(port => port.index === selected.value)) {
    const preferred = savedPort(options) ?? defaultNetworkPort(options)
    selected.value = preferred?.index
  }
}

function selectPort(index: number | undefined) {
  if (index == null) return
  const port = selectablePorts.value.find(option => option.index === index)
  if (!port) return
  selected.value = port.index
  if (props.eventId) {
    emit('clear-event', port.index)
  }
  try {
    sessionStorage.setItem(portPreferenceKey(), portKey(port))
  } catch {
    // Ignore restricted sessionStorage environments.
  }
}

function handleRowClick(row: NetworkPort) {
  if (row.state !== 'missing') {
    selectPort(row.index)
  }
}

function portRowClass({ row }: { row: NetworkPort }) {
  return row.index === selected.value ? 'is-selected-port-row' : ''
}

function portLedClass(port: NetworkPort) {
  if (port.key && (port.state === 'down' || port.state === 'missing')) return 'is-down-key'
  if (port.state === 'up' && hasPortAttention(port)) return 'is-warn'
  if (port.state === 'up') return 'is-up'
  return 'is-idle'
}

function portTileSubtext(port: NetworkPort) {
  if (port.state === 'down') return '中断'
  if (port.state === 'disabled') return '停用'
  const util = utilizationText(port)
  if (util !== '—') return util
  if (port.inBps != null || port.outBps != null) {
    return bitRate(Math.max(port.inBps ?? 0, port.outBps ?? 0))
  }
  return port.speed ? bitRate(port.speed) : '在线'
}

function portOptionLabel(port: NetworkPort) {
  const parts = [portName(port)]
  if (port.key) parts.push('关键')
  if (port.zone) parts.push(port.zone)
  return parts.join(' · ')
}

function portTooltip(port: NetworkPort) {
  const lines = [
    `${portName(port)} (${portLabel[port.state]})`,
    port.ipAddresses?.length ? `IP: ${port.ipAddresses.join(', ')}` : '',
    port.zone ? `区域: ${port.zone}` : '',
    port.speed ? `速率: ${bitRate(port.speed)}` : '',
    `进/出: ${bitRate(port.inBps)} / ${bitRate(port.outBps)}`
  ].filter(Boolean)
  return lines.join('\n')
}

async function loadTrend(background = false) {
  const seq = ++trendRequest
  if (!selected.value) {
    points.value = []
    trendLoading.value = false
    trendError.value = ''
    return
  }
  if (!background) {
    trendLoading.value = true
    points.value = []
  }
  try {
    const result = await getNetworkTraffic(props.device.id, selected.value, range.value, props.eventId)
    if (seq !== trendRequest) return
    points.value = result.points
    trendEvent.value = result.event
    trendError.value = ''
  } catch {
    if (seq === trendRequest) trendError.value = '接口趋势暂不可用，请刷新重试'
  } finally {
    if (seq === trendRequest) trendLoading.value = false
  }
}

async function viewLinkTrend(event: NetworkLinkEvent) {
  metric.value = 'utilization'
  range.value = '1h'
  selected.value = event.interfaceIndex
  emit('select-event', event)
  await nextTick()
  trendPanel.value?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
}

watch(
  [() => props.device.id, () => props.device.ports, () => props.initialInterface, () => props.eventId],
  async ([, , nextInterface, nextEvent], [prevDeviceId, , prevInterface, prevEvent]) => {
    resolveDefaultSelection()
    const contextChanged =
      props.device.id !== prevDeviceId ||
      nextInterface !== prevInterface ||
      nextEvent !== prevEvent
    await loadTrend(!contextChanged)
    if (nextEvent && nextEvent !== prevEvent) {
      await nextTick()
      trendPanel.value?.scrollIntoView?.({ block: 'start' })
    }
  },
  { immediate: true }
)

watch([selected, range], () => {
  void loadTrend()
})

const changingPort = ref<number>()
async function toggleKey(port: NetworkPort) {
  changingPort.value = port.index
  try {
    await saveNetworkKeyInterface(props.device.id, port)
    emit('refresh', true)
  } catch {
    // Error handled by API client.
  } finally {
    changingPort.value = undefined
  }
}
</script>

<style scoped>
.nd-onboarding-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 12px;
  padding: 14px 18px;
  margin-bottom: 12px;
  border-left: 3px solid #d4af37;
}

.nd-onboarding-copy strong {
  display: block;
  color: #0f172a;
  font-size: 14px;
}

.nd-onboarding-copy p {
  margin: 4px 0 0;
  color: #64748b;
  font-size: 13px;
}

.nd-alert {
  margin-bottom: 12px;
}

.nd-port-workspace {
  margin-bottom: 12px;
}

.nd-faceplate {
  padding: 14px 16px;
  background: #f8fafc;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.nd-faceplate-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 10px;
}

.nd-faceplate-title {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 10px;
}

.nd-faceplate-title h3,
.nd-section-header h3 {
  margin: 0;
  font-size: 15px;
  color: #0f172a;
}

.nd-faceplate-summary {
  color: #64748b;
  font-size: 12px;
}

.nd-faceplate-summary em.is-danger {
  font-style: normal;
  font-weight: 600;
  color: #b91c1c;
}

.nd-faceplate-legend {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
  color: #64748b;
  font-size: 12px;
}

.nd-faceplate-legend span {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.led {
  display: inline-block;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex: none;
}

.led.is-up {
  background: #16a34a;
  box-shadow: 0 0 0 2px rgb(22 163 74 / 16%);
}

.led.is-down-key {
  background: #dc2626;
  box-shadow: 0 0 0 2px rgb(220 38 38 / 20%);
}

.led.is-warn {
  background: #d97706;
  box-shadow: 0 0 0 2px rgb(217 119 6 / 18%);
}

.led.is-idle {
  background: #94a3b8;
}

.nd-port-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(122px, 1fr));
  gap: 7px;
}

.nd-port-tile {
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: 4px;
  padding: 7px 9px;
  border: 1px solid #e2e8f0;
  border-radius: 7px;
  background: #fff;
  text-align: left;
  cursor: pointer;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

.nd-port-tile:hover {
  border-color: #94a3b8;
}

.nd-port-tile.is-key {
  border-color: #cbd5e1;
}

.nd-port-tile.is-danger {
  border-color: #fca5a5;
  background: #fef2f2;
}

.nd-port-tile.is-selected {
  border-color: #2563eb;
  background: #eff6ff;
  box-shadow: 0 0 0 1px #2563eb;
}

.nd-port-tile-top {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.nd-port-short {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: #0f172a;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 12px;
  font-weight: 600;
}

.nd-key-mark {
  flex: none;
  padding: 0 4px;
  border-radius: 3px;
  background: #fef3c7;
  color: #92400e;
  font-size: 10px;
  font-weight: 600;
  line-height: 1.5;
}

.nd-port-rate {
  color: #64748b;
  font-size: 11.5px;
  font-variant-numeric: tabular-nums;
}

.nd-trend-block {
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.nd-section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px;
  padding: 12px 16px;
}

.nd-trend-heading,
.nd-trend-controls,
.nd-table-heading {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

.nd-port-select {
  width: min(230px, 100%);
}

.nd-selected-port-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  padding: 0 16px 10px;
  color: #475569;
  font-size: 12.5px;
}

.nd-selected-name {
  color: #0f172a;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-weight: 600;
}

.nd-muted {
  color: #64748b;
}

.nd-trend-event {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  padding: 0 16px 10px;
  color: #475569;
  font-size: 13px;
}

.nd-chart-wrap {
  padding: 0 8px 10px;
}

.nd-port-search {
  width: min(240px, 100%);
}

.nd-port-title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}

.nd-tag {
  margin-left: 4px;
}

.nd-subtext {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.nd-mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.nd-tabular {
  font-variant-numeric: tabular-nums;
}

:deep(.is-selected-port-row > td.el-table__cell) {
  background-color: #f0f7ff !important;
}
</style>
