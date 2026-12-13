<template>
  <el-dialog :model-value="modelValue" title="监控数据源 · Prometheus" width="720px" class="cluster-datasource-dialog" :close-on-click-modal="false" :close-on-press-escape="!busy" :show-close="!busy" @update:model-value="emit('update:modelValue', $event)">
    <p class="datasource-intro">{{ clusterName || '当前集群' }} 的监控历史与 PVC 用量共用此 Prometheus 数据源。CPU、内存的当前用量通过集群 Metrics API 获取；PVC 的当前用量与趋势需要 Prometheus 采集 kubelet 卷用量指标。</p>
    <el-alert v-if="!isAdmin" type="info" title="请联系平台管理员配置数据源" :closable="false" show-icon />
    <template v-else>
      <el-alert v-if="errorText" type="error" :title="errorText" :closable="false" show-icon />
      <el-alert v-if="resultText" type="success" :title="resultText" :closable="false" show-icon />
      <el-alert v-if="loaded && bound && !form.scope" type="warning" title="已有连接尚未确认数据范围，请选择独立或共享数据源后测试并保存。" :closable="false" show-icon />
      <el-form v-loading="loading" :model="form" label-position="top" class="datasource-form" :disabled="busy || loading || !loaded">
        <el-form-item label="数据范围" required>
          <el-select v-model="form.scope" aria-label="Prometheus 数据范围" placeholder="请选择数据范围">
            <el-option label="独立数据源：只采集当前集群" value="dedicated" />
            <el-option label="共享数据源：采集多个集群" value="shared" />
          </el-select>
        </el-form-item>
        <template v-if="form.scope === 'shared'">
          <el-form-item label="集群标签名称" required><el-input v-model="form.clusterLabel" placeholder="例如 cluster" /></el-form-item>
          <el-form-item label="当前集群标签值" required><el-input v-model="form.clusterValue" placeholder="填写采集配置中的实际标签值" /></el-form-item>
          <p class="datasource-help">所有指标查询都会限定此标签。请确认 Pod、节点、副本和存储指标都具有该集群标签。</p>
        </template>
        <el-form-item label="连接方式">
          <el-select v-model="form.accessMode" aria-label="Prometheus 连接方式">
            <el-option label="集群内 Service" value="kube_api_proxy" />
            <el-option label="外部 Prometheus 地址" value="direct_external" />
            <el-option label="Ingress 地址" value="ingress_http" />
          </el-select>
        </el-form-item>
        <template v-if="form.accessMode === 'kube_api_proxy'">
          <el-form-item label="命名空间" required><el-input v-model="form.namespace" placeholder="monitoring" /></el-form-item>
          <el-form-item label="Service 名称" required><el-input v-model="form.serviceName" placeholder="prometheus" /></el-form-item>
          <el-form-item label="Service 端口" required><el-input-number v-model="form.servicePort" :min="1" :max="65535" /></el-form-item>
        </template>
        <el-form-item v-else label="Prometheus 地址" required><el-input v-model="form.externalUrl" placeholder="https://prometheus.example.com" /></el-form-item>
        <el-collapse>
          <el-collapse-item title="高级连接设置" name="advanced">
            <el-form-item v-if="form.accessMode === 'kube_api_proxy'" label="Service 端口名称（可选）"><el-input v-model="form.portName" /></el-form-item>
            <template v-else>
              <el-form-item label="Host 请求头（可选）"><el-input v-model="form.hostHeader" /></el-form-item>
              <el-checkbox v-model="form.insecureSkipTls">跳过 TLS 证书校验</el-checkbox>
            </template>
          </el-collapse-item>
        </el-collapse>
      </el-form>
      <section v-if="checks.length" class="datasource-checks" aria-label="数据源检测结果" aria-live="polite">
        <p>本次检测：{{ checkedAt ? new Date(checkedAt).toLocaleString() : '已完成' }}。连接通过与指标完整分别判断。</p>
        <div v-for="check in checks" :key="check.key" class="datasource-check">
          <span>{{ check.name }}</span>
          <el-tag :type="check.status === 'success' ? 'success' : check.status === 'error' ? 'danger' : 'warning'" size="small">{{ check.status === 'success' ? '通过' : check.status === 'error' ? '失败' : '待检查' }}</el-tag>
          <span class="datasource-check-message">{{ check.message }}</span>
        </div>
      </section>
      <p class="datasource-help">配置保存不会安装监控组件。CPU、内存、副本和存储趋势需要相应采集指标；管理员测试成功后，其他用户仍需具有实际查询权限。</p>
      <p class="datasource-help">连接通过不代表每个 PVC 都有用量。未被活跃 Pod 使用的 PVC 可能没有实时指标，重新保存数据源不会补齐这些数据。</p>
    </template>
    <template #footer>
      <el-button v-if="isAdmin && loaded && bound" type="danger" plain :disabled="busy" :loading="action === 'unbind'" @click="unbind">解除绑定</el-button>
      <el-button :disabled="busy" @click="emit('update:modelValue', false)">关闭</el-button>
      <el-button v-if="isAdmin && !loaded" :loading="loading" @click="load">重新加载</el-button>
      <el-button v-if="isAdmin" :disabled="!loaded || busy" :loading="action === 'test'" @click="submit(false)">测试连接</el-button>
      <el-button v-if="isAdmin" type="primary" :disabled="!loaded || busy" :loading="action === 'save'" @click="submit(true)">测试并保存</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { ElMessageBox } from 'element-plus'
