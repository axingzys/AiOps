<template>
  <div class="network-devices-page">
    <AssetPageHeader title="网络设备" description="管理防火墙、交换机和路由器">
      <template #icon><el-icon><Share /></el-icon></template>
      <template #actions>
        <el-button v-if="canBind" class="asset-primary-action" :icon="Plus" @click="openCreateDrawer">
          新增设备
        </el-button>
      </template>
    </AssetPageHeader>

    <div class="asset-filter-bar" role="search">
      <div class="asset-filter-fields">
        <div class="nd-filter-pills" role="group" aria-label="按类型与运行状态筛选">
          <button
            v-for="pill in filterPills"
            :key="pill.key"
            type="button"
            class="nd-pill"
            :class="{ 'is-active': activePill === pill.key, 'is-attention': pill.key === 'attention' && (pill.count ?? 0) > 0 }"
            :aria-pressed="activePill === pill.key"
            @click="selectPill(pill.key)"
          >
            <span>{{ pill.label }}</span>
            <em v-if="pill.count != null">{{ pill.count }}</em>
          </button>
        </div>

        <el-input
          v-model="searchText"
          class="asset-filter-search"
          placeholder="搜索设备名称、管理地址或型号"
          aria-label="搜索设备名称或管理地址"
          :prefix-icon="Search"
          maxlength="255"
          clearable
          @input="scheduleSearch"
          @clear="applyFiltersImmediate"
          @keyup.enter="applyFiltersImmediate"
        />
      </div>

      <div class="asset-filter-actions">
        <el-button v-if="hasActiveFilter" @click="resetFilters">重置</el-button>
        <el-button :icon="Refresh" :loading="loading" @click="loadDevices()">刷新</el-button>
      </div>
    </div>

    <el-alert
      v-if="loadError"
      class="device-load-error"
      title="加载网络设备失败，请刷新重试"
      type="error"
      :closable="false"
      show-icon
    />

    <section class="asset-table-panel" aria-label="网络设备列表">
      <el-table
        v-loading="loading"
        :data="visibleRows"
        :scrollbar-tabindex="0"
        class="asset-list-table"
        row-key="id"
        :empty-text="emptyText"
      >
        <el-table-column prop="name" label="设备名称" min-width="210" show-overflow-tooltip>
          <template #default="{ row }">
            <RouterLink
              :to="{ name: 'AssetNetworkDeviceDetail', params: { id: row.id } }"
              class="device-name-link"
            >
              {{ row.name }}
            </RouterLink>
            <div v-if="rowSubtitle(row)" class="device-subtitle">{{ rowSubtitle(row) }}</div>
          </template>
        </el-table-column>

        <el-table-column prop="deviceType" label="类型" width="96">
          <template #default="{ row }">
            <span class="nd-type-tag" :class="`is-${row.deviceType}`">
              {{ deviceTypeLabels[row.deviceType as NetworkDeviceType] }}
            </span>
          </template>
        </el-table-column>

        <el-table-column prop="address" label="管理地址" min-width="215" show-overflow-tooltip>
          <template #default="{ row }">
            <div class="device-address-cell">
              <span class="device-address">{{ row.address }}</span>
              <button
                type="button"
                class="addr-icon-btn"
                title="复制管理地址"
                aria-label="复制管理地址"
                @click="copyAddress(row.address)"
              >
                <el-icon><CopyDocument /></el-icon>
              </button>
              <a
                v-if="resolveConsoleUrl(row.address)"
                :href="resolveConsoleUrl(row.address)!"
                target="_blank"
                rel="noopener noreferrer"
                class="addr-icon-btn"
                title="新窗口打开设备 Web 控制台"
                aria-label="新窗口打开设备 Web 控制台"
              >
                <el-icon><TopRight /></el-icon>
              </a>
            </div>
          </template>
        </el-table-column>

        <el-table-column v-if="canMonitor" label="采集与关键口" min-width="180">
          <template #default="{ row }">
            <div class="monitor-cell">
              <el-tag
                v-if="row.monitorStatus"
                :type="collectionTone[row.monitorStatus as NetworkCollectionStatus]"
                size="small"
                effect="plain"
              >
                {{ collectionLabel[row.monitorStatus as NetworkCollectionStatus] }}
              </el-tag>
              <span v-else class="text-muted">—</span>

              <span v-if="row.keyCount > 0" class="key-port-count">{{ row.keyCount }} 关键口</span>
              <el-tag v-if="row.keyAbnormal > 0" type="danger" size="small" effect="plain">
                {{ row.keyAbnormal }} 异常
              </el-tag>
            </div>
            <div v-if="row.lastError" class="device-error-hint" :title="row.lastError">
              {{ row.lastError }}
            </div>
          </template>
        </el-table-column>

        <el-table-column v-if="canMonitor" label="资源快照" min-width="185">
          <template #default="{ row }">
            <div v-if="hasHealthSnapshot(row)" class="resource-snapshot">
              <span>CPU <b>{{ fmtPct(row.health?.cpuPercent) }}</b></span>
              <span>内存 <b>{{ fmtPct(row.health?.memoryPercent) }}</b></span>
              <span v-if="row.health?.temperatureC != null">{{ row.health.temperatureC }}°C</span>
            </div>
            <span v-else class="text-muted">—</span>
          </template>
        </el-table-column>

        <el-table-column prop="credentialName" label="绑定凭据" min-width="148" show-overflow-tooltip>
          <template #default="{ row }">{{ row.credentialName || '—' }}</template>
        </el-table-column>

        <el-table-column label="操作" :width="actionColWidth" fixed="right" align="right">
          <template #default="{ row }">
            <div class="asset-row-actions">
              <RouterLink
                v-if="canMonitor"
                :to="{ name: 'AssetNetworkDeviceDetail', params: { id: row.id }, query: { tab: 'monitor' } }"
                class="device-action-link"
              >
                监控
              </RouterLink>
              <RouterLink
                v-if="canManage && row.deviceType === 'firewall'"
                :to="{ name: 'AssetNetworkDeviceDetail', params: { id: row.id }, query: { tab: 'config' } }"
                class="device-action-link"
              >
                配置管理
              </RouterLink>
              <RouterLink
                :to="{ name: 'AssetNetworkDeviceDetail', params: { id: row.id }, query: { tab: 'settings', section: 'basic' } }"
                class="device-action-link"
              >
                {{ canBind ? '编辑' : '设置' }}
              </RouterLink>
              <el-button
                v-if="canManage"
                link
                type="danger"
                :loading="deletingId === row.id"
                @click="confirmDelete(row)"
              >
                删除
              </el-button>
            </div>
          </template>
        </el-table-column>
      </el-table>

      <footer class="asset-table-footer">
        <span class="asset-table-total">共 {{ displayedTotal }} 台设备</span>
        <el-pagination
          v-if="activePill !== 'attention' && total > pageSize"
          :current-page="page"
          :page-size="pageSize"
          :total="total"
          layout="prev, pager, next"
          @current-change="changePage"
        />
      </footer>
    </section>

    <el-drawer
      v-model="drawerVisible"
      title="新增网络设备"
      size="min(480px, 100%)"
      :close-on-click-modal="!saving"
      :close-on-press-escape="!saving"
      :show-close="!saving"
      destroy-on-close
    >
      <el-form
        ref="formRef"
        :model="form"
        :rules="rules"
        :disabled="saving"
        label-position="top"
        @submit.prevent="saveNewDevice(false)"
      >
        <el-form-item label="设备名称" prop="name">
          <el-input v-model.trim="form.name" maxlength="100" placeholder="例如 兴安盟核心防火墙" />
        </el-form-item>
        <el-form-item label="设备类型" prop="deviceType">
          <el-select v-model="form.deviceType" class="device-form-select" placeholder="请选择设备类型">
            <el-option v-for="option in deviceTypeOptions" :key="option.value" v-bind="option" />
          </el-select>
        </el-form-item>
        <el-form-item label="管理地址" prop="address">
          <el-input v-model.trim="form.address" maxlength="255" placeholder="IP、域名或 https://192.168.0.1:8443" />
        </el-form-item>
        <el-form-item label="管理绑定凭据" prop="credentialId">
          <el-select
            v-model="form.credentialId"
            class="device-form-select"
            filterable
            :loading="credentialsLoading"
            placeholder="请选择凭据"
          >
            <el-option v-for="credential in credentials" :key="credential.id" :value="credential.id" :label="credential.name" />
          </el-select>
          <div v-if="credentialsFailed" class="device-field-help">
            加载凭据失败
            <el-button link type="primary" @click="loadCredentials">重试</el-button>
          </div>
          <div v-else-if="!credentialsLoading && !credentials.length" class="device-field-help">
            暂无可绑定的凭据，请先前往 <RouterLink to="/asset/credentials">凭据中心</RouterLink>。
          </div>
        </el-form-item>
        <el-form-item label="备注" prop="remark">
          <el-input v-model.trim="form.remark" type="textarea" :rows="2" maxlength="500" placeholder="可填写机柜位置或网络用途" />
        </el-form-item>
      </el-form>

      <template #footer>
        <div class="device-drawer-actions">
          <el-button :disabled="saving" @click="drawerVisible = false">取消</el-button>
          <el-button :loading="saving && !jumpAfterCreate" @click="saveNewDevice(false)">仅保存</el-button>
          <el-button
            class="asset-primary-action"
            :loading="saving && jumpAfterCreate"
            @click="saveNewDevice(true)"
          >
            保存并配置采集
          </el-button>
        </div>
      </template>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox, type FormInstance } from 'element-plus'
