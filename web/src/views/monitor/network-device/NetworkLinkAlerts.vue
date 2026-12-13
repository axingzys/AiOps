<template>
  <section class="asset-table-panel monitor-section">
    <header class="section-header">
      <div class="alert-heading">
        <h3>设备与链路告警</h3>
        <el-radio-group v-model="tab" size="small" aria-label="告警分类">
          <el-radio-button value="link">关键接口链路 ({{ events.length }})</el-radio-button>
          <el-radio-button value="device">健康与容量 ({{ deviceAlerts.length }})</el-radio-button>
        </el-radio-group>
      </div>
      <el-button v-if="canConfigure" size="small" @click="handleConfigure">阈值与通知配置</el-button>
    </header>

    <el-table v-if="tab === 'link'" :data="events" row-key="id" class="asset-list-table" max-height="290" empty-text="暂无关键接口告警">
      <el-table-column label="时间" min-width="170">
        <template #default="{ row }">{{ timeText(row.occurredAt) }}</template>
      </el-table-column>
      <el-table-column label="接口" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">{{ row.interfaceName || row.interfaceIndex }}</template>
      </el-table-column>
      <el-table-column label="事件" min-width="105">
        <template #default="{ row }">
          <el-tag :type="row.kind === 'down' ? 'danger' : 'success'" size="small" effect="plain">{{ row.kind === 'down' ? '掉线' : '恢复' }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column v-if="events.some(row => row.delivery)" label="通知" min-width="105">
        <template #default="{ row }">{{ deliveryText[row.delivery as keyof typeof deliveryText] || '—' }}</template>
      </el-table-column>
      <el-table-column label="操作" width="104">
        <template #default="{ row }"><el-button link type="primary" @click="$emit('view', row)">查看趋势</el-button></template>
      </el-table-column>
    </el-table>

    <el-table v-else :data="deviceAlerts" row-key="id" class="asset-list-table" max-height="290" empty-text="暂无健康与容量告警">
      <el-table-column label="时间" min-width="165">
        <template #default="{ row }">{{ timeText(row.occurredAt) }}</template>
      </el-table-column>
      <el-table-column label="对象" min-width="110" show-overflow-tooltip>
        <template #default="{ row }">{{ row.target || '设备' }}</template>
      </el-table-column>
      <el-table-column label="状态" width="90">
        <template #default="{ row }">
          <el-tag :type="row.kind === 'recovered' ? 'success' : (row.severity === 'critical' ? 'danger' : (row.severity === 'info' ? 'info' : 'warning'))" size="small" effect="plain">
            {{ row.kind === 'recovered' ? '恢复' : (row.kind === 'event' ? '事件' : '触发') }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column label="告警内容" min-width="260" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.summary }}</div>
          <div v-if="row.detail && row.detail !== row.summary" class="alert-detail">{{ row.detail }}</div>
        </template>
      </el-table-column>
      <el-table-column v-if="deviceAlerts.some(row => row.delivery)" label="通知" width="100">
        <template #default="{ row }">{{ deliveryText[row.delivery as keyof typeof deliveryText] || '—' }}</template>
      </el-table-column>
    </el-table>

    <el-dialog v-model="visible" title="配置告警阈值与通知" width="min(560px, calc(100% - 24px))" destroy-on-close>
      <el-form label-position="top" :disabled="saving">
        <el-form-item label="统一通知通道">
          <el-select v-model="form.channelId" :loading="loading" class="full-select" filterable aria-label="通知通道">
            <el-option label="仅在平台记录" :value="0" />
            <el-option v-for="channel in channels" :key="channel.id" :label="channel.name" :value="channel.id" />
          </el-select>
        </el-form-item>
        <el-alert v-if="loadError" title="加载告警通道失败" show-icon :closable="false" type="error" class="form-alert" />

        <div class="threshold-grid">
          <el-form-item label="CPU 阈值 (%)"><el-input-number v-model="form.cpuThreshold" :min="0" :max="100" /></el-form-item>
          <el-form-item label="内存阈值 (%)"><el-input-number v-model="form.memoryThreshold" :min="0" :max="100" /></el-form-item>
          <el-form-item label="温度阈值 (°C)"><el-input-number v-model="form.temperatureThreshold" :min="0" :max="200" /></el-form-item>
          <el-form-item label="关键口利用率 (%)"><el-input-number v-model="form.utilizationThreshold" :min="0" :max="100" /></el-form-item>
          <el-form-item label="VPN 地址池 (%)"><el-input-number v-model="form.vpnPoolThreshold" :min="0" :max="100" /></el-form-item>
          <el-form-item label="证书临期 (天)"><el-input-number v-model="form.certExpireDays" :min="0" :max="365" /></el-form-item>
        </div>

        <div class="switch-grid">
          <el-checkbox v-model="form.errorRateEnabled">关键口错包/丢包</el-checkbox>
          <el-checkbox v-model="form.rebootEnabled">设备重启检测</el-checkbox>
          <el-checkbox v-model="form.hardwareEnabled">风扇/电源异常</el-checkbox>
          <el-checkbox v-model="form.unsavedConfigEnabled">未保存配置提示</el-checkbox>
          <el-checkbox v-model="form.pppoeDownEnabled">PPPoE 拨号中断</el-checkbox>
          <el-checkbox v-model="form.publicIpChangeEnabled">外网 IP 变更通知</el-checkbox>
          <el-checkbox v-model="form.ipsecDownEnabled">IPsec 隧道中断</el-checkbox>
        </div>
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="visible = false">取消</el-button>
        <el-button type="primary" :loading="saving" :disabled="loading || loadError" @click="save">保存</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import {
  listNetworkLinkChannels,
  saveNetworkAlertPolicy,
  type NetworkAlertPolicy,
  type NetworkDeviceAlertEvent,
  type NetworkLinkEvent
} from '@/api/networkDeviceMonitoring'
import { timeText } from './presentation'

