<template>
  <div v-loading="loading" class="inventory-container" :class="{ 'fit-inventory-tables': fitTableToViewport }">
    <template v-if="hasInventory">
      <div class="inventory-toolbar">
        <div class="inventory-nav" role="tablist" aria-label="Agent采集分类">
          <button
            v-for="option in sectionOptions"
            :key="option.key"
            type="button"
            role="tab"
            :aria-selected="activeSection === option.key"
            :class="{ active: activeSection === option.key }"
            @click="activeSection = option.key"
          >
            <span>{{ option.label }}</span>
            <span v-if="option.count !== null" class="nav-count">{{ option.count }}</span>
          </button>
        </div>
        <span class="collected-at">采集于 {{ currentInventory.collectedAt || '-' }}</span>
      </div>

      <section v-if="activeSection === 'network'" class="inventory-panel">
        <div class="panel-heading">
          <div><h3>网络地址</h3><p>Agent 最近上报的内外网地址及公网 IP 变化</p></div>
        </div>
        <div class="address-grid">
          <div class="address-card">
            <span class="address-label">内网地址</span>
            <div class="address-tags">
              <el-tag v-for="item in currentInventory.privateIps" :key="`private-${item}`" type="info" effect="plain">{{ item }}</el-tag>
              <span v-if="!currentInventory.privateIps.length" class="text-muted">暂无</span>
            </div>
          </div>
          <div class="address-card">
            <span class="address-label">公网地址</span>
            <div class="address-tags">
              <el-tag v-for="item in currentInventory.publicIps" :key="`public-${item}`" type="success" effect="plain">{{ item }}</el-tag>
              <span v-if="!currentInventory.publicIps.length" class="text-muted">暂无</span>
            </div>
          </div>
        </div>

        <div v-if="currentInventory.publicIpHistory.length" class="history-block">
          <div class="history-heading">
            <div><h4>公网 IP 变更历史</h4><span>默认展示最近 3 条</span></div>
            <el-button
              v-if="currentInventory.publicIpHistory.length > 3"
              text
              type="primary"
              @click="historyExpanded = !historyExpanded"
            >
              {{ historyExpanded ? '收起' : `展开全部 ${currentInventory.publicIpHistory.length} 条` }}
            </el-button>
          </div>
          <div class="history-list">
            <div
              v-for="(item, index) in visibleIpHistory"
              :key="`${item.ip}-${item.firstSeenAt}-${index}`"
              class="history-row"
            >
              <div class="history-ip">
                <span class="mono">{{ item.ip || '-' }}</span>
                <el-tag v-if="item.isCurrent" type="success" size="small">当前</el-tag>
              </div>
              <span>首次 {{ item.firstSeenAt || '-' }}</span>
              <span>最近 {{ item.lastSeenAt || '-' }}</span>
              <span>上报 {{ item.seenCount || 0 }} 次</span>
            </div>
          </div>
        </div>
      </section>

      <section v-else-if="activeSection === 'system'" class="inventory-panel">
        <div class="panel-heading"><div><h3>配置摘要</h3><p>操作系统、运行时及 Agent 环境</p></div></div>
        <dl class="config-grid">
          <div v-for="item in configItems" :key="item.label">
            <dt>{{ item.label }}</dt>
            <dd :class="{ mono: item.mono }">{{ item.value }}</dd>
          </div>
        </dl>
      </section>

      <section v-else-if="activeSection === 'storage'" class="inventory-panel panel-stack">
        <div v-for="group in diskGroups" :key="group.key">
          <div class="panel-heading"><div><h3>{{ group.title }}</h3><p>{{ group.description }}</p></div></div>
          <div class="table-shell">
            <el-table :data="group.disks" size="small" max-height="440">
              <el-table-column label="设备" prop="device" min-width="130" show-overflow-tooltip />
              <el-table-column label="挂载点" prop="mountPoint" min-width="160" show-overflow-tooltip />
              <el-table-column label="文件系统" prop="fstype" width="120" />
              <el-table-column label="容量归属" min-width="130">
                <template #default="{ row }">{{ group.key === 'network' ? '网络共享' : row.summaryMountPoint ? '共用 ' + row.summaryMountPoint : '本地文件系统' }}</template>
              </el-table-column>
              <el-table-column label="总容量" min-width="110"><template #default="{ row }">{{ formatBytes(row.total) }}</template></el-table-column>
              <el-table-column label="已用" min-width="110"><template #default="{ row }">{{ formatBytes(row.used) }}</template></el-table-column>
              <el-table-column label="使用率" width="160">
                <template #default="{ row }">
                  <div class="usage-cell"><el-progress :percentage="normalizePercent(row.usage)" :stroke-width="5" :show-text="false" :color="usageColor(row.usage)" /><span>{{ formatPercent(row.usage) }}</span></div>
                </template>
              </el-table-column>
            </el-table>
          </div>
        </div>

        <div v-if="currentInventory.diskHealth.length">
          <div class="panel-heading sub-heading"><div><h3>磁盘健康</h3><p>SMART / NVMe 健康、温度与错误计数</p></div></div>
          <div class="table-shell">
            <el-table :data="currentInventory.diskHealth" size="small" max-height="360">
              <el-table-column label="设备" prop="device" min-width="130" />
              <el-table-column label="类型" prop="type" width="100" />
              <el-table-column label="健康" width="100"><template #default="{ row }"><el-tag :type="row.healthy ? 'success' : 'danger'" size="small">{{ row.healthy ? '正常' : '异常' }}</el-tag></template></el-table-column>
              <el-table-column label="温度" width="110"><template #default="{ row }">{{ formatTemperature(row.temperatureCelsius) }}</template></el-table-column>
              <el-table-column label="Media Errors" width="130"><template #default="{ row }">{{ row.mediaErrors ?? 0 }}</template></el-table-column>
              <el-table-column label="Critical Warning" width="150"><template #default="{ row }">{{ row.criticalWarning ?? 0 }}</template></el-table-column>
              <el-table-column label="信息" prop="message" min-width="180" show-overflow-tooltip />
            </el-table>
          </div>
        </div>
      </section>

      <section v-else-if="activeSection === 'processes'" class="inventory-panel single-table-panel">
        <div class="panel-heading"><div><h3>高占用进程</h3><p>按 CPU 与内存快照排序，单表全宽展示</p></div></div>
        <div ref="tableShell" class="table-shell">
          <el-table :data="currentInventory.topProcesses" size="small" v-bind="tableLayout">
            <el-table-column label="PID" prop="pid" width="90" />
            <el-table-column label="应用/进程" min-width="180" show-overflow-tooltip><template #default="{ row }"><strong>{{ processDisplayName(row) }}</strong></template></el-table-column>
            <el-table-column label="CPU" width="110"><template #default="{ row }">{{ formatPercent(row.cpuPercent) }}</template></el-table-column>
            <el-table-column label="内存" width="110"><template #default="{ row }">{{ formatPercent(row.memoryPercent) }}</template></el-table-column>
            <el-table-column label="命令" min-width="320" show-overflow-tooltip><template #default="{ row }"><span class="mono command-text">{{ processCommand(row) }}</span></template></el-table-column>
            <el-table-column label="操作" width="90" fixed="right" align="center"><template #default="{ row }"><el-button link type="primary" @click="emit('quick-create-process-alert', row)">监控</el-button></template></el-table-column>
          </el-table>
        </div>
      </section>

      <section v-else-if="activeSection === 'io'" class="inventory-panel single-table-panel">
        <div class="panel-heading"><div><h3>Top IO 进程</h3><p>最近采集周期内的进程读写速率与 IOPS</p></div></div>
        <div ref="tableShell" class="table-shell">
          <el-table :data="currentInventory.topIoProcesses" size="small" v-bind="tableLayout">
            <el-table-column label="PID" prop="pid" width="90" />
            <el-table-column label="应用/进程" min-width="180" show-overflow-tooltip><template #default="{ row }"><strong>{{ processDisplayName(row) }}</strong></template></el-table-column>
            <el-table-column label="读速率" width="120"><template #default="{ row }">{{ formatBytesRate(row.readBytesRate) }}</template></el-table-column>
            <el-table-column label="写速率" width="120"><template #default="{ row }">{{ formatBytesRate(row.writeBytesRate) }}</template></el-table-column>
            <el-table-column label="读 IO/s" width="110"><template #default="{ row }">{{ formatRate(row.readOpsRate) }}</template></el-table-column>
            <el-table-column label="写 IO/s" width="110"><template #default="{ row }">{{ formatRate(row.writeOpsRate) }}</template></el-table-column>
            <el-table-column label="命令" min-width="280" show-overflow-tooltip><template #default="{ row }"><span class="mono command-text">{{ processCommand(row) }}</span></template></el-table-column>
            <el-table-column label="操作" width="90" fixed="right" align="center"><template #default="{ row }"><el-button link type="primary" @click="emit('quick-create-process-alert', row)">监控</el-button></template></el-table-column>
          </el-table>
        </div>
      </section>

      <section v-else-if="activeSection === 'ports'" class="inventory-panel single-table-panel">
        <div class="panel-heading"><div><h3>监听端口</h3><p>监听地址、端口和对应进程</p></div></div>
        <div ref="tableShell" class="table-shell">
          <el-table :data="currentInventory.listeningPorts" size="small" v-bind="tableLayout">
            <el-table-column label="协议" prop="protocol" width="90" />
            <el-table-column label="监听地址" prop="listenAddr" min-width="160" />
            <el-table-column label="端口" prop="port" width="100" />
            <el-table-column label="应用/进程" min-width="180" show-overflow-tooltip><template #default="{ row }"><strong>{{ portDisplayName(row) }}</strong></template></el-table-column>
            <el-table-column label="命令" min-width="320" show-overflow-tooltip><template #default="{ row }"><span class="mono command-text">{{ processCommand(row) }}</span></template></el-table-column>
            <el-table-column label="操作" width="90" fixed="right" align="center"><template #default="{ row }"><el-button link type="primary" @click="emit('quick-create-port-alert', row)">监控</el-button></template></el-table-column>
          </el-table>
        </div>
      </section>

      <section v-else class="inventory-panel">
        <div class="panel-heading"><div><h3>JVM Runtime</h3><p>已配置 Watch 的 Java 运行时快照</p></div></div>
        <div class="table-shell">
          <el-table :data="jvmWatchResults" size="small" max-height="440">
            <el-table-column label="Watch ID" prop="watchId" min-width="150" show-overflow-tooltip />
            <el-table-column label="健康" width="90"><template #default="{ row }"><el-tag :type="row.healthy ? 'success' : 'danger'" size="small">{{ row.healthy ? '正常' : '异常' }}</el-tag></template></el-table-column>
            <el-table-column label="Heap" width="100"><template #default="{ row }">{{ formatPercent(row.heapUsage) }}</template></el-table-column>
            <el-table-column label="Non-Heap" width="110"><template #default="{ row }">{{ formatPercent(row.nonHeapUsage) }}</template></el-table-column>
            <el-table-column label="线程" width="90"><template #default="{ row }">{{ formatRate(row.threadCount) }}</template></el-table-column>
            <el-table-column label="GC 次数" width="100"><template #default="{ row }">{{ formatRate(row.gcCollectionCount) }}</template></el-table-column>
            <el-table-column label="GC 时间" width="110"><template #default="{ row }">{{ formatSeconds(row.gcCollectionTimeSeconds) }}</template></el-table-column>
            <el-table-column label="延迟" width="100"><template #default="{ row }">{{ formatLatency(row.latencyMs) }}</template></el-table-column>
            <el-table-column label="信息" prop="message" min-width="180" show-overflow-tooltip />
          </el-table>
        </div>
      </section>
    </template>

    <el-empty v-else description="暂无 Agent 采集数据" :image-size="72" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'