import { CopyDocument, Plus, Refresh, Search, Share, TopRight } from '@element-plus/icons-vue'
import { getCredentialOptions, type CredentialOption } from '@/api/credential'
import {
  createNetworkDevice,
  deleteNetworkDevice,
  getNetworkDevices,
  type NetworkDevice,
  type NetworkDeviceType
} from '@/api/networkDevice'
import {
  getNetworkMonitoring,
  type NetworkCollectionStatus,
  type NetworkMonitoringDevice
} from '@/api/networkDeviceMonitoring'
import { collectionLabel, collectionTone } from '@/views/monitor/network-device/presentation'
import AssetPageHeader from './components/AssetPageHeader.vue'
import {
  deviceTypeLabels,
  mergeDevicesWithMonitoring,
  resolveConsoleUrl,
  type NetworkDeviceListRow
} from './network-device/networkDeviceModel'

const router = useRouter()
const deviceTypeOptions = (Object.entries(deviceTypeLabels) as [NetworkDeviceType, string][]).map(
  ([value, label]) => ({ value, label })
)

type FilterPillKey = 'all' | NetworkDeviceType | 'attention'

const devices = ref<NetworkDevice[]>([])
const monitors = ref<NetworkMonitoringDevice[]>([])
const loading = ref(false)
const loadError = ref(false)
const canManage = ref(false)
const canBind = ref(false)
const canMonitor = ref(false)

