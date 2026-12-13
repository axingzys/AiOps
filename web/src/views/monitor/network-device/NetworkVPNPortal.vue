<template>
  <section class="asset-table-panel portal">
    <header>
      <h3>SSL VPN 入口</h3>
      <el-button v-if="canConfigure" size="small" @click="handleConfigure">{{ probe || unavailable ? '更改关联' : '关联探测' }}</el-button>
    </header>
    <div v-if="probe" class="portal-body">
      <div class="portal-target">
        <router-link :to="{ path: '/monitor/domain', query: { monitorId: probe.id } }">{{ probe.name }}</router-link>
        <span class="target" :title="probe.target">{{ probe.target }}</span>
      </div>
      <div class="portal-status">
        <el-tag :type="tone" size="small" effect="plain">{{ statuses[probe.status] || '待检测' }}</el-tag>
        <span v-if="probe.responseTime != null">{{ Number(probe.responseTime.toFixed(2)) }} ms</span>
      </div>
      <dl><dt>探测位置</dt><dd>{{ probe.location }}</dd></dl>
      <dl><dt>最近检查</dt><dd>{{ timeText(probe.lastCheck) }}</dd></dl>
    </div>
    <p v-else class="portal-empty">{{ unavailable ? '关联的探测暂不可查看，请确认权限或更改关联。' : '关联可用性监控中的 HTTPS 探测，查看入口连通情况。' }}</p>

    <el-dialog v-model="visible" title="关联 SSL VPN 入口" width="min(530px, calc(100% - 24px))" destroy-on-close>
      <el-form label-position="top" :disabled="saving">
        <el-form-item label="HTTPS 可用性监控">
          <el-select v-model="selected" :loading="loading" filterable class="full-select" aria-label="HTTPS 可用性监控">
            <el-option label="解除关联" :value="0" />
            <el-option v-for="choice in choices" :key="choice.id" :label="choice.name" :value="choice.id">
              <span>{{ choice.name }}</span><span class="option-target">{{ choice.target }}</span>
            </el-option>
          </el-select>
        </el-form-item>
        <el-alert v-if="loadError" title="加载 HTTPS 探测失败" show-icon :closable="false" type="error" />
        <router-link v-else-if="!loading" to="/monitor/domain">在可用性监控中管理探测</router-link>
      </el-form>
      <template #footer>
        <el-button :disabled="saving" @click="visible = false">取消</el-button>
        <el-button type="primary" :loading="saving" :disabled="loading || (loadError && selected !== 0)" @click="save">保存</el-button>
      </template>
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { listVPNPortalProbes, saveNetworkVPNPortal, type NetworkVPNPortal } from '@/api/networkDeviceMonitoring'
import { timeText } from './presentation'

const props = defineProps<{ deviceId: number; probe?: NetworkVPNPortal; unavailable?: boolean; canConfigure?: boolean; externalConfigure?: boolean }>()
const emit = defineEmits<{ changed: []; configure: [] }>()
function handleConfigure() {
  if (props.externalConfigure) {
    emit('configure')
    return
  }
  void openSettings()
}
const statuses: Record<string, string> = { normal: '可达', abnormal: '异常', pending: '待确认', paused: '暂停', maintenance: '维护中', unknown: '待检测' }
const tone = computed(() => {
  switch (props.probe?.status) {
    case 'normal': return 'success'
    case 'abnormal': return 'danger'
    case 'pending':
    case 'maintenance': return 'warning'
    default: return 'info'
  }
})
const visible = ref(false)
const loading = ref(false)
const saving = ref(false)
const loadError = ref(false)
const selected = ref<number>()
const choices = ref<Awaited<ReturnType<typeof listVPNPortalProbes>>>([])

async function openSettings() {
  selected.value = props.probe?.id
  visible.value = true
  loading.value = true
  loadError.value = false
  try {
    choices.value = await listVPNPortalProbes()
    if (props.probe && !choices.value.some(choice => choice.id === props.probe?.id)) {
      choices.value.push(props.probe)
    }
  } catch {
    loadError.value = true
  } finally {
    loading.value = false
  }
}

async function save() {
  if (selected.value == null) {
    ElMessage.warning('请选择 HTTPS 探测')
    return
  }
  saving.value = true
  try {
    await saveNetworkVPNPortal(props.deviceId, selected.value)
    visible.value = false
    ElMessage.success(selected.value ? '入口探测已关联' : '入口探测已解除关联')
    emit('changed')
  } catch {
    // The API client shows the error.
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.portal { margin-bottom: 12px; }
.portal header { display: flex; justify-content: space-between; align-items: center; gap: 10px; padding: 12px 16px; border-bottom: 1px solid var(--el-border-color-lighter); }
.portal h3 { margin: 0; font-size: 15px; }
.portal-body { display: grid; grid-template-columns: minmax(220px, 2fr) repeat(3, minmax(106px, 1fr)); gap: 12px 20px; align-items: center; padding: 12px 16px; }
.portal-target { min-width: 0; }
.portal-target a { display: block; color: var(--el-color-primary); font-weight: 600; }
.target { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.portal-status { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.portal dl { margin: 0; }
.portal dd { margin: 4px 0 0; overflow-wrap: anywhere; }
.target, .portal dt, .portal-empty, .option-target { color: var(--el-text-color-secondary); font-size: 12px; }
.portal-empty { margin: 0; padding: 14px 16px; }
.option-target { margin-left: 10px; }
.full-select { width: 100%; }
@media (max-width: 820px) { .portal-body { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 400px) { .portal-body { grid-template-columns: 1fr; } }
</style>