import { usePermissionStore } from '@/stores/permission'
import { getClusterPrometheus, saveClusterPrometheus, testClusterPrometheus, unbindClusterPrometheus } from '@/api/clusterDatasource'
import type { PrometheusBindParams, PrometheusCandidateStatus } from '@/api/kubernetes'
import { isStorageWorkbenchRequestCanceled } from '@/api/storageWorkbench'

const props = defineProps<{ modelValue: boolean; clusterId?: number; clusterName?: string }>()
const emit = defineEmits<{ (event: 'update:modelValue', value: boolean): void; (event: 'saved'): void }>()
const permissions = usePermissionStore()
const isAdmin = computed(() => permissions.has('kubernetes:datasource:manage'))
const defaults = (): PrometheusBindParams => ({ scope: '', clusterLabel: '', clusterValue: '', accessMode: 'kube_api_proxy', namespace: '', serviceName: '', servicePort: 9090, logicalUrl: '', externalUrl: '', portName: '', hostHeader: '', insecureSkipTls: false })
const form = reactive<PrometheusBindParams>(defaults())
const loading = ref(false)
const loaded = ref(false)
const action = ref('')
const busy = computed(() => action.value !== '')
const errorText = ref('')
const resultText = ref('')
const bound = ref(false)
const checks = ref<PrometheusCandidateStatus['checks']>([])
const checkedAt = ref('')
let controller: AbortController | undefined
let generation = 0
const errorMessage = (error: unknown, fallback: string) => {
  const candidate = error as { message?: string; response?: { data?: { message?: string } } } | null
  return candidate?.response?.data?.message || candidate?.message || fallback
}

const load = async () => {
  controller?.abort()
  const current = ++generation
  loading.value = false
  action.value = ''
  errorText.value = resultText.value = ''
  bound.value = false
  checks.value = []
  checkedAt.value = ''
  loaded.value = false
  for (const key of Object.keys(form)) delete (form as unknown as Record<string, unknown>)[key]
  Object.assign(form, defaults())
  if (!props.modelValue || !props.clusterId || !isAdmin.value) return
  controller = new AbortController()
  loading.value = true
  try {
    const data = await getClusterPrometheus(props.clusterId, controller.signal)
    if (current !== generation) return
    if (data.binding) Object.assign(form, data.binding)
    bound.value = data.bound
    loaded.value = true
  } catch (error) {
    if (current === generation && !isStorageWorkbenchRequestCanceled(error)) errorText.value = errorMessage(error, '加载数据源失败')
  } finally { if (current === generation) loading.value = false }
}