const searchText = ref('')
const keyword = ref('')
const activePill = ref<FilterPillKey>('all')
const page = ref(1)
const pageSize = 20
const total = ref(0)
let listRequest = 0
let searchTimer: number | undefined

const deviceTypeParam = computed<NetworkDeviceType | undefined>(() => {
  if (activePill.value === 'firewall' || activePill.value === 'switch' || activePill.value === 'router') {
    return activePill.value
  }
  return undefined
})

const mergedRows = computed<NetworkDeviceListRow[]>(() =>
  mergeDevicesWithMonitoring(devices.value, monitors.value)
)

const attentionCount = computed(() =>
  monitors.value.filter(item => item.keyAbnormal > 0 || item.status === 'failed' || item.status === 'stale').length
)

const filterPills = computed(() => {
  const pills: { key: FilterPillKey; label: string; count?: number }[] = [
    { key: 'all', label: '全部' },
    { key: 'firewall', label: '防火墙' },
    { key: 'switch', label: '交换机' },
    { key: 'router', label: '路由器' }
  ]
  if (canMonitor.value) {
    pills.push({ key: 'attention', label: '需关注', count: attentionCount.value })
  }
  return pills
})

const visibleRows = computed(() => {
  let list = mergedRows.value
  if (activePill.value === 'attention') {
    list = list.filter(row => row.needsAttention)
  }
  const localTerm = keyword.value.toLowerCase()
  if (localTerm && activePill.value === 'attention') {
    list = list.filter(row =>
      [row.name, row.address, row.health?.model, row.health?.version]
        .some(val => val?.toLowerCase().includes(localTerm))
    )
  }
  return list
})

const displayedTotal = computed(() =>
  activePill.value === 'attention' ? visibleRows.value.length : total.value
)

const hasActiveFilter = computed(() => Boolean(keyword.value || activePill.value !== 'all'))

const emptyText = computed(() => {
  if (loadError.value) return '列表暂不可用'
  if (hasActiveFilter.value) return '没有符合筛选条件的网络设备'
  return '暂无网络设备'
})

const actionColWidth = computed(() => {
  if (canManage.value && canMonitor.value) return 230
  if (canManage.value) return 190
  return 120
})