interface InventorySummary {
  osRelease?: string
  kernel?: string
  arch?: string
  timezone?: string
  serviceManager?: string
  containerRuntime?: string
  diskHealth?: InventoryDiskHealth[]
  agentVersion?: string
}

interface InventoryDiskHealth {
  device?: string
  type?: string
  healthy?: boolean
  available?: boolean
  temperatureCelsius?: number
  mediaErrors?: number
  criticalWarning?: number
  message?: string
}

interface AgentWatchResult {
  watchId?: string
  type?: string
  healthy?: boolean
  heapUsage?: number
  nonHeapUsage?: number
  threadCount?: number
  gcCollectionCount?: number
  gcCollectionTimeSeconds?: number
  classesLoaded?: number
  classesUnloadedTotal?: number
  latencyMs?: number
  message?: string
}

interface InventoryState {
  hostId?: number
  privateIps?: string[]
  publicIps?: string[]
  publicIpHistory?: Array<{
    ip?: string
    source?: string
    firstSeenAt?: string
    lastSeenAt?: string
    seenCount?: number
    isCurrent?: boolean
  }>
  disks?: any[]
  topProcesses?: any[]
  topIoProcesses?: any[]
  listeningPorts?: any[]
  watchResults?: AgentWatchResult[]
  configSummary?: InventorySummary
  collectedAt?: string
}

