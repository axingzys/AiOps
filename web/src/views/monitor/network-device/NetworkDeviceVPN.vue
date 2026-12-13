<template>
  <section class="asset-table-panel vpn-panel">
    <header class="vpn-header">
      <div class="vpn-heading">
        <h3>VPN 在线用户</h3>
        <el-tag v-if="view" :type="collectionTone[view.status]" size="small" effect="plain">
          {{ collectionLabel[view.status] }}
        </el-tag>
      </div>
      <el-button v-if="view?.canConfigure" plain size="small" @click="handleConfigure">配置 VPN 采集</el-button>
    </header>

    <div v-loading="loading" class="vpn-body">
      <el-alert v-if="loadError" title="VPN 状态读取失败，请刷新页面重试" type="error" :closable="false" show-icon />
      <el-alert v-else-if="view?.lastError" :title="view.lastError" type="warning" :closable="false" show-icon />

      <div v-if="view?.count != null" class="vpn-summary">
        <div class="vpn-count"><strong>{{ number.format(view.count) }}</strong><span>人在线</span></div>
        <span class="vpn-time">{{ view.status === 'ok' ? '采样于' : '上次采样' }} {{ timeText(view.lastSuccessAt ?? null) }}</span>
      </div>
      <p v-else-if="view && !view.lastError && !loadError" class="vpn-empty">
        {{ view.status === 'waiting' ? '等待首次采集' : 'VPN 采集未启用' }}
      </p>

      <div v-if="view?.ipPools?.length" class="vpn-pools">
        <div v-for="pool in view.ipPools" :key="pool.name" class="vpn-pool-item">
          <div class="vpn-pool-head">
            <span>{{ pool.name }}</span>
            <strong>{{ pool.used }} / {{ pool.total }}（{{ poolPct(pool) }}%）</strong>
          </div>
          <el-progress :percentage="poolPct(pool)" :status="poolProgressStatus(pool)" :show-text="false" :stroke-width="6" />
        </div>
      </div>

      <template v-if="view?.count != null">
        <div class="vpn-controls">
          <el-radio-group v-model="tab" aria-label="VPN 用户视图">
            <el-radio-button value="users">在线明细</el-radio-button>
            <el-radio-button value="trend">人数趋势</el-radio-button>
          </el-radio-group>
          <el-select v-if="tab === 'users' && view.canViewUsers && view.gateways?.length" v-model="gateway" aria-label="筛选虚拟网关" class="vpn-gateway">
            <el-option value="" label="全部虚拟网关" />
            <el-option v-for="item in view.gateways" :key="item.name" :value="item.name" :label="`${item.name} (${item.count})`" />
          </el-select>
          <el-radio-group v-if="tab === 'trend'" v-model="range" aria-label="VPN 人数趋势时间范围">
            <el-radio-button value="1h">近 1 小时</el-radio-button>
            <el-radio-button value="24h">近 24 小时</el-radio-button>
            <el-radio-button value="7d">近 7 天</el-radio-button>
          </el-radio-group>
        </div>

        <template v-if="tab === 'users'">
          <p v-if="!view.canViewUsers" class="vpn-empty">查看用户名和分配 IP 需要设备管理权限</p>
          <template v-else>
            <el-table :data="visibleUsers" class="asset-table-modern" empty-text="暂无在线用户">
              <el-table-column prop="username" label="用户名" min-width="130" show-overflow-tooltip />
              <el-table-column prop="assignedIp" label="分配 IP" min-width="130" show-overflow-tooltip>
                <template #default="{ row }">{{ row.assignedIp || '未分配' }}</template>
              </el-table-column>
              <el-table-column prop="clientIp" label="接入 IP" min-width="130" show-overflow-tooltip>
                <template #default="{ row }">{{ row.clientIp || '—' }}</template>
              </el-table-column>
              <el-table-column prop="gateway" label="虚拟网关" min-width="120" show-overflow-tooltip />
              <el-table-column label="隧道 / 认证" min-width="120" show-overflow-tooltip>
                <template #default="{ row }">
                  {{ [row.tunnelMode, row.authMode].filter(Boolean).join(' · ') || '—' }}
                </template>
              </el-table-column>
              <el-table-column label="用户组 / 角色" min-width="140" show-overflow-tooltip>
                <template #default="{ row }">
                  {{ [row.group, row.role].filter(Boolean).join(' · ') || '—' }}
                </template>
              </el-table-column>
              <el-table-column label="累计流量 (上/下)" min-width="145">
                <template #default="{ row }">
                  <span v-if="row.upstreamMB != null || row.downstreamMB != null">
                    {{ mbText(row.upstreamMB) }} / {{ mbText(row.downstreamMB) }}
                  </span>
                  <span v-else>—</span>
                </template>
              </el-table-column>
              <el-table-column label="在线时长" min-width="100">
                <template #default="{ row }">{{ durationSinceText(row.loginAt) }}</template>
              </el-table-column>
              <el-table-column label="上线时间" min-width="165">
                <template #default="{ row }">{{ timeText(row.loginAt) }}</template>
              </el-table-column>
            </el-table>
            <el-pagination v-if="users.length > pageSize" v-model:current-page="page" class="vpn-pagination"
              :page-size="pageSize" :total="users.length" layout="total, prev, pager, next" />
          </template>
        </template>
        <div v-else v-loading="trendLoading" class="vpn-trend">
          <el-alert v-if="trendError" title="VPN 人数趋势暂不可用" type="error" :closable="false" show-icon />
          <div v-else-if="hasTrend" ref="chartElement" class="vpn-chart" role="img" aria-label="VPN 在线人数趋势" />
          <p v-else-if="!trendLoading" class="vpn-empty">当前时段暂无人数样本</p>
        </div>
      </template>
    </div>

    <el-dialog v-model="settingsVisible" title="配置 VPN 采集" width="min(520px, 94vw)" append-to-body>
      <el-form label-position="top">
        <el-form-item label="采集华为 SSL VPN 在线用户"><el-switch v-model="settings.enabled" /></el-form-item>
        <template v-if="settings.enabled">
          <el-form-item label="SSH 凭据" required>
            <el-select v-model="settings.credentialId" :loading="credentialsLoading" placeholder="选择只读 SSH 凭据" class="full-width">
              <el-option v-for="option in credentials" :key="option.id" :value="option.id" :label="option.name" />
            </el-select>
          </el-form-item>
          <el-alert v-if="credentialsError" title="凭据加载失败，请重新打开配置" type="warning" :closable="false" />
          <el-form-item label="SSH 端口"><el-input-number v-model="settings.port" :min="1" :max="65535" /></el-form-item>
          <el-form-item label="SSH 证书 SHA-256 指纹" required>
            <el-input v-model="settings.fingerprint" maxlength="100" placeholder="支持带冒号的指纹格式" />
          </el-form-item>
        </template>
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="settingsVisible = false">取消</el-button>
        <el-button class="asset-primary-action" :loading="saving" @click="saveSettings">保存</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import * as echarts from 'echarts'