const props = defineProps<{
  deviceId: number
  events: NetworkLinkEvent[]
  deviceAlerts: NetworkDeviceAlertEvent[]
  alertPolicy?: NetworkAlertPolicy | null
  channelId: number
  canConfigure: boolean
  externalConfigure?: boolean
}>()
const emit = defineEmits<{ view: [NetworkLinkEvent]; changed: []; configure: [] }>()
function handleConfigure() {
  if (props.externalConfigure) {
    emit('configure')
    return
  }
  void openSettings()
}
const deliveryText = { pending: '待发送', success: '已发送', failed: '发送失败', cancelled: '已取消' }

const tab = ref<'link' | 'device'>(props.events.length === 0 && props.deviceAlerts.length > 0 ? 'device' : 'link')
const visible = ref(false)
const loading = ref(false)
const saving = ref(false)
const loadError = ref(false)
const channels = ref<Awaited<ReturnType<typeof listNetworkLinkChannels>>>([])

const defaultPolicy = (): NetworkAlertPolicy => ({
  channelId: props.channelId || 0,
  cpuThreshold: 85,
  memoryThreshold: 85,
  temperatureThreshold: 70,
  utilizationThreshold: 85,
  vpnPoolThreshold: 85,
  certExpireDays: 30,
  errorRateEnabled: true,
  rebootEnabled: true,
  hardwareEnabled: true,
  unsavedConfigEnabled: true,
  pppoeDownEnabled: true,
  publicIpChangeEnabled: true,
  ipsecDownEnabled: true
})
const form = reactive<NetworkAlertPolicy>(defaultPolicy())

async function openSettings() {
  Object.assign(form, defaultPolicy(), props.alertPolicy || {}, {
    channelId: props.alertPolicy?.channelId ?? props.channelId ?? 0
  })
  visible.value = true
  loading.value = true
  loadError.value = false
  try {
    channels.value = await listNetworkLinkChannels()
    if (form.channelId && !channels.value.some(channel => channel.id === form.channelId)) {
      channels.value.push({ id: form.channelId, name: '原通道已停用或移除', channelType: '' })
    }
  } catch {
    loadError.value = true
  } finally {
    loading.value = false
  }
}

async function save() {
  saving.value = true
  try {
    await saveNetworkAlertPolicy(props.deviceId, { ...form })
    visible.value = false
    ElMessage.success('告警阈值与通知已保存')
    emit('changed')
  } catch {
    // The API client shows the error.
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.monitor-section { margin-bottom: 12px; }
.section-header { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 10px; padding: 12px 16px; }
.alert-heading { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.section-header h3 { margin: 0; font-size: 15px; }
.alert-detail { color: var(--el-text-color-secondary); font-size: 12px; }
.full-select { width: 100%; }
.form-alert { margin-bottom: 12px; }
.threshold-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0 12px; }
.switch-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 12px; padding-top: 4px; }
@media (max-width: 520px) { .threshold-grid, .switch-grid { grid-template-columns: 1fr; } }
</style>