type InventorySection = 'network' | 'system' | 'storage' | 'processes' | 'io' | 'ports' | 'runtime'

const props = withDefaults(defineProps<{
  inventory?: InventoryState
  loading?: boolean
  fitTableToViewport?: boolean
}>(), {
  inventory: () => ({}),
  loading: false,
  fitTableToViewport: false,
})

const emit = defineEmits<{
  (event: 'quick-create-process-alert', row: any): void
  (event: 'quick-create-port-alert', row: any): void
}>()

const activeSection = ref<InventorySection>('network')
const historyExpanded = ref(false)
const tableShell = ref<HTMLElement | null>(null)
const fittedTableMaxHeight = ref<number>()
const minScrollableTableHeight = 280
const tableLayout = computed(() => {
  if (!props.fitTableToViewport) return { maxHeight: 460 }
  const maxHeight = fittedTableMaxHeight.value
  return {
    maxHeight,
    scrollbarTabindex: 0,
    // Clear the table's inline limit when scrolling moves back to the page.
    style: { maxHeight: maxHeight === undefined ? 'none' : `${maxHeight}px` },
  }
})

watch([tableShell, () => props.fitTableToViewport], ([shell, fit], _, onCleanup) => {
  fittedTableMaxHeight.value = undefined
  if (!shell || !fit) return
  const scrollArea = shell.closest<HTMLElement>('.el-main')
  if (!scrollArea) return

  const containers: HTMLElement[] = []
  for (let container: HTMLElement | null = shell; container && container !== scrollArea; container = container.parentElement) {
    containers.push(container)
  }
  const fitTable = () => {
    const viewportBottom = scrollArea.getBoundingClientRect().top + scrollArea.clientTop + scrollArea.clientHeight
    // Measure from the table's position at the top of the page scroll range.
    let height = viewportBottom - shell.getBoundingClientRect().top - shell.clientTop - scrollArea.scrollTop
    height -= Number.parseFloat(getComputedStyle(scrollArea).paddingBottom)
    for (const container of containers) {
      const { paddingBottom, borderBottomWidth } = getComputedStyle(container)
      height -= Number.parseFloat(paddingBottom) + Number.parseFloat(borderBottomWidth)
    }
    fittedTableMaxHeight.value = height >= minScrollableTableHeight ? Math.floor(height) : undefined
  }

  fitTable()
  if (typeof ResizeObserver === 'undefined') return
  const observer = new ResizeObserver(fitTable)
  observer.observe(scrollArea)
  // Changes to the headers above the table can move it within the scroll area.
  for (const container of containers) {
    for (let preceding = container.previousElementSibling; preceding; preceding = preceding.previousElementSibling) {
      observer.observe(preceding)
    }
  }
  onCleanup(() => observer.disconnect())
}, { flush: 'post' })