const submit = async (save: boolean) => {
  if (!props.clusterId || !loaded.value || busy.value) return
  errorText.value = resultText.value = ''
  checks.value = []
  checkedAt.value = ''
  if (!form.scope || (form.scope === 'shared' && (!form.clusterLabel?.trim() || !form.clusterValue?.trim()))) {
    errorText.value = '请选择数据范围；共享数据源还需要集群标签名称和标签值'
    return
  }
  if (form.scope === 'shared' && !/^[a-zA-Z_][a-zA-Z0-9_]*$/.test(form.clusterLabel!.trim())) {
    errorText.value = '集群标签名称格式无效'
    return
  }
  if (form.accessMode === 'kube_api_proxy' ? !form.namespace?.trim() || !form.serviceName?.trim() || !form.servicePort : !form.externalUrl?.trim()) {
    errorText.value = '请填写完整的连接信息'
    return
  }
  const current = generation
  action.value = save ? 'save' : 'test'
  controller = new AbortController()
  const data: PrometheusBindParams = { ...form, logicalUrl: '', externalUrl: form.accessMode === 'kube_api_proxy' ? '' : form.externalUrl?.trim(), clusterLabel: form.scope === 'shared' ? form.clusterLabel?.trim() : '', clusterValue: form.scope === 'shared' ? form.clusterValue?.trim() : '' }
  try {
    const result = await (save ? saveClusterPrometheus : testClusterPrometheus)(props.clusterId, data, controller.signal)
    if (current !== generation) return
    resultText.value = result.message || (save ? '数据源已保存' : '连接测试通过')
    checks.value = result.probe?.checks || []
    checkedAt.value = result.updatedAt || ''
    if (save) { bound.value = true; emit('saved') }
  } catch (error) {
    if (current === generation && !isStorageWorkbenchRequestCanceled(error)) {
      errorText.value = errorMessage(error, '连接测试失败')
      const response = (error as { response?: { data?: { data?: { probe?: PrometheusCandidateStatus; updatedAt?: string } } } }).response?.data?.data
      checks.value = response?.probe?.checks || []
      checkedAt.value = response?.updatedAt || ''
    }
  } finally { if (current === generation) action.value = '' }
}

const unbind = async () => {
  if (!props.clusterId || !bound.value || busy.value) return
  const current = generation
  const clusterId = props.clusterId
  try {
    await ElMessageBox.confirm('解除后，当前集群的监控历史和 PVC 当前用量将停止使用此数据源。集群中的 Prometheus 不会被删除，CPU、内存的 Metrics API 当前值不受影响。', '解除 Prometheus 绑定', { confirmButtonText: '解除绑定', cancelButtonText: '取消', type: 'warning' })
  } catch { return }
  if (current !== generation || !props.modelValue) return
  action.value = 'unbind'
  errorText.value = resultText.value = ''
  controller = new AbortController()
  try {
    await unbindClusterPrometheus(clusterId, controller.signal)
    if (current !== generation) return
    bound.value = false
    checks.value = []
    checkedAt.value = ''
    resultText.value = '已解除绑定；CPU、内存的当前用量仍通过 Metrics API 获取，PVC 用量查询已停止'
    emit('saved')
  } catch (error) {
    if (current === generation && !isStorageWorkbenchRequestCanceled(error)) errorText.value = errorMessage(error, '解除绑定失败')
  } finally { if (current === generation) action.value = '' }
}

watch(() => [props.modelValue, props.clusterId, isAdmin.value], load, { immediate: true })
watch(form, () => { resultText.value = ''; checks.value = []; checkedAt.value = '' }, { deep: true })
onBeforeUnmount(() => { generation++; controller?.abort() })
</script>

<style scoped>
.datasource-intro, .datasource-help { color: #64748b; line-height: 1.7; }
.datasource-form { margin: 16px 0; }
.datasource-form .el-select { width: 100%; }
.el-alert + .el-alert { margin-top: 10px; }
.datasource-checks { border-top: 1px solid #e2e8f0; margin-top: 16px; }
.datasource-check { display: grid; grid-template-columns: minmax(100px, 1fr) auto; gap: 8px; padding: 10px 0; border-bottom: 1px solid #f1f5f9; }
.datasource-check-message { grid-column: 1 / -1; color: #64748b; overflow-wrap: anywhere; }
</style>
<style>
.cluster-datasource-dialog { max-width: calc(100vw - 32px); }
.cluster-datasource-dialog .el-dialog__footer { display: flex; flex-wrap: wrap; gap: 8px; justify-content: flex-end; }
.cluster-datasource-dialog .el-dialog__footer .el-button { margin-left: 0; }
</style>