import { ElMessage } from 'element-plus'
import { getCredentialOptions, type CredentialOption } from '@/api/credential'
import {
  getNetworkVPN,
  getNetworkVPNTrend,
  saveNetworkVPNSettings,
  type NetworkMonitoringDevice,
  type NetworkTrafficRange,
  type NetworkVPNDetail,
  type NetworkVPNGatewayTrend,
  type NetworkVPNIPPool,
  type NetworkVPNPoint,
  type NetworkVPNSettings
} from '@/api/networkDeviceMonitoring'
import { collectionLabel, collectionTone, durationSinceText, mbText, timeText } from './presentation'

const props = defineProps<{ device: NetworkMonitoringDevice; externalConfigure?: boolean }>()
const emit = defineEmits<{ configure: [] }>()
function handleConfigure() {
  if (props.externalConfigure) {
    emit('configure')
    return
  }
  void openSettings()
}
const number = new Intl.NumberFormat('zh-CN')
const view = ref<NetworkVPNDetail>()
const loading = ref(true)
const loadError = ref(false)
let request = 0
async function load() {
  const current = ++request
  try {
    const result = await getNetworkVPN(props.device.id)
    if (current === request) {
      view.value = result
      loadError.value = false
    }
  } catch {
    if (current === request) loadError.value = true
  } finally {
    if (current === request) loading.value = false
  }
}
watch(() => props.device, load, { immediate: true })

function poolPct(pool: NetworkVPNIPPool) {
  if (!pool.total) return 0
  return Math.min(100, Math.round((pool.used / pool.total) * 1000) / 10)
}
function poolProgressStatus(pool: NetworkVPNIPPool) {
  const pct = poolPct(pool)
  if (pct >= 95) return 'exception'
  if (pct >= 80) return 'warning'
  return ''
}

const tab = ref<'users' | 'trend'>('users')
const gateway = ref('')
const page = ref(1)
const pageSize = 20
const users = computed(() => (view.value?.users || []).filter(user => !gateway.value || user.gateway === gateway.value))
const visibleUsers = computed(() => users.value.slice((page.value - 1) * pageSize, page.value * pageSize))
watch(gateway, () => { page.value = 1 })
watch(view, current => {
  if (gateway.value && !current?.gateways?.some(item => item.name === gateway.value)) gateway.value = ''
  page.value = Math.min(page.value, Math.max(1, Math.ceil(users.value.length / pageSize)))
})

const range = ref<NetworkTrafficRange>('1h')
const points = ref<NetworkVPNPoint[]>([])
const gatewayTrends = ref<NetworkVPNGatewayTrend[]>([])
const trendLoading = ref(false)
const trendError = ref(false)
let trendRequest = 0
watch([tab, range, () => props.device], async ([selected, window], [previous, previousWindow]) => {
  const current = ++trendRequest
  if (selected !== 'trend') return
  if (previous !== selected || previousWindow !== window) {
    points.value = []
    gatewayTrends.value = []
    trendLoading.value = true
  }
  try {
    const result = await getNetworkVPNTrend(props.device.id, window)
    if (current === trendRequest) {
      points.value = result.points
      gatewayTrends.value = result.gateways || []
      trendError.value = false
    }
  } catch {
    if (current === trendRequest) trendError.value = true
  } finally {
    if (current === trendRequest) trendLoading.value = false
  }
})