watch(() => props.inventory?.hostId, () => {
  activeSection.value = 'network'
  historyExpanded.value = false
})

const currentInventory = computed(() => ({
  hostId: props.inventory?.hostId || 0,
  privateIps: props.inventory?.privateIps || [],
  publicIps: props.inventory?.publicIps || [],
  publicIpHistory: props.inventory?.publicIpHistory || [],
  disks: props.inventory?.disks || [],
  topProcesses: props.inventory?.topProcesses || [],
  topIoProcesses: props.inventory?.topIoProcesses || [],
  listeningPorts: props.inventory?.listeningPorts || [],
  watchResults: props.inventory?.watchResults || [],
  configSummary: props.inventory?.configSummary || {},
  diskHealth: props.inventory?.configSummary?.diskHealth || [],
  collectedAt: props.inventory?.collectedAt || ''
}))

const jvmWatchResults = computed(() => currentInventory.value.watchResults.filter(item => item?.type === 'jvm_http'))

const diskGroups = computed(() => [
  {
    key: 'local', title: '本地文件系统与挂载点',
    description: '主机容量按本地文件系统汇总，每个文件系统累计一次。',
    disks: currentInventory.value.disks.filter((disk: any) => disk.storageType !== 'network')
  },
  {
    key: 'network', title: '网络文件系统（NFS / SMB）',
    description: '容量来自远程共享服务器。',
    disks: currentInventory.value.disks.filter((disk: any) => disk.storageType === 'network')
  }
].filter(group => group.disks.length))

