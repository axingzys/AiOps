<template>
  <div class="nd-workbench">
    <div v-if="initialLoading" class="asset-table-panel nd-skeleton-shell">
      <el-skeleton :rows="7" animated />
    </div>

    <el-result
      v-else-if="fatalError"
      icon="warning"
      title="无法打开网络设备工作台"
      :sub-title="fatalError"
      class="asset-table-panel"
    >
      <template #extra>
        <el-button @click="goBack">{{ resolvedBackLabel }}</el-button>
        <el-button class="asset-primary-action" @click="loadAll()">重新加载</el-button>
      </template>
    </el-result>

    <template v-else>
      <NetworkDeviceHeader
        :name="deviceName"
        :device-type="deviceType"
        :address="deviceAddress"
        :credential-name="assetDevice?.credentialName"
        :monitor-status="monitorDevice?.status"
        :last-success-at="monitorDevice?.lastSuccessAt"
        :health="monitorDevice?.health"
        :inspection="monitorDetail?.telemetry?.inspection"
        :certificate="monitorDetail?.telemetry?.certificate"
        :tabs="availableTabs"
        :active-tab="activeTab"
        :back-label="resolvedBackLabel"
        :refreshing="refreshing"
        :inspecting="inspecting"
        :can-inspect="effectiveCanManage && effectiveCanMonitor"
        @back="goBack"
        @refresh="loadAll(false)"
        @inspect="runInspect"
        @select-tab="selectTab"
        @open-settings="openSettingsSection('basic')"
      />

      <main class="nd-workbench-body">
        <NetworkDeviceMonitorTab
          v-if="activeTab === 'monitor' && monitorDetail && monitorDevice"
          :device="monitorDevice"
          :detail="monitorDetail"
          :initial-interface="interfaceQuery"
          :event-id="eventQuery"
          @refresh="bg => loadAll(Boolean(bg))"
          @open-settings="openSettingsSection"
          @select-event="handleSelectEvent"
          @clear-event="handleClearEvent"
        />

        <NetworkDeviceSecurityTab
          v-else-if="activeTab === 'security' && monitorDetail && monitorDevice"
          :device="monitorDevice"
          :detail="monitorDetail"
          :inspecting="inspecting"
          @refresh="bg => loadAll(Boolean(bg))"
          @inspect="runInspect"
          @open-settings="openSettingsSection"
        />

        <NetworkDeviceConfigTab
          v-else-if="activeTab === 'config' && resolvedDeviceId"
          :device-id="resolvedDeviceId"
          :telemetry="monitorDetail?.telemetry"
          :ports="monitorDevice?.ports"
        />

        <NetworkDeviceSettingsTab
          v-else-if="activeTab === 'settings' && resolvedDeviceId"
          :device-id="resolvedDeviceId"
          :asset-device="assetDevice"
          :monitor-detail="monitorDetail"
          :can-manage="effectiveCanManage"
          :can-bind="effectiveCanBind"
          :monitor-only="isMonitorOnly"
          :focus-section="sectionQuery"
          @updated-basic="handleBasicUpdated"
          @updated-monitor="loadAll(true)"
          @deleted="goBackToAssetList"
        />
      </main>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { isAxiosError } from 'axios'
import { usePermissionStore } from '@/stores/permission'
import { getNetworkDevice, type NetworkDevice, type NetworkDeviceType } from '@/api/networkDevice'
import {
  getNetworkMonitorDetail,
  triggerNetworkInspection,
  type NetworkLinkEvent,
  type NetworkMonitorDetail
} from '@/api/networkDeviceMonitoring'
import NetworkDeviceHeader from './NetworkDeviceHeader.vue'
import NetworkDeviceMonitorTab from './NetworkDeviceMonitorTab.vue'
import NetworkDeviceSecurityTab from './NetworkDeviceSecurityTab.vue'
import NetworkDeviceConfigTab from './NetworkDeviceConfigTab.vue'
import NetworkDeviceSettingsTab from './NetworkDeviceSettingsTab.vue'
import {
  resolveActiveTab,
  resolveAvailableTabs,
  type NetworkSettingsSection,
  type NetworkWorkbenchTab
} from './networkDeviceModel'