const chartElement = ref<HTMLElement>()
const hasTrend = computed(() => points.value.some(point => point.count != null))
let chart: echarts.ECharts | undefined
let resize: ResizeObserver | undefined
function disposeChart() {
  resize?.disconnect()
  chart?.dispose()
  chart = undefined
  resize = undefined
}
watch([chartElement, points, gatewayTrends], () => {
  if (!chartElement.value) {
    disposeChart()
    return
  }
  if (!chart) {
    chart = echarts.init(chartElement.value)
    resize = new ResizeObserver(() => chart?.resize())
    resize.observe(chartElement.value)
  }
  const series = [
    { name: '总在线人数', type: 'line', symbolSize: 5, connectNulls: false, data: points.value.map(point => [point.time, point.count]) },
    ...gatewayTrends.value.map(gw => ({
      name: gw.name, type: 'line', symbolSize: 4, connectNulls: false, data: gw.points.map(p => [p.time, p.count])
    }))
  ]
  chart.setOption({
    animation: false,
    color: ['#2463eb', '#078a80', '#d97706', '#7c3aed', '#0284c7'],
    legend: { top: 0, left: 12 },
    grid: { top: 38, left: 12, right: 18, bottom: 12, containLabel: true },
    tooltip: {
      trigger: 'axis', confine: true,
      valueFormatter: value => value == null || value === '-'
        ? '暂无样本' : `${Number(value).toLocaleString('zh-CN', { maximumFractionDigits: 1 })} 人`
    },
    xAxis: { type: 'time', axisLabel: { hideOverlap: true } },
    yAxis: { type: 'value', name: '人数', min: 0, minInterval: 1 },
    series
  }, { notMerge: true })
}, { flush: 'post' })
onBeforeUnmount(() => { request++; trendRequest++; disposeChart() })

const settingsVisible = ref(false)
const saving = ref(false)
const settings = reactive<NetworkVPNSettings>({ enabled: false, credentialId: 0, port: 22, fingerprint: '' })
const credentials = ref<CredentialOption[]>([])
const credentialsLoading = ref(false)
const credentialsError = ref(false)
async function openSettings() {
  Object.assign(settings, view.value?.settings || { enabled: false, credentialId: 0, port: 22, fingerprint: '' })
  settingsVisible.value = true
  credentialsLoading.value = true
  credentialsError.value = false
  try {
    credentials.value = await getCredentialOptions({ purpose: 'network_device.vpn' })
  } catch {
    credentials.value = []
    credentialsError.value = true
  } finally {
    credentialsLoading.value = false
  }
}

async function saveSettings() {
  const fingerprint = settings.fingerprint.trim().replace(/:/g, '')
  if (settings.enabled && (!settings.credentialId || !/^[\da-f]{64}$/i.test(fingerprint))) {
    ElMessage.warning('请选择 SSH 凭据并填写有效的证书指纹')
    return
  }
  saving.value = true
  try {
    await saveNetworkVPNSettings(props.device.id, { ...settings, fingerprint })
    settingsVisible.value = false
    await load()
  } catch {
    // The request interceptor reports validation and permission errors.
  } finally {
    saving.value = false
  }
}
</script>

<style scoped lang="scss">
.vpn-panel { margin-bottom: 12px; }
.vpn-header, .vpn-heading, .vpn-summary, .vpn-controls { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; }
.vpn-header { justify-content: space-between; padding: 14px 16px; border-bottom: 1px solid var(--el-border-color-lighter); }
.vpn-heading h3 { margin: 0; font-size: 14px; }
.vpn-body { padding: 12px 16px; }
.vpn-summary { min-height: 42px; margin: 4px 0 12px; }
.vpn-count { color: var(--el-text-color-primary); display: inline-flex; align-items: baseline; gap: 6px; }
.vpn-count strong { font-size: 24px; font-variant-numeric: tabular-nums; }
.vpn-time, .vpn-empty { color: var(--el-text-color-secondary); font-size: 13px; }
.vpn-pools { display: grid; grid-template-columns: repeat(auto-fit, minmax(210px, 1fr)); gap: 10px; margin-bottom: 12px; }
.vpn-pool-item { padding: 8px 10px; border: 1px solid var(--el-border-color-lighter); border-radius: 6px; }
.vpn-pool-head { display: flex; justify-content: space-between; gap: 8px; font-size: 12px; margin-bottom: 6px; color: var(--el-text-color-secondary); }
.vpn-pool-head strong { color: var(--el-text-color-primary); font-variant-numeric: tabular-nums; }
.vpn-controls { justify-content: space-between; margin-bottom: 10px; }
.vpn-gateway { width: min(240px, 100%); }
.vpn-pagination { justify-content: flex-end; margin-top: 10px; }
.vpn-empty { margin: 6px 0; padding: 6px 0; }
.vpn-trend { min-height: 48px; }
.vpn-chart { height: 230px; }
.full-width { width: 100%; }
</style>