const sectionOptions = computed<Array<{ key: InventorySection; label: string; count: number | null }>>(() => [
  { key: 'network', label: '网络地址', count: currentInventory.value.privateIps.length + currentInventory.value.publicIps.length },
  { key: 'system', label: '系统配置', count: null },
  { key: 'storage', label: '磁盘', count: currentInventory.value.disks.length },
  { key: 'processes', label: '进程', count: currentInventory.value.topProcesses.length },
  { key: 'io', label: 'Top IO', count: currentInventory.value.topIoProcesses.length },
  { key: 'ports', label: '监听端口', count: currentInventory.value.listeningPorts.length },
  { key: 'runtime', label: 'JVM', count: jvmWatchResults.value.length }
])

const visibleIpHistory = computed(() => historyExpanded.value
  ? currentInventory.value.publicIpHistory
  : currentInventory.value.publicIpHistory.slice(0, 3))

const configItems = computed(() => [
  { label: '系统', value: currentInventory.value.configSummary.osRelease || '-' },
  { label: '内核', value: currentInventory.value.configSummary.kernel || '-', mono: true },
  { label: '架构', value: currentInventory.value.configSummary.arch || '-' },
  { label: '时区', value: currentInventory.value.configSummary.timezone || '-' },
  { label: '服务管理', value: currentInventory.value.configSummary.serviceManager || '-' },
  { label: '容器运行时', value: currentInventory.value.configSummary.containerRuntime || '-' },
  { label: 'Agent 版本', value: currentInventory.value.configSummary.agentVersion || '-' },
  { label: '采集时间', value: currentInventory.value.collectedAt || '-' }
])

const hasInventory = computed(() => {
  const inventory = currentInventory.value
  return Boolean(
    inventory.collectedAt || inventory.privateIps.length || inventory.publicIps.length ||
    inventory.publicIpHistory.length || inventory.disks.length || inventory.topProcesses.length ||
    inventory.topIoProcesses.length || inventory.listeningPorts.length || inventory.watchResults.length ||
    inventory.diskHealth.length || Object.keys(inventory.configSummary || {}).length
  )
})

const formatBytes = (value?: number) => {
  if (!value) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let current = Number(value)
  let index = 0
  while (current >= 1024 && index < units.length - 1) {
    current /= 1024
    index += 1
  }
  return `${current.toFixed(current >= 10 || index === 0 ? 0 : 1)} ${units[index]}`
}

const normalizePercent = (value?: number) => {
  const number = Number(value)
  if (!Number.isFinite(number)) return 0
  return Math.min(100, Math.max(0, Number(number.toFixed(1))))
}

const formatPercent = (value?: number) => value === undefined || value === null ? '-' : `${Number(value).toFixed(1)}%`
const formatBytesRate = (value?: number) => { const formatted = formatBytes(value); return formatted === '-' ? '-' : `${formatted}/s` }
const formatRate = (value?: number) => value === undefined || value === null ? '-' : Number(value).toFixed(value >= 10 ? 0 : 1)
const formatSeconds = (value?: number) => value === undefined || value === null ? '-' : `${Number(value).toFixed(3)} s`
const formatLatency = (value?: number) => value === undefined || value === null ? '-' : `${Number(value).toFixed(0)} ms`
const formatTemperature = (value?: number) => value === undefined || value === null ? '-' : `${Number(value).toFixed(0)} °C`
const processDisplayName = (row: any) => row?.displayName || row?.name || '-'
const portDisplayName = (row: any) => row?.displayName || row?.processName || '-'
const processCommand = (row: any) => row?.command || '-'
const usageColor = (value?: number) => normalizePercent(value) >= 90 ? '#ef4444' : (normalizePercent(value) >= 70 ? '#f59e0b' : '#22c55e')
</script>

<style scoped>
.inventory-container {
  min-height: 280px;
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  background: #fff;
  container-type: inline-size;
}

.inventory-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  min-height: 58px;
  padding: 9px 12px;
  border-bottom: 1px solid #e5e7eb;
}

.inventory-nav {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: 4px;
  overflow-x: auto;
}