const props = defineProps<{
  deviceId?: number
  backPath?: string
  backLabel?: string
}>()

const route = useRoute()
const router = useRouter()
const permissions = usePermissionStore()

function extractErrorCode(err: unknown): number | undefined {
  if (isAxiosError(err)) {
    const bodyCode = typeof err.response?.data?.code === 'number' ? err.response.data.code : undefined
    return bodyCode ?? err.response?.status
  }
  if (typeof err === 'object' && err !== null && 'code' in err) {
    const code = (err as { code?: unknown }).code
    if (typeof code === 'number') return code
  }
  return undefined
}

function positiveInt(raw: unknown): number | undefined {
  const n = Number(raw)
  return Number.isSafeInteger(n) && n > 0 ? n : undefined
}

const resolvedDeviceId = computed(() => props.deviceId ?? positiveInt(route.params.id))
const interfaceQuery = computed(() => positiveInt(route.query.interface))
const eventQuery = computed(() => positiveInt(route.query.event))
const sectionQuery = computed<NetworkSettingsSection | undefined>(() => {
  const raw = route.query.section
  if (raw === 'basic' || raw === 'snmp' || raw === 'vpn' || raw === 'alerts') return raw
  return undefined
})

const resolvedBackPath = computed(() => {
  if (props.backPath) return props.backPath
  if (route.query.from === 'monitor') return '/monitor/network-devices'
  return '/asset/network-devices'
})

const resolvedBackLabel = computed(() => {
  if (props.backLabel) return props.backLabel
  if (route.query.from === 'monitor') return '返回监控总览'
  return '返回设备列表'
})

const assetDevice = ref<NetworkDevice | null>(null)
const monitorDetail = ref<NetworkMonitorDetail | null>(null)
const assetCaps = ref({ canManage: false, canBind: false, canMonitor: false })
const isMonitorOnly = ref(false)
const initialLoading = ref(true)
const refreshing = ref(false)
const inspecting = ref(false)
const fatalError = ref('')
let loadSeq = 0

const monitorDevice = computed(() => monitorDetail.value?.device)
const deviceName = computed(() => assetDevice.value?.name || monitorDevice.value?.name || '')
const deviceType = computed<NetworkDeviceType | undefined>(
  () => assetDevice.value?.deviceType || monitorDevice.value?.deviceType
)
const deviceAddress = computed(() => assetDevice.value?.address || monitorDevice.value?.address || '')

const effectiveCanMonitor = computed(() => Boolean(monitorDetail.value) || assetCaps.value.canMonitor)
const effectiveCanManage = computed(
  () => assetCaps.value.canManage || Boolean(monitorDetail.value?.canManage)
)
const effectiveCanBind = computed(
  () => assetCaps.value.canBind || Boolean(monitorDetail.value?.canConfigure)
)

const availableTabs = computed(() =>
  resolveAvailableTabs({
    deviceType: deviceType.value,
    canMonitor: Boolean(monitorDetail.value),
    canManage: effectiveCanManage.value,
    keyAbnormalCount: monitorDevice.value?.keyAbnormal,
    unsavedConfig: monitorDetail.value?.telemetry?.inspection?.configStatus?.consistent === false
  })
)

const activeTab = computed<NetworkWorkbenchTab>(() =>
  resolveActiveTab(route.query.tab, availableTabs.value)
)