async function loadDevices(background = false) {
  const requestId = ++listRequest
  if (!background) loading.value = true
  loadError.value = false
  try {
    const fetchPageSize = activePill.value === 'attention' ? 100 : pageSize
    const result = await getNetworkDevices({
      page: activePill.value === 'attention' ? 1 : page.value,
      pageSize: fetchPageSize,
      keyword: activePill.value === 'attention' ? undefined : (keyword.value || undefined),
      deviceType: deviceTypeParam.value
    })
    if (requestId !== listRequest) return
    devices.value = result.list
    total.value = result.total
    canManage.value = result.canManage
    canBind.value = result.canBind
    canMonitor.value = result.canMonitor

    if (result.canMonitor) {
      getNetworkMonitoring()
        .then(items => {
          if (requestId === listRequest) monitors.value = items
        })
        .catch(() => {
          // Keep asset list interactive even when telemetry endpoint temporarily fails.
        })
    } else {
      monitors.value = []
    }

    const lastPage = Math.max(1, Math.ceil(result.total / pageSize))
    if (activePill.value !== 'attention' && page.value > lastPage) {
      page.value = lastPage
      await loadDevices(background)
    }
  } catch {
    if (requestId === listRequest) loadError.value = true
  } finally {
    if (requestId === listRequest) loading.value = false
  }
}

function scheduleSearch() {
  if (searchTimer) window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => {
    applyFiltersImmediate()
  }, 260)
}

function applyFiltersImmediate() {
  if (searchTimer) window.clearTimeout(searchTimer)
  keyword.value = searchText.value.trim()
  page.value = 1
  void loadDevices()
}

function selectPill(next: FilterPillKey) {
  if (activePill.value === next) return
  activePill.value = next
  page.value = 1
  void loadDevices()
}

function resetFilters() {
  if (searchTimer) window.clearTimeout(searchTimer)
  searchText.value = ''
  keyword.value = ''
  activePill.value = 'all'
  page.value = 1
  void loadDevices()
}

function changePage(nextPage: number) {
  if (page.value === nextPage) return
  page.value = nextPage
  void loadDevices()
}

function rowSubtitle(row: NetworkDeviceListRow) {
  const hw = [row.health?.model, row.health?.version].filter(Boolean).join(' · ')
  if (hw) return hw
  return row.remark || ''
}

function hasHealthSnapshot(row: NetworkDeviceListRow) {
  const h = row.health
  return Boolean(h && (h.cpuPercent != null || h.memoryPercent != null || h.temperatureC != null))
}

function fmtPct(val?: number | null) {
  return val == null ? '—' : `${val}%`
}

async function copyAddress(address: string) {
  try {
    await navigator.clipboard.writeText(address)
    ElMessage.success('已复制管理地址')
  } catch {
    ElMessage.warning('当前浏览器不支持自动复制')
  }
}

// --- Create Device Drawer ---
const drawerVisible = ref(false)
const formRef = ref<FormInstance>()
const form = reactive({
  name: '',
  deviceType: 'firewall' as NetworkDeviceType | '',
  address: '',
  credentialId: undefined as number | undefined,
  remark: ''
})
const rules = {
  name: [{ required: true, message: '请输入设备名称', trigger: 'blur' }],
  deviceType: [{ required: true, message: '请选择设备类型', trigger: 'change' }],
  address: [{ required: true, message: '请输入管理地址', trigger: 'blur' }],
  credentialId: [{ required: true, message: '请选择管理凭据', trigger: 'change' }]
}
const saving = ref(false)
const jumpAfterCreate = ref(false)
const deletingId = ref<number>()
const credentials = ref<CredentialOption[]>([])
const credentialsLoading = ref(false)
const credentialsFailed = ref(false)

async function loadCredentials() {
  if (credentialsLoading.value) return
  credentialsLoading.value = true
  credentialsFailed.value = false
  try {
    credentials.value = await getCredentialOptions({ purpose: 'network_device.management' })
  } catch {
    credentialsFailed.value = true
  } finally {
    credentialsLoading.value = false
  }
}

function openCreateDrawer() {
  form.name = ''
  form.deviceType = deviceTypeParam.value || 'firewall'
  form.address = ''
  form.credentialId = undefined
  form.remark = ''
  credentials.value = []
  drawerVisible.value = true
  void loadCredentials()
}

