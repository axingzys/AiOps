<template>
  <NetworkDeviceWorkbench
    v-if="deviceId"
    :device-id="deviceId"
    back-path="/monitor/network-devices"
    back-label="返回监控总览"
  />
  <main v-else class="network-monitor-page">
    <AssetPageHeader title="网络设备监控" description="查看设备采集状态、关键接口与流量">
      <template #icon><el-icon><Share /></el-icon></template>
      <template #actions><el-button :icon="Refresh" :loading="loading" @click="load()">刷新</el-button></template>
    </AssetPageHeader>

    <div class="monitor-cards">
      <button v-for="item in stats" :key="item.key" type="button" :aria-pressed="filter === item.key" @click="toggleFilter(item.key)">
        <span>{{ item.label }}</span>
        <strong>{{ item.value }}</strong>
      </button>
    </div>

    <section class="asset-table-panel">
      <div class="asset-filter-bar asset-filter-bar--inline">
        <div class="asset-filter-fields">
          <el-input v-model="keyword" clearable :prefix-icon="Search" class="asset-filter-search" placeholder="搜索设备名称或管理地址" />
          <el-select v-model="type" clearable class="asset-filter-select" placeholder="全部设备类型">
            <el-option v-for="(label, key) in deviceTypes" :key="key" :label="label" :value="key" />
          </el-select>
          <el-button :type="filter === 'attention' ? 'primary' : 'default'" :aria-pressed="filter === 'attention'" @click="toggleFilter('attention')">需要关注</el-button>
        </div>
      </div>
      <el-alert v-if="error" :title="error" :closable="false" type="error" show-icon />
      <el-table v-loading="loading" :data="visibleDevices" row-key="id" class="asset-list-table" empty-text="暂无符合条件的网络设备">
        <el-table-column label="设备" min-width="230" show-overflow-tooltip>
          <template #default="{ row }">
            <RouterLink :to="detailRoute(row.id)" class="monitor-link">{{ row.name }}</RouterLink>
            <div class="device-address">{{ row.address }}</div>
          </template>
        </el-table-column>
        <el-table-column label="类型" width="110"><template #default="{ row }">{{ deviceTypes[row.deviceType as NetworkDeviceType] }}</template></el-table-column>
        <el-table-column label="采集状态" min-width="140">
          <template #default="{ row }">
            <el-tag :type="collectionTone[row.status as NetworkCollectionStatus]" size="small" effect="plain">{{ collectionLabel[row.status as NetworkCollectionStatus] }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="最后成功采集" width="184"><template #default="{ row }">{{ timeText(row.lastSuccessAt) }}</template></el-table-column>
        <el-table-column label="关键接口" width="128">
          <template #default="{ row }">
            {{ row.keyCount }} 个
            <el-tag v-if="row.keyAbnormal" type="danger" size="small" effect="plain">{{ row.keyAbnormal }} 异常</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="最近异常" min-width="240" show-overflow-tooltip>
          <template #default="{ row }">{{ row.lastError || (row.keyAbnormal ? '关键接口异常' : '—') }}</template>
        </el-table-column>
      </el-table>
    </section>

    <section class="asset-table-panel key-interfaces">
      <h3>关键接口利用率</h3>
      <el-table :data="topPorts" class="asset-list-table" empty-text="标记关键接口后显示利用率">
        <el-table-column label="接口" min-width="185">
          <template #default="{ row }">
            <RouterLink :to="detailRoute(row.device.id, row.port.index)" class="monitor-link">{{ portName(row.port) }}</RouterLink>
            <div class="device-address">{{ row.device.name }}<span v-if="row.port.alias"> · {{ row.port.alias }}</span></div>
          </template>
        </el-table-column>
        <el-table-column label="进流量" min-width="116"><template #default="{ row }">{{ bitRate(row.port.inBps) }}</template></el-table-column>
        <el-table-column label="出流量" min-width="116"><template #default="{ row }">{{ bitRate(row.port.outBps) }}</template></el-table-column>
        <el-table-column label="利用率" width="120"><template #default="{ row }">{{ utilizationText(row.port) }}</template></el-table-column>
      </el-table>
    </section>
  </main>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { Refresh, Search, Share } from '@element-plus/icons-vue'
import { usePermissionStore } from '@/stores/permission'
import AssetPageHeader from '@/views/asset/components/AssetPageHeader.vue'
import NetworkDeviceWorkbench from '@/views/asset/network-device/NetworkDeviceWorkbench.vue'
import type { NetworkDeviceType } from '@/api/networkDevice'
import { getNetworkMonitoring, type NetworkCollectionStatus, type NetworkMonitoringDevice } from '@/api/networkDeviceMonitoring'
import { bitRate, collectionLabel, collectionTone, deviceTypes, isCollectionIssue, portName, timeText, utilization, utilizationText } from './network-device/presentation'

const route = useRoute()
const permissions = usePermissionStore()
const deviceId = computed(() => {
  const id = Number(route.query.deviceId)
  return Number.isSafeInteger(id) && id > 0 ? id : undefined
})
const devices = ref<NetworkMonitoringDevice[]>([])
const loading = ref(false)
const error = ref('')
const keyword = ref('')
const type = ref('')
type Filter = '' | 'enabled' | 'attention' | 'interfaces' | 'collection'
const filter = ref<Filter>('')
const attention = (device: NetworkMonitoringDevice) => device.keyAbnormal > 0 || isCollectionIssue(device.status)
const stats = computed<{ key: Exclude<Filter, ''>; label: string; value: number }[]>(() => [
  { key: 'enabled', label: '已启用监控', value: devices.value.filter(x => !['disabled', 'paused'].includes(x.status)).length },
  { key: 'attention', label: '需要关注', value: devices.value.filter(attention).length },
  { key: 'interfaces', label: '异常关键接口', value: devices.value.reduce((total, x) => total + x.keyAbnormal, 0) },
  { key: 'collection', label: '采集中断', value: devices.value.filter(x => isCollectionIssue(x.status)).length }
])
const visibleDevices = computed(() => {
  const search = keyword.value.trim().toLowerCase()
  return devices.value.filter(device =>
    (!type.value || device.deviceType === type.value) &&
    (!search || `${device.name} ${device.address}`.toLowerCase().includes(search)) &&
    (filter.value !== 'attention' || attention(device)) &&
    (filter.value !== 'interfaces' || device.keyAbnormal > 0) &&
    (filter.value !== 'collection' || isCollectionIssue(device.status)) &&
    (filter.value !== 'enabled' || !['disabled', 'paused'].includes(device.status))
  ).sort((a, b) => Number(attention(b)) - Number(attention(a)) || a.name.localeCompare(b.name))
})
const topPorts = computed(() => visibleDevices.value.flatMap(device => device.ports.map(port => ({ device, port, value: utilization(port) })))
  .filter(row => row.value != null).sort((a, b) => (b.value ?? 0) - (a.value ?? 0)).slice(0, 5))

function detailRoute(id: number, port?: number) {
  if (!permissions.ready || permissions.has('asset_network_devices')) {
    return {
      name: 'AssetNetworkDeviceDetail',
      params: { id },
      query: { tab: 'monitor', ...(port ? { interface: port } : {}), from: 'monitor' }
    }
  }
  return { path: '/monitor/network-devices', query: { deviceId: id, interface: port } }
}
function toggleFilter(value: Filter) {
  filter.value = filter.value === value ? '' : value
}
async function load(background = false) {
  if (deviceId.value || loading.value) return
  loading.value = !background
  try {
    devices.value = await getNetworkMonitoring()
    error.value = ''
  } catch {
    error.value = '加载网络设备监控失败，请刷新重试'
  } finally {
    loading.value = false
  }
}

let timer: number
watch(deviceId, id => { if (!id) void load() }, { immediate: true })
onMounted(() => { timer = window.setInterval(() => { if (!document.hidden) void load(true) }, 30000) })
onBeforeUnmount(() => window.clearInterval(timer))
</script>

<style scoped>
.monitor-cards {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: 12px;
  margin-bottom: 12px;
}
.monitor-cards button {
  display: grid;
  gap: 8px;
  padding: 14px 16px;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  background: var(--el-bg-color);
  color: var(--el-text-color-primary);
  text-align: left;
  cursor: pointer;
}
.monitor-cards button[aria-pressed="true"] {
  border-color: var(--el-color-primary);
  background: var(--el-color-primary-light-9);
}
.monitor-cards strong { font-size: 22px; }
.monitor-link { color: var(--el-color-primary); font-weight: 600; }
.device-address { color: var(--el-text-color-secondary); font-size: 12px; }
.key-interfaces { margin-top: 12px; }
.key-interfaces h3 { margin: 0; padding: 14px 16px; font-size: 15px; }
</style>