async function loadAll(background = false) {
  const id = resolvedDeviceId.value
  const seq = ++loadSeq
  if (!id) {
    fatalError.value = '设备编号无效'
    initialLoading.value = false
    return
  }

  if (!background && !assetDevice.value && !monitorDetail.value) {
    initialLoading.value = true
  } else if (!background) {
    refreshing.value = true
  }

  const canReadAsset = !permissions.ready || permissions.has('asset_network_devices')
  const canReadMonitorPerm = !permissions.ready || permissions.has('network_device_monitoring')

  let nextAsset: NetworkDevice | null = null
  let nextMonitor: NetworkMonitorDetail | null = null
  let notFound = false

  if (canReadAsset) {
    try {
      const res = await getNetworkDevice(id)
      if (seq !== loadSeq) return
      nextAsset = res.device
      assetCaps.value = {
        canManage: res.canManage,
        canBind: res.canBind,
        canMonitor: res.canMonitor
      }
      isMonitorOnly.value = false
    } catch (err) {
      if (seq !== loadSeq) return
      const code = extractErrorCode(err)
      if (code === 404) {
        notFound = true
      } else if (code === 403) {
        isMonitorOnly.value = true
      }
    }
  } else {
    isMonitorOnly.value = true
  }

  const shouldLoadMonitor = !notFound && (
    nextAsset ? assetCaps.value.canMonitor : canReadMonitorPerm
  )

  if (shouldLoadMonitor) {
    try {
      nextMonitor = await getNetworkMonitorDetail(id)
      if (seq !== loadSeq) return
    } catch (err) {
      if (seq !== loadSeq) return
      if (extractErrorCode(err) === 404) {
        notFound = true
      }
    }
  }

  if (seq !== loadSeq) return

  if (nextAsset) assetDevice.value = nextAsset
  if (nextMonitor) monitorDetail.value = nextMonitor

  if (notFound || (!assetDevice.value && !monitorDetail.value)) {
    fatalError.value = notFound ? '该网络设备不存在或已被删除' : '加载设备详情失败，请检查权限或稍后重试'
  } else {
    fatalError.value = ''
  }

  initialLoading.value = false
  refreshing.value = false
}

function updateQuery(patch: Record<string, string | number | undefined>, replace = true) {
  const nextQuery = { ...route.query }
  for (const [key, val] of Object.entries(patch)) {
    if (val === undefined || val === '') {
      delete nextQuery[key]
    } else {
      nextQuery[key] = String(val)
    }
  }
  const nav = replace ? router.replace : router.push
  void nav.call(router, { query: nextQuery })
}

function selectTab(tab: NetworkWorkbenchTab) {
  updateQuery({
    tab,
    section: tab === 'settings' ? route.query.section as string | undefined : undefined
  })
}

function openSettingsSection(section: NetworkSettingsSection) {
  updateQuery({ tab: 'settings', section }, false)
}

function handleSelectEvent(event: NetworkLinkEvent) {
  updateQuery({
    tab: 'monitor',
    interface: event.interfaceIndex,
    event: event.id
  }, false)
}

function handleClearEvent(interfaceIndex?: number) {
  updateQuery({
    interface: interfaceIndex,
    event: undefined
  })
}

function handleBasicUpdated(saved: NetworkDevice) {
  assetDevice.value = saved
  void loadAll(true)
}

async function runInspect() {
  if (!resolvedDeviceId.value || inspecting.value) return
  inspecting.value = true
  try {
    await triggerNetworkInspection(resolvedDeviceId.value)
    ElMessage.success('已触发立即巡检，将在下一轮 SSH 采集中刷新数据')
    await loadAll(true)
  } catch {
    // Error handled by request interceptor.
  } finally {
    inspecting.value = false
  }
}

function goBack() {
  void router.push(resolvedBackPath.value)
}

function goBackToAssetList() {
  void router.push(isMonitorOnly.value ? '/monitor/network-devices' : '/asset/network-devices')
}

watch(resolvedDeviceId, () => {
  assetDevice.value = null
  monitorDetail.value = null
  fatalError.value = ''
  void loadAll(false)
}, { immediate: true })

let timer: number | undefined
onMounted(() => {
  timer = window.setInterval(() => {
    if (!document.hidden && !initialLoading.value && !refreshing.value && activeTab.value !== 'settings') {
      void loadAll(true)
    }
  }, 30000)
})

onBeforeUnmount(() => {
  loadSeq++
  if (timer) window.clearInterval(timer)
})
</script>

<style scoped>
.nd-skeleton-shell {
  padding: 20px;
}

.nd-workbench-body {
  min-width: 0;
}
</style>