async function saveNewDevice(openWorkbenchAfter: boolean) {
  if (!formRef.value || saving.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid || !form.deviceType || !form.credentialId) return
  saving.value = true
  jumpAfterCreate.value = openWorkbenchAfter
  try {
    const created = await createNetworkDevice({
      name: form.name,
      deviceType: form.deviceType,
      address: form.address,
      credentialId: form.credentialId,
      remark: form.remark
    })
    drawerVisible.value = false
    ElMessage.success('网络设备已添加')
    if (openWorkbenchAfter && created?.id) {
      await router.push({
        name: 'AssetNetworkDeviceDetail',
        params: { id: created.id },
        query: { tab: 'settings', section: 'snmp' }
      })
      return
    }
    resetFilters()
  } catch {
    // Error toast shown by API client.
  } finally {
    saving.value = false
  }
}

async function confirmDelete(device: NetworkDevice) {
  try {
    await ElMessageBox.confirm(`删除设备「${device.name}」？`, '删除设备', {
      type: 'warning',
      confirmButtonText: '删除',
      cancelButtonText: '取消'
    })
  } catch {
    return
  }
  deletingId.value = device.id
  try {
    await deleteNetworkDevice(device.id)
    ElMessage.success('设备已删除')
    await loadDevices()
  } catch {
    // Error toast shown by API client.
  } finally {
    deletingId.value = undefined
  }
}

let refreshTimer: number | undefined
onMounted(() => {
  void loadDevices()
  refreshTimer = window.setInterval(() => {
    if (!document.hidden && !loading.value) {
      void loadDevices(true)
    }
  }, 30000)
})

onBeforeUnmount(() => {
  if (searchTimer) window.clearTimeout(searchTimer)
  if (refreshTimer) window.clearInterval(refreshTimer)
})
</script>

<style scoped>
.nd-filter-pills {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.nd-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 30px;
  padding: 0 11px;
  border: 1px solid var(--el-border-color);
  border-radius: 999px;
  background: var(--el-bg-color);
  color: var(--el-text-color-regular);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.14s ease;
}

.nd-pill:hover {
  border-color: #94a3b8;
  color: #0f172a;
}

.nd-pill.is-active {
  border-color: #111827;
  background: #111827;
  color: #fff;
}

.nd-pill em {
  font-style: normal;
  font-size: 11px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
  padding: 0 5px;
  border-radius: 999px;
  background: rgb(15 23 42 / 8%);
}

.nd-pill.is-active em {
  background: rgb(255 255 255 / 20%);
  color: #fff;
}

.nd-pill.is-attention:not(.is-active) {
  border-color: #fca5a5;
  color: #b91c1c;
  background: #fef2f2;
}

.device-name-link {
  color: #0f172a;
  font-weight: 650;
  text-decoration: none;
}

.device-name-link:hover {
  color: var(--el-color-primary);
  text-decoration: underline;
}

.device-subtitle {
  margin-top: 2px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.nd-type-tag {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 6px;
  font-size: 12px;
  font-weight: 600;
  background: #f1f5f9;
  color: #334155;
}

.nd-type-tag.is-firewall {
  color: #92400e;
  background: #fef3c7;
}

.nd-type-tag.is-switch {
  color: #1e40af;
  background: #dbeafe;
}

.nd-type-tag.is-router {
  color: #115e59;
  background: #ccfbf1;
}

.device-address-cell {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  max-width: 100%;
}

.device-address {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--el-font-family-monospace, ui-monospace, monospace);
  font-size: 13px;
}

.addr-icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 22px;
  height: 22px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: #64748b;
  cursor: pointer;
  text-decoration: none;
}

.addr-icon-btn:hover {
  color: #0f172a;
  background: #f1f5f9;
}

.monitor-cell {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}

.key-port-count {
  color: #475569;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}

.device-error-hint {
  margin-top: 2px;
  color: #b45309;
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.resource-snapshot {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  color: #64748b;
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
}

.resource-snapshot b {
  color: #0f172a;
  font-weight: 600;
}

.text-muted {
  color: var(--el-text-color-secondary);
}

.device-action-link {
  color: var(--el-color-primary);
  font-size: 13.5px;
  text-decoration: none;
}

.device-action-link:hover {
  text-decoration: underline;
}

.device-load-error {
  margin-bottom: 12px;
}

.device-form-select {
  width: 100%;
}

.device-field-help {
  margin-top: 4px;
  color: var(--el-text-color-regular);
  font-size: 12px;
  line-height: 1.5;
}

.device-field-help a {
  color: var(--el-color-primary);
}

.device-drawer-actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

.device-drawer-actions .el-button + .el-button {
  margin-left: 0;
}
</style>