.inventory-nav button {
  appearance: none;
  display: inline-flex;
  min-height: 34px;
  flex: 0 0 auto;
  align-items: center;
  gap: 6px;
  padding: 5px 10px;
  border: 1px solid transparent;
  border-radius: 7px;
  color: #64748b;
  background: transparent;
  font: inherit;
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
}

.inventory-nav button:hover {
  color: #2563eb;
  background: #f8fafc;
}

.inventory-nav button.active {
  border-color: #bfdbfe;
  color: #1d4ed8;
  background: #eff6ff;
}

.nav-count {
  min-width: 20px;
  padding: 1px 5px;
  border-radius: 999px;
  color: #64748b;
  background: #e2e8f0;
  font-size: 10px;
  text-align: center;
}

.active .nav-count {
  color: #1d4ed8;
  background: #dbeafe;
}

.collected-at {
  flex: 0 0 auto;
  color: #94a3b8;
  font-size: 11px;
}

.inventory-panel {
  min-height: 340px;
  padding: 16px;
}

.fit-inventory-tables,
.fit-inventory-tables .single-table-panel {
  min-height: 0;
}

.panel-stack {
  display: flex;
  flex-direction: column;
  gap: 22px;
}

.panel-heading,
.history-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
}

.panel-heading h3,
.history-heading h4 {
  margin: 0;
  color: #0f172a;
  font-size: 14px;
}

.panel-heading p,
.history-heading span {
  margin: 3px 0 0;
  color: #94a3b8;
  font-size: 11px;
}

.sub-heading {
  padding-top: 2px;
}

.address-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.address-card {
  min-height: 94px;
  padding: 13px;
  border: 1px solid #e5e7eb;
  border-radius: 9px;
  background: #f8fafc;
}

.address-label {
  display: block;
  margin-bottom: 10px;
  color: #64748b;
  font-size: 12px;
  font-weight: 600;
}

.address-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 7px;
}

.history-block {
  margin-top: 16px;
  padding: 14px;
  border: 1px solid #e5e7eb;
  border-radius: 9px;
}

.history-list {
  display: flex;
  flex-direction: column;
}

.history-row {
  display: grid;
  grid-template-columns: minmax(180px, 1.2fr) repeat(3, minmax(150px, 1fr));
  gap: 12px;
  align-items: center;
  min-height: 42px;
  border-top: 1px solid #f1f5f9;
  color: #64748b;
  font-size: 12px;
}

.history-row:first-child {
  border-top: 0;
}

.history-ip {
  display: flex;
  align-items: center;
  gap: 8px;
  color: #334155;
  font-weight: 600;
}

.config-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 24px;
  margin: 0;
}

.config-grid > div {
  display: grid;
  grid-template-columns: 110px minmax(0, 1fr);
  gap: 12px;
  align-items: center;
  min-height: 46px;
  border-bottom: 1px dashed #e5e7eb;
}

.config-grid dt,
.config-grid dd {
  margin: 0;
  font-size: 13px;
}

.config-grid dt {
  color: #94a3b8;
}

.config-grid dd {
  overflow-wrap: anywhere;
  color: #334155;
  font-weight: 500;
}

.table-shell {
  width: 100%;
  overflow: hidden;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
}

.table-shell :deep(.el-table__header th) {
  color: #64748b;
  background: #f8fafc !important;
  font-size: 12px;
}

.table-shell :deep(.el-table__cell) {
  padding: 8px 0;
}

.usage-cell {
  display: grid;
  grid-template-columns: minmax(60px, 1fr) 42px;
  align-items: center;
  gap: 8px;
}

.usage-cell span {
  color: #64748b;
  font-size: 11px;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}

.command-text {
  color: #64748b;
  font-size: 11px;
}

.text-muted {
  color: #94a3b8;
  font-size: 12px;
}

@container (max-width: 900px) {
  .inventory-toolbar {
    align-items: flex-start;
    flex-direction: column-reverse;
  }

  .inventory-nav {
    width: 100%;
  }

  .address-grid,
  .config-grid {
    grid-template-columns: 1fr;
  }

  .history-row {
    grid-template-columns: minmax(160px, 1fr) minmax(150px, 1fr);
  }
}

@container (max-width: 560px) {
  .inventory-panel {
    padding: 12px;
  }

  .history-row {
    grid-template-columns: 1fr;
    gap: 4px;
    padding: 9px 0;
  }
}
</style>
